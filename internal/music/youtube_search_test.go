package music

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchYouTubeVideosParsesInitialDataAndSkipsLive(t *testing.T) {
	sampleJSON := `{
		"contents": {
			"twoColumnSearchResultsRenderer": {
				"primaryContents": {
					"sectionListRenderer": {
						"contents": [{
							"itemSectionRenderer": {
								"contents": [
									{
										"videoRenderer": {
											"videoId": "LIVE1234567",
											"title": {"runs": [{"text": "Live Stream"}]},
											"ownerText": {"runs": [{"text": "Live Channel"}]}
										}
									},
									{
										"videoRenderer": {
											"videoId": "BddP6PYo2gs",
											"title": {"runs": [{"text": "Kesariya"}, {"text": " - Official"}]},
											"ownerText": {"runs": [{"text": "Sony Music India"}]},
											"lengthText": {"simpleText": "2:53"}
										}
									},
									{
										"videoRenderer": {
											"videoId": "P7yRYiBiV3g",
											"title": {"simpleText": "Kesariya 4K"},
											"ownerText": {"simpleText": "Sony Music India"},
											"lengthText": {"simpleText": "4:11"}
										}
									}
								]
							}
						}]
					}
				}
			}
		}
	}`
	html := fmt.Sprintf(`<html><head></head><body><script>var ytInitialData = %s;</script></body></html>`, sampleJSON)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("sp"); got != youtubeVideoFilterParam {
			t.Errorf("sp query param = %q, want %q", got, youtubeVideoFilterParam)
		}
		if got := r.URL.Query().Get("search_query"); got != "kesariya" {
			t.Errorf("search_query = %q, want %q", got, "kesariya")
		}
		_, _ = w.Write([]byte(html))
	}))
	defer srv.Close()

	tracks, err := searchYouTubeVideosAt(context.Background(), srv.Client(), srv.URL, "kesariya", 5)
	if err != nil {
		t.Fatalf("searchYouTubeVideosAt failed: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("got %d tracks, want 2 (live stream should be skipped)", len(tracks))
	}
	if tracks[0].ID != "BddP6PYo2gs" || !tracks[0].IsVideo || tracks[0].DurationSec != 173 {
		t.Fatalf("unexpected first track: %+v", tracks[0])
	}
	if tracks[0].Thumbnail != "https://i.ytimg.com/vi/BddP6PYo2gs/hqdefault.jpg" {
		t.Fatalf("unexpected thumbnail: %q", tracks[0].Thumbnail)
	}
}

func TestVerifyAndProbeMediaRequiresVideoStream(t *testing.T) {
	if _, _, err := EnsureFFmpegRuntime("ffmpeg"); err != nil {
		t.Skipf("ffmpeg unavailable: %v", err)
	}
	dir := t.TempDir()
	audioOnly := filepath.Join(dir, "audio.m4a")
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo", "-t", "1", "-c:a", "aac", audioOnly).CombinedOutput(); err != nil {
		t.Fatalf("generate audio-only fixture: %v (%s)", err, out)
	}
	if _, err := VerifyAndProbeMedia(audioOnly, "ffmpeg", false); err != nil {
		t.Fatalf("expected audio-only file to pass when requireVideo=false, got %v", err)
	}
	if _, err := VerifyAndProbeMedia(audioOnly, "ffmpeg", true); err == nil || !strings.Contains(err.Error(), "no video stream") {
		t.Fatalf("expected no video stream error, got %v", err)
	}

	muxed := filepath.Join(dir, "muxed.mp4")
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", "color=c=black:s=64x64:d=1", "-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo", "-t", "1", "-c:v", "mpeg4", "-c:a", "aac", "-shortest", muxed).CombinedOutput(); err != nil {
		t.Fatalf("generate muxed fixture: %v (%s)", err, out)
	}
	if _, err := VerifyAndProbeMedia(muxed, "ffmpeg", true); err != nil {
		t.Fatalf("expected muxed mp4 to pass when requireVideo=true, got %v", err)
	}
}
