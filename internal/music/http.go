package music

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RateLimitError indicates the upstream API returned HTTP 429 Too Many Requests.
type RateLimitError struct {
	Provider   string
	RetryAfter time.Duration
}

type cooldownTracker struct {
	mu    sync.Mutex
	until time.Time
}

func (c *cooldownTracker) check(provider string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.until) {
		return &RateLimitError{Provider: provider, RetryAfter: time.Until(c.until)}
	}
	return nil
}

func (c *cooldownTracker) mark(d time.Duration) {
	if d <= 0 {
		d = 30 * time.Second
	}
	c.mu.Lock()
	c.until = time.Now().Add(d)
	c.mu.Unlock()
}

func redactURLError(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if !errors.As(err, &ue) || ue.URL == "" {
		return err
	}
	parsed, parseErr := url.Parse(ue.URL)
	if parseErr != nil {
		return err
	}
	q := parsed.Query()
	changed := false
	for _, k := range []string{"api_key", "key", "token"} {
		if q.Has(k) {
			q.Set(k, "REDACTED")
			changed = true
		}
	}
	if !changed {
		return err
	}
	parsed.RawQuery = q.Encode()
	cp := *ue
	cp.URL = parsed.String()
	return &cp
}

func fetchAPIBody(ctx context.Context, client *http.Client, endpoint, provider string, cd *cooldownTracker) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, redactURLError(err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "AnayaMusicBot-Go/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, redactURLError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		retry := parseRetryAfter(resp.Header.Get("Retry-After"))
		if cd != nil {
			cd.mark(retry)
		}
		return nil, &RateLimitError{Provider: provider, RetryAfter: retry}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	ct := resp.Header.Get("Content-Type")
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, summarizeHTTPError(provider, resp.StatusCode, ct, body)
	}
	lowerCT := strings.ToLower(ct)
	lowerBody := strings.ToLower(strings.TrimSpace(string(body)))
	if strings.Contains(lowerCT, "text/html") || strings.HasPrefix(lowerBody, "<!doctype html") || strings.HasPrefix(lowerBody, "<html") {
		return nil, summarizeHTTPError(provider, resp.StatusCode, ct, body)
	}
	return body, nil
}

func downloadFromCandidates(
	ctx context.Context,
	client *http.Client,
	candidates []string,
	destPath, provider string,
	cd *cooldownTracker,
	validate func(string) error,
) (string, error) {
	var onRL func(time.Duration)
	if cd != nil {
		onRL = cd.mark
	}
	var lastErr, authErr error
	for _, endpoint := range candidates {
		if err := ctx.Err(); err != nil {
			if authErr != nil {
				return "", authErr
			}
			return "", err
		}
		err := downloadHTTPFile(ctx, client, endpoint, destPath, provider, onRL)
		if err == nil {
			if validate != nil {
				if vErr := validate(destPath); vErr != nil {
					// Audio-only response to a video request: discard it and try the
					// next endpoint instead of caching a fake .mp4 video track.
					_ = os.Remove(destPath)
					lastErr = vErr
					continue
				}
			}
			return destPath, nil
		}
		lastErr = err
		var rl *RateLimitError
		if errors.As(err, &rl) {
			return "", err
		}
		if authErr == nil && IsConfigOrAuthError(err) {
			authErr = err
		}
	}
	if authErr != nil {
		return "", authErr
	}
	return "", lastErr
}

// sharedMusicTransport keeps warm HTTP/2 + TLS keep-alive pools across ANAYA API requests
// so repeated searches, playlist lookups, and media downloads avoid repeated TLS handshakes.
var sharedMusicTransport = &http.Transport{
	DialContext: (&net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	MaxIdleConns:          64,
	MaxIdleConnsPerHost:   24,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   8 * time.Second,
	ResponseHeaderTimeout: 35 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
	ForceAttemptHTTP2:     true,
}

func newMusicHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: sharedMusicTransport,
	}
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("%s rate-limited (retry after %s)", e.Provider, e.RetryAfter)
}

func parseRetryAfter(val string) time.Duration {
	val = strings.TrimSpace(val)
	if val == "" {
		return 30 * time.Second
	}
	if secs, err := strconv.Atoi(val); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	return 30 * time.Second
}

