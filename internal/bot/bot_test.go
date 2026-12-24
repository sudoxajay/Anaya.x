package bot

import (
	"net/http"
	"testing"
	"time"
)

func TestNewTelegramHTTPClientDisablesHTTP2AndForcesIPv4Dialer(t *testing.T) {
	c := newTelegramHTTPClient()
	if c == nil {
		t.Fatal("expected non-nil http.Client")
	}
	if c.Timeout != 65*time.Second {
		t.Fatalf("Timeout = %v, want 65s", c.Timeout)
	}
	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport type = %T, want *http.Transport", c.Transport)
	}
	if tr.ForceAttemptHTTP2 {
		t.Fatal("expected ForceAttemptHTTP2 to be false")
	}
	if tr.TLSNextProto == nil || len(tr.TLSNextProto) != 0 {
		t.Fatalf("expected non-nil empty TLSNextProto to disable HTTP/2, got %v", tr.TLSNextProto)
	}
	if tr.DialContext == nil {
		t.Fatal("expected custom IPv4 DialContext")
	}
	if tr.TLSHandshakeTimeout != 10*time.Second {
		t.Fatalf("TLSHandshakeTimeout = %v, want 10s", tr.TLSHandshakeTimeout)
	}
	if tr.IdleConnTimeout != 30*time.Second {
		t.Fatalf("IdleConnTimeout = %v, want 30s", tr.IdleConnTimeout)
	}
}
