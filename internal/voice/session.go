package voice

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
)

// ParsedSession describes an assistant session resolved from Pyrogram, Telethon,
// Gogram string sessions, or a local session file.
type ParsedSession struct {
	Kind         string
	DCID         int
	IPAddr       string
	AppID        int32
	TestMode     bool
	UserID       uint64
	IsBot        bool
	GogramString string
	SessionFile  string
}

type gogramStringPayload struct {
	AuthKey     []byte `json:"key,omitempty"`
	AuthKeyHash []byte `json:"hash,omitempty"`
	DcID        int    `json:"dc_id,omitempty"`
	IpAddr      string `json:"ip_addr,omitempty"`
	AppID       int32  `json:"app_id,omitempty"`
}

var prodDCAddrs = map[int]string{
	1: "149.154.175.58:443",
	2: "149.154.167.50:443",
	3: "149.154.175.100:443",
	4: "149.154.167.91:443",
	5: "91.108.56.151:443",
}

var testDCAddrs = map[int]string{
	1: "149.154.175.10:443",
	2: "149.154.167.40:443",
	3: "149.154.175.117:443",
}

// ResolveAssistantSession parses ASSISTANT_SESSION supporting Pyrogram (v1 & v2),
// Telethon v1, Gogram string sessions, and local Gogram session files.
func ResolveAssistantSession(raw string, fallbackAppID int32) (*ParsedSession, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("empty assistant session")
	}

	if _, err := os.Stat(raw); err == nil || strings.HasSuffix(raw, ".session") || strings.HasSuffix(raw, ".dat") {
		return &ParsedSession{
			Kind:        "file",
			AppID:       fallbackAppID,
			SessionFile: raw,
		}, nil
	}

	// Already a native Gogram string session
	if strings.HasPrefix(raw, "1BvE") || strings.HasPrefix(raw, "1BvX") {
		return &ParsedSession{
			Kind:         "gogram",
			AppID:        fallbackAppID,
			GogramString: raw,
		}, nil
	}

	// Try Pyrogram string session (v2 / v1-64 / v1-32)
	if ps, err := parsePyrogramStringSession(raw, fallbackAppID); err == nil {
		return ps, nil
	}

	// Try Telethon v1 string session (starts with '1')
	if strings.HasPrefix(raw, "1") {
		if ps, err := parseTelethonStringSession(raw, fallbackAppID); err == nil {
			return ps, nil
		}
	}

	return nil, errors.New("unrecognized ASSISTANT_SESSION format (expected Pyrogram, Gogram, or Telethon string session)")
}

func parsePyrogramStringSession(raw string, fallbackAppID int32) (*ParsedSession, error) {
	data, err := decodeBase64Any(raw)
	if err != nil {
		return nil, err
	}

	var (
		kind     string
		dcID     int
		appID    int32
		testMode bool
		authKey  []byte
		userID   uint64
		isBot    bool
	)

	switch len(data) {
	case 271:
		// Pyrogram v2: ">BI?256sQ?" (1 + 4 + 1 + 256 + 8 + 1)
		kind = "pyrogram-v2"
		dcID = int(data[0])
		appID = int32(binary.BigEndian.Uint32(data[1:5]))
		testMode = data[5] != 0
		authKey = data[6:262]
		userID = binary.BigEndian.Uint64(data[262:270])
		isBot = data[270] != 0
	case 267:
		// Pyrogram v1 64-bit: ">B?256sQ?" (1 + 1 + 256 + 8 + 1)
		kind = "pyrogram-v1-64"
		dcID = int(data[0])
		testMode = data[1] != 0
		authKey = data[2:258]
		userID = binary.BigEndian.Uint64(data[258:266])
		isBot = data[266] != 0
	case 263:
		// Pyrogram v1 32-bit: ">B?256sI?" (1 + 1 + 256 + 4 + 1)
		kind = "pyrogram-v1-32"
		dcID = int(data[0])
		testMode = data[1] != 0
		authKey = data[2:258]
		userID = uint64(binary.BigEndian.Uint32(data[258:262]))
		isBot = data[262] != 0
	default:
		return nil, fmt.Errorf("unexpected pyrogram byte length %d", len(data))
	}

	if appID == 0 {
		appID = fallbackAppID
	}
	ipAddr, err := dcIP(dcID, testMode)
	if err != nil {
		return nil, err
	}

	gogramStr, err := encodeGogramStringSession(authKey, dcID, ipAddr, appID)
	if err != nil {
		return nil, err
	}

	return &ParsedSession{
		Kind:         kind,
		DCID:         dcID,
		IPAddr:       ipAddr,
		AppID:        appID,
		TestMode:     testMode,
		UserID:       userID,
		IsBot:        isBot,
		GogramString: gogramStr,
	}, nil
}

func parseTelethonStringSession(raw string, fallbackAppID int32) (*ParsedSession, error) {
	if len(raw) < 2 {
		return nil, errors.New("telethon session too short")
	}
	data, err := decodeBase64Any(raw[1:])
	if err != nil {
		return nil, err
	}

	var dcID int
	var ipAddr string
	var authKey []byte

	switch len(data) {
	case 263:
		// dc_id (1) + ipv4 (4) + port (2) + auth_key (256)
		dcID = int(data[0])
		ip := net.IP(data[1:5]).String()
		port := binary.BigEndian.Uint16(data[5:7])
		ipAddr = fmt.Sprintf("%s:%d", ip, port)
		authKey = data[7:263]
	case 275:
		// dc_id (1) + ipv6 (16) + port (2) + auth_key (256)
		dcID = int(data[0])
		ip := net.IP(data[1:17]).String()
		port := binary.BigEndian.Uint16(data[17:19])
		ipAddr = fmt.Sprintf("[%s]:%d", ip, port)
		authKey = data[19:275]
	default:
		return nil, fmt.Errorf("unexpected telethon byte length %d", len(data))
	}

	if dcID < 1 || dcID > 5 {
		return nil, fmt.Errorf("invalid telethon dc_id %d", dcID)
	}
	gogramStr, err := encodeGogramStringSession(authKey, dcID, ipAddr, fallbackAppID)
	if err != nil {
		return nil, err
	}
	return &ParsedSession{
		Kind:         "telethon-v1",
		DCID:         dcID,
		IPAddr:       ipAddr,
		AppID:        fallbackAppID,
		GogramString: gogramStr,
	}, nil
}

func encodeGogramStringSession(authKey []byte, dcID int, ipAddr string, appID int32) (string, error) {
	if len(authKey) != 256 {
		return "", fmt.Errorf("invalid auth_key length %d (expected 256)", len(authKey))
	}
	sum := sha1.Sum(authKey)
	hash := sum[12:20]

	payload := gogramStringPayload{
		AuthKey:     authKey,
		AuthKeyHash: hash,
		DcID:        dcID,
		IpAddr:      ipAddr,
		AppID:       appID,
	}
	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return "1BvE" + base64.RawURLEncoding.EncodeToString(jsonBytes), nil
}

func dcIP(dcID int, testMode bool) (string, error) {
	if testMode {
		if ip, ok := testDCAddrs[dcID]; ok {
			return ip, nil
		}
		return "", fmt.Errorf("unsupported test dc_id %d", dcID)
	}
	if ip, ok := prodDCAddrs[dcID]; ok {
		return ip, nil
	}
	return "", fmt.Errorf("invalid dc_id %d", dcID)
}

func decodeBase64Any(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, "=")
	if out, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return out, nil
	}
	if out, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return out, nil
	}
	return nil, errors.New("invalid base64 session encoding")
}