func downloadHTTPFile(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	destPath string,
	provider string,
	onRateLimit func(time.Duration),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "AnayaMusicBot-Go/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return redactURLError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		retry := parseRetryAfter(resp.Header.Get("Retry-After"))
		if onRateLimit != nil {
			onRateLimit(retry)
		}
		return &RateLimitError{Provider: provider, RetryAfter: retry}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return summarizeHTTPError(provider+" stream", resp.StatusCode, resp.Header.Get("Content-Type"), snippet)
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") || strings.Contains(ct, "text/html") {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return summarizeHTTPError(provider, resp.StatusCode, ct, snippet)
	}

	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(destPath), filepath.Base(destPath)+".*.part")
	if err != nil {
		return err
	}
	tmpPath := f.Name()
	written, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}
	if resp.ContentLength > 0 && written != resp.ContentLength {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("%s truncated media download (got %d of %d bytes)", provider, written, resp.ContentLength)
	}
	if written < 1024 {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("%s downloaded media too small (%d bytes)", provider, written)
	}
	if sniff, isErrPayload := inspectTextErrorPayload(tmpPath); isErrPayload {
		_ = os.Remove(tmpPath)
		return summarizeHTTPError(provider, resp.StatusCode, "text/plain", sniff)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func inspectTextErrorPayload(path string) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()

	buf := make([]byte, 512)
	n, _ := io.ReadFull(f, buf)
	if n <= 0 {
		n, _ = f.Read(buf)
	}
	if n <= 0 {
		return nil, false
	}
	head := buf[:n]
	trimmed := strings.ToLower(strings.TrimSpace(string(head)))
	if strings.HasPrefix(trimmed, "<!doctype") ||
		strings.HasPrefix(trimmed, "<html") ||
		strings.HasPrefix(trimmed, "<?xml") {
		return head, true
	}
	if strings.HasPrefix(trimmed, "{") &&
		(strings.Contains(trimmed, `"error"`) ||
			strings.Contains(trimmed, `"detail"`) ||
			strings.Contains(trimmed, `"message"`) ||
			strings.Contains(trimmed, `"success":false`) ||
			strings.Contains(trimmed, `"ok":false`)) {
		return head, true
	}
	return nil, false
}

func sanitizeFilename(in string) string {
	var b strings.Builder
	for _, r := range in {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// IsConfigOrAuthError reports whether err is a configuration, authorization,
// or upstream rate-limit failure rather than a missing/unplayable track.
func IsConfigOrAuthError(err error) bool {
	if err == nil {
		return false
	}
	var rl *RateLimitError
	if errors.As(err, &rl) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not configured") ||
		strings.Contains(msg, "http 401") ||
		strings.Contains(msg, "http 403") ||
		strings.Contains(msg, "unauthorized") ||
		strings.Contains(msg, "module_disabled") ||
		strings.Contains(msg, "key_banned")
}

// summarizeHTTPError formats an upstream HTTP error cleanly without leaking raw HTML/JS pages.
func summarizeHTTPError(provider string, statusCode int, contentType string, body []byte) error {
	raw := strings.TrimSpace(string(body))
	lowerCT := strings.ToLower(contentType)
	lowerBody := strings.ToLower(raw)

	if strings.Contains(lowerCT, "text/html") || strings.Contains(lowerBody, "<!doctype html") || strings.Contains(lowerBody, "<html") {
		if title := extractHTMLTitle(raw); title != "" {
			return fmt.Errorf("%s HTTP %d: %s (upstream temporarily unavailable)", provider, statusCode, title)
		}
		return fmt.Errorf("%s HTTP %d: upstream service temporarily unavailable", provider, statusCode)
	}

	if len(raw) > 220 {
		raw = raw[:220] + "..."
	}
	if raw == "" {
		return fmt.Errorf("%s HTTP %d", provider, statusCode)
	}
	return fmt.Errorf("%s HTTP %d: %s", provider, statusCode, raw)
}

func extractHTMLTitle(raw string) string {
	lower := strings.ToLower(raw)
	start := strings.Index(lower, "<title>")
	if start < 0 {
		return ""
	}
	start += len("<title>")
	end := strings.Index(lower[start:], "</title>")
	if end < 0 {
		return ""
	}
	title := strings.TrimSpace(raw[start : start+end])
	if len(title) > 80 {
		return title[:80]
	}
	return title
}
