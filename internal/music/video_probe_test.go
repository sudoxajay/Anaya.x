package music

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// fakeFFmpegDir writes a minimal ffmpeg + ffprobe pair. ffprobe prints probeOut
// regardless of its arguments; ffmpeg pretends a video stream exists.
func fakeFFmpegDir(t *testing.T, probeOut string) (ffmpegPath, probePath string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-based fake ffmpeg needs /bin/sh")
	}
	dir := t.TempDir()
	ffmpegPath = filepath.Join(dir, "ffmpeg")
	ffmpegScript := "#!/bin/sh\n" +
		"if [ \"$1\" = \"-version\" ]; then echo 'ffmpeg version fake'; exit 0; fi\n" +
		"echo 'Stream #0:0(eng): Video: h264 (fake)'\n"
	if err := os.WriteFile(ffmpegPath, []byte(ffmpegScript), 0o755); err != nil {
		t.Fatal(err)
	}
	probePath = filepath.Join(dir, "ffprobe")
	probeScript := "#!/bin/sh\nprintf '%s\\n' '" + probeOut + "'\n"
	if err := os.WriteFile(probePath, []byte(probeScript), 0o755); err != nil {
		t.Fatal(err)
	}
	return ffmpegPath, probePath
}

func TestVerifyVideoStreamDetectsAudioOnlyPayload(t *testing.T) {
	ffmpegPath, probePath := fakeFFmpegDir(t, "video")
	file := filepath.Join(t.TempDir(), "track.mp4")
	if err := os.WriteFile(file, []byte("not really media"), 0o600); err != nil {
		t.Fatal(err)
	}

	hasVideo, known := MediaHasVideoStream(file, ffmpegPath)
	if !known || !hasVideo {
		t.Fatalf("video payload: hasVideo=%t known=%t, want true/true", hasVideo, known)
	}
	if err := VerifyVideoStream(file, ffmpegPath); err != nil {
		t.Fatalf("video payload rejected: %v", err)
	}

	if err := os.WriteFile(probePath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	hasVideo, known = MediaHasVideoStream(file, ffmpegPath)
	if !known || hasVideo {
		t.Fatalf("audio-only payload: hasVideo=%t known=%t, want false/true", hasVideo, known)
	}
	if err := VerifyVideoStream(file, ffmpegPath); err == nil {
		t.Fatal("audio-only payload was accepted as video")
	}
}

func TestVerifyVideoStreamNoopWhenFFmpegUnavailable(t *testing.T) {
	file := filepath.Join(t.TempDir(), "track.mp4")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, known := MediaHasVideoStream(file, "nonexistent-ffmpeg-binary-xyz")
	if known {
		t.Fatal("unexpected known result without ffmpeg")
	}
	if err := VerifyVideoStream(file, "nonexistent-ffmpeg-binary-xyz"); err != nil {
		t.Fatalf("host without ffmpeg must not reject tracks: %v", err)
	}
}

func TestMediaHasVideoStreamFFmpegFallbackExit1AudioOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-based fake ffmpeg needs /bin/sh")
	}
	dir := t.TempDir()
	ffmpegPath := filepath.Join(dir, "ffmpeg")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"-version\" ]; then echo 'ffmpeg version fake'; exit 0; fi\n" +
		"echo 'Input #0, mov,mp4,m4a, from track.mp4:'\n" +
		"echo '  Stream #0:0[0x1](und): Audio: aac (LC)'\n" +
		"exit 1\n"
	if err := os.WriteFile(ffmpegPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "track.mp4")
	if err := os.WriteFile(file, []byte("audio-only"), 0o600); err != nil {
		t.Fatal(err)
	}
	hasVideo, known := MediaHasVideoStream(file, ffmpegPath)
	if !known || hasVideo {
		t.Fatalf("ffmpeg -i audio-only fallback: hasVideo=%t known=%t, want false/true", hasVideo, known)
	}
	if err := VerifyVideoStream(file, ffmpegPath); err == nil {
		t.Fatal("audio-only payload accepted by ffmpeg -i fallback")
	}
}

func TestDownloadFromCandidatesRetriesAfterVideoValidationFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size := 8192
		if r.URL.Path == "/audio-only" {
			size = 2048
		}
		_, _ = w.Write(make([]byte, size))
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "track.mp4")
	validate := func(path string) error {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if info.Size() < 4096 {
			return fmt.Errorf("audio-only payload (%d bytes)", info.Size())
		}
		return nil
	}
	got, err := downloadFromCandidates(
		context.Background(),
		newMusicHTTPClient(3*time.Second),
		[]string{srv.URL + "/audio-only", srv.URL + "/video"},
		dest, "test", nil, validate,
	)
	if err != nil || got != dest {
		t.Fatalf("downloadFromCandidates = %q, %v", got, err)
	}
	info, err := os.Stat(dest)
	if err != nil || info.Size() != 8192 {
		t.Fatalf("cached file = %v, %v; want 8192 bytes", info, err)
	}
}
