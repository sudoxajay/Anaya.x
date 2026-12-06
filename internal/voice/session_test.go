package voice

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/amarnathcjd/gogram/telegram"
)

func TestResolvePyrogramV2StringSession(t *testing.T) {
	authKey := make([]byte, 256)
	for i := range authKey {
		authKey[i] = byte(i)
	}

	// Build exact Pyrogram v2 layout: >BI?256sQ?
	var buf bytes.Buffer
	buf.WriteByte(5) // dc_id = 5
	var appBuf [4]byte
	binary.BigEndian.PutUint32(appBuf[:], 2040) // api_id = 2040
	buf.Write(appBuf[:])
	buf.WriteByte(0) // test_mode = false
	buf.Write(authKey)
	var uidBuf [8]byte
	binary.BigEndian.PutUint64(uidBuf[:], 777111222) // user_id
	buf.Write(uidBuf[:])
	buf.WriteByte(0) // is_bot = false

	pyroStr := base64.RawURLEncoding.EncodeToString(buf.Bytes())

	parsed, err := ResolveAssistantSession(pyroStr, 0)
	if err != nil {
		t.Fatalf("ResolveAssistantSession failed: %v", err)
	}
	if parsed.Kind != "pyrogram-v2" {
		t.Fatalf("expected pyrogram-v2, got %q", parsed.Kind)
	}
	if parsed.DCID != 5 || parsed.IPAddr != "91.108.56.151:443" {
		t.Fatalf("unexpected DC mapping: dc=%d ip=%s", parsed.DCID, parsed.IPAddr)
	}
	if parsed.AppID != 2040 || parsed.UserID != 777111222 {
		t.Fatalf("unexpected app_id/user_id: app=%d user=%d", parsed.AppID, parsed.UserID)
	}
	if !strings.HasPrefix(parsed.GogramString, "1BvE") {
		t.Fatalf("expected 1BvE gogram prefix, got %q", parsed.GogramString)
	}

	rawJSON, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(parsed.GogramString, "1BvE"))
	if err != nil {
		t.Fatalf("decode gogram json failed: %v", err)
	}
	var decoded gogramStringPayload
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatalf("unmarshal gogram payload failed: %v", err)
	}
	expectedHash := sha1.Sum(authKey)
	if !bytes.Equal(decoded.AuthKey, authKey) || !bytes.Equal(decoded.AuthKeyHash, expectedHash[12:20]) {
		t.Fatal("converted auth_key or auth_key_hash mismatch")
	}
}

func TestResolvePyrogramV1AndGogramPassThrough(t *testing.T) {
	authKey := bytes.Repeat([]byte{0x42}, 256)

	// Pyrogram v1 64-bit: >B?256sQ?
	var v1 bytes.Buffer
	v1.WriteByte(2)
	v1.WriteByte(0)
	v1.Write(authKey)
	var uidBuf [8]byte
	binary.BigEndian.PutUint64(uidBuf[:], 123456789)
	v1.Write(uidBuf[:])
	v1.WriteByte(0)

	ps, err := ResolveAssistantSession(base64.RawURLEncoding.EncodeToString(v1.Bytes()), 99999)
	if err != nil {
		t.Fatalf("v1 parse failed: %v", err)
	}
	if ps.Kind != "pyrogram-v1-64" || ps.DCID != 2 || ps.AppID != 99999 {
		t.Fatalf("unexpected v1 parsed: %+v", ps)
	}

	gg, err := ResolveAssistantSession("1BvEabc", 12345)
	if err != nil || gg.Kind != "gogram" || gg.GogramString != "1BvEabc" {
		t.Fatalf("expected gogram passthrough, got %+v err=%v", gg, err)
	}
}

func TestGogramImportsConvertedPyrogramSession(t *testing.T) {
	authKey := bytes.Repeat([]byte{0x7A}, 256)
	var buf bytes.Buffer
	buf.WriteByte(4)
	var appBuf [4]byte
	binary.BigEndian.PutUint32(appBuf[:], 2040)
	buf.Write(appBuf[:])
	buf.WriteByte(0)
	buf.Write(authKey)
	var uidBuf [8]byte
	binary.BigEndian.PutUint64(uidBuf[:], 555666777)
	buf.Write(uidBuf[:])
	buf.WriteByte(0)

	pyroStr := base64.RawURLEncoding.EncodeToString(buf.Bytes())
	parsed, err := ResolveAssistantSession(pyroStr, 0)
	if err != nil {
		t.Fatalf("ResolveAssistantSession failed: %v", err)
	}

	cli, err := telegram.NewClient(telegram.ClientConfig{
		AppID:         parsed.AppID,
		AppHash:       "dummy_hash_for_offline_parse",
		StringSession: parsed.GogramString,
		DataCenter:    parsed.DCID,
		IpAddr:        parsed.IPAddr,
		MemorySession: true,
		NoPreconnect:  true,
		NoUpdates:     true,
		DisableCache:  true,
		LogLevel:      telegram.ErrorLevel,
	})
	if err != nil {
		t.Fatalf("gogram NewClient rejected converted pyrogram session: %v", err)
	}
	if cli.GetDC() != 4 {
		t.Fatalf("expected DC 4 in gogram client, got %d", cli.GetDC())
	}
}

func TestIsGroupCallEndedError(t *testing.T) {
	if !IsGroupCallEndedError(ErrGroupCallAlreadyEnded) {
		t.Fatal("expected ErrGroupCallAlreadyEnded to match")
	}
	rpcErr := errors.New("sending PhoneLeaveGroupCall: [GROUPCALL_FORBIDDEN] The group call has already ended. (method: PhoneLeaveGroupCall) (code 403)")
	if !IsGroupCallEndedError(rpcErr) {
		t.Fatal("expected raw GROUPCALL_FORBIDDEN RPC error to match")
	}
	if IsGroupCallEndedError(errors.New("network timeout")) {
		t.Fatal("unexpected match for unrelated error")
	}
}
