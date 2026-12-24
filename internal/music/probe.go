package music

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var ffmpegDurationRe = regexp.MustCompile(`Duration:\s*(\d{2}):(\d{2}):(\d{2})(?:\.\d+)?`)

var (
	ffmpegCacheMu sync.Mutex
	ffmpegCache   = make(map[string]ffmpegRuntimeCache)
)

type ffmpegRuntimeCache struct {
	binPath     string
	versionLine string
	checkedAt   time.Time
}

const ffmpegCacheTTL = 10 * time.Minute

// EnsureFFmpegRuntime resolves the ffmpeg binary, wires Heroku apt/vendor library paths into
// PATH and LD_LIBRARY_PATH when present, and verifies `ffmpeg -version` succeeds (cached for 10m).
func EnsureFFmpegRuntime(configured string) (binPath, versionLine string, err error) {
	cacheKey := strings.TrimSpace(configured)
	if cacheKey == "" {
		cacheKey = "ffmpeg"
	}
	ffmpegCacheMu.Lock()
	if ent, ok := ffmpegCache[cacheKey]; ok && time.Since(ent.checkedAt) < ffmpegCacheTTL {
		ffmpegCacheMu.Unlock()
		return ent.binPath, ent.versionLine, nil
	}
	ffmpegCacheMu.Unlock()
	addEnvDirs("PATH", []string{"/app/vendor/ffmpeg/bin", "/app/.apt/usr/bin"})
	libDirs := collectSharedLibDirs([]string{"/app/vendor/ffmpeg/lib", "/app/.apt/usr/lib", "/app/.apt/lib"})
	addEnvDirs("LD_LIBRARY_PATH", libDirs)

	binPath = ResolveFFmpegPath(configured)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	out, runErr := exec.CommandContext(ctx, binPath, "-version").CombinedOutput()
	text := strings.TrimSpace(string(out))
	if nl := strings.IndexByte(text, '\n'); nl >= 0 {
		versionLine = strings.TrimSpace(text[:nl])
	} else {
		versionLine = text
	}
	if runErr != nil {
		if text != "" {
			return binPath, text, fmt.Errorf("%w: %s", runErr, firstLineText(text))
		}
		return binPath, "", runErr
	}
	ffmpegCacheMu.Lock()
	ffmpegCache[cacheKey] = ffmpegRuntimeCache{
		binPath:     binPath,
		versionLine: versionLine,
		checkedAt:   time.Now(),
	}
	ffmpegCacheMu.Unlock()
	return binPath, versionLine, nil
}

// ResolveFFmpegPath returns an executable ffmpeg binary path, checking common Heroku paths
// when configured is empty or the default "ffmpeg".
func ResolveFFmpegPath(configured string) string {
	cand := strings.TrimSpace(configured)
	if cand == "" {
		cand = "ffmpeg"
	}
	if p, err := exec.LookPath(cand); err == nil {
		return p
	}
	if cand == "ffmpeg" {
		for _, fallback := range []string{"/app/vendor/ffmpeg/bin/ffmpeg", "/app/.apt/usr/bin/ffmpeg"} {
			if info, err := os.Stat(fallback); err == nil && !info.IsDir() {
				return fallback
			}
		}
	}
	return cand
}

// DiagnoseFFmpegFile probes filePath with ffmpeg and returns a compact human/log summary on error.
func DiagnoseFFmpegFile(ffmpegPath, filePath string) string {
	bin := ResolveFFmpegPath(ffmpegPath)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-hide_banner", "-v", "error", "-i", filePath, "-map", "0:a?", "-t", "0.1", "-f", "null", "-").CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if msg != "" {
		return compactDiagText(msg)
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// MediaHasVideoStream reports whether filePath actually contains a video stream.
// known is false when no usable ffmpeg/ffprobe exists on the host: in that case
// callers must not reject a track just because the check could not run.
func MediaHasVideoStream(filePath, ffmpegPath string) (hasVideo, known bool) {
	stringsTrim := strings.TrimSpace(filePath)
	if stringsTrim == "" {
		return false, false
	}
	bin, _, verErr := EnsureFFmpegRuntime(ffmpegPath)
	if verErr != nil {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	ffprobeBin := deriveFFprobePath(bin)
	if _, lpErr := exec.LookPath(ffprobeBin); lpErr == nil {
		out, pErr := exec.CommandContext(
			ctx,
			ffprobeBin,
			"-v", "error",
			"-select_streams", "v:0",
			"-show_entries", "stream=codec_type",
			"-of", "csv=p=0",
			filePath,
		).CombinedOutput()
		trimmed := strings.ToLower(strings.TrimSpace(string(out)))
		if pErr == nil {
			return strings.Contains(trimmed, "video"), true
		}
		// ffprobe failed or is inconclusive; try the ffmpeg stream listing.
	}

	// ffprobe missing or inconclusive: fall back to `ffmpeg -i` stream listing.
	// Note: `ffmpeg -i <file>` with no output always exits non-zero (exit status 1),
	// so determine `known` from parsed container markers rather than runErr.
	out, _ := exec.CommandContext(ctx, bin, "-hide_banner", "-i", filePath).CombinedOutput()
	text := strings.ToLower(string(out))
	if strings.Contains(text, "video:") {
		return true, true
	}
	if strings.Contains(text, "stream #") || strings.Contains(text, "input #0") {
		return false, true
	}
	return false, false
}

// VerifyVideoStream rejects an audio-only file that was requested as video.
// It is a no-op when the host cannot run ffmpeg, mirroring VerifyPlayableMedia.
func VerifyVideoStream(filePath, ffmpegPath string) error {
	hasVideo, known := MediaHasVideoStream(filePath, ffmpegPath)
	if !known {
		return nil
	}
	if !hasVideo {
		return errors.New("downloaded file contains no video stream (audio-only response)")
	}
	return nil
}

// VerifyPlayableMedia checks that filePath is readable audio/video when a working ffmpeg binary
// exists on the host. If ffmpeg is absent or broken on the host, it returns nil so callers don't
// delete valid downloaded tracks due to a host binary issue.
func VerifyPlayableMedia(filePath, ffmpegPath string) error {
	_, err := VerifyAndProbeDuration(filePath, ffmpegPath)
	return err
}

// VerifyAndProbeDuration verifies that filePath contains a readable audio stream and parses
// its duration in a single ffprobe invocation when available.
func VerifyAndProbeDuration(filePath, ffmpegPath string) (int, error) {
	return VerifyAndProbeMedia(filePath, ffmpegPath, false)
}

// VerifyAndProbeMedia verifies that filePath contains a readable audio stream (and a video stream
// when requireVideo is true) and parses its duration in a single ffprobe invocation when available.
func VerifyAndProbeMedia(filePath, ffmpegPath string, requireVideo bool) (int, error) {
	bin, _, verErr := EnsureFFmpegRuntime(ffmpegPath)
	if verErr != nil {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	ffprobeBin := deriveFFprobePath(bin)
	if _, lpErr := exec.LookPath(ffprobeBin); lpErr == nil {
		args := []string{
			"-v", "error",
			"-show_entries", "stream=codec_type:format=duration",
			"-of", "default=noprint_wrappers=1:nokey=0",
		}
		if !requireVideo {
			args = append([]string{"-v", "error", "-select_streams", "a:0"}, args[2:]...)
		}
		args = append(args, filePath)
		out, pErr := exec.CommandContext(ctx, ffprobeBin, args...).CombinedOutput()
		trimmed := strings.TrimSpace(string(out))
		if pErr == nil {
			hasAudio := false
			hasVideo := false
			durSec := 0
			for _, line := range strings.Split(trimmed, "\n") {
				line = strings.TrimSpace(line)
				switch {
				case strings.HasPrefix(line, "codec_type="):
					ct := strings.TrimPrefix(line, "codec_type=")
					if strings.EqualFold(ct, "audio") {
						hasAudio = true
					} else if strings.EqualFold(ct, "video") {
						hasVideo = true
					}
				case strings.HasPrefix(line, "duration="):
					if f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, "duration=")), 64); err == nil && f > 0 {
						durSec = int(math.Round(f))
					}
				}
			}
			if !hasAudio {
				return 0, errors.New("downloaded file contains no audio stream")
			}
			if requireVideo && !hasVideo {
				return 0, errors.New("downloaded file contains no video stream")
			}
			return durSec, nil
		}
		if pErr != nil && trimmed != "" {
			return 0, fmt.Errorf("invalid media file: %s", compactDiagText(trimmed))
		}
	}

	args := []string{"-hide_banner", "-v", "error", "-i", filePath, "-map", "0:a:0"}
	if requireVideo {
		args = append(args, "-map", "0:v:0")
	}
	args = append(args, "-t", "0.1", "-f", "null", "-")
	out, runErr := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if runErr != nil {
		msg := compactDiagText(string(out))
		if msg == "" {
			msg = runErr.Error()
		}
		return 0, fmt.Errorf("invalid media file: %s", msg)
	}
	return 0, nil
}

func collectSharedLibDirs(roots []string) []string {
	seen := make(map[string]struct{})
	var dirs []string
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if !d.IsDir() && strings.Contains(d.Name(), ".so") {
				dir := filepath.Dir(p)
				if _, ok := seen[dir]; !ok {
					seen[dir] = struct{}{}
					dirs = append(dirs, dir)
				}
			}
			return nil
		})
	}
	return dirs
}

func addEnvDirs(envKey string, additions []string) {
	if len(additions) == 0 {
		return
	}
	existing := os.Getenv(envKey)
	var parts []string
	seen := make(map[string]struct{})
	for _, dir := range additions {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		if _, dup := seen[dir]; !dup {
			seen[dir] = struct{}{}
			parts = append(parts, dir)
		}
	}
	if len(parts) == 0 {
		return
	}
	for _, old := range filepath.SplitList(existing) {
		old = strings.TrimSpace(old)
		if old == "" {
			continue
		}
		if _, dup := seen[old]; !dup {
			seen[old] = struct{}{}
			parts = append(parts, old)
		}
	}
	_ = os.Setenv(envKey, strings.Join(parts, string(os.PathListSeparator)))
}

func firstLineText(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return s
}

func compactDiagText(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > 2 {
		lines = lines[:2]
	}
	out := strings.Join(lines, " | ")
	if len(out) > 220 {
		out = out[:220] + "..."
	}
	return out
}

// ProbeMediaDuration returns the integer duration in seconds of a local audio/video file
// using ffprobe (derived from ffmpegPath) with an ffmpeg -i stderr fallback.
func ProbeMediaDuration(filePath, ffmpegPath string) int {
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return 0
	}
	ffmpegPath = ResolveFFmpegPath(ffmpegPath)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	ffprobeBin := deriveFFprobePath(ffmpegPath)
	if out, err := exec.CommandContext(
		ctx,
		ffprobeBin,
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		filePath,
	).Output(); err == nil {
		if f, pErr := strconv.ParseFloat(strings.TrimSpace(string(out)), 64); pErr == nil && f > 0 {
			return int(math.Round(f))
		}
	}

	raw, _ := exec.CommandContext(ctx, ffmpegPath, "-hide_banner", "-i", filePath).CombinedOutput()
	if m := ffmpegDurationRe.FindSubmatch(raw); len(m) == 4 {
		h, _ := strconv.Atoi(string(m[1]))
		min, _ := strconv.Atoi(string(m[2]))
		sec, _ := strconv.Atoi(string(m[3]))
		total := h*3600 + min*60 + sec
		if total > 0 {
			return total
		}
	}
	return 0
}

// PopulateTrackDuration fills tr.DurationSec and tr.DurationText from tr.LocalPath when missing.
func PopulateTrackDuration(tr *Track, ffmpegPath string) {
	if tr == nil || tr.LocalPath == "" {
		return
	}
	if tr.DurationSec <= 0 && tr.DurationText != "" {
		tr.DurationSec = ParseDuration(tr.DurationText)
	}
	if tr.DurationSec <= 0 {
		if secs := ProbeMediaDuration(tr.LocalPath, ffmpegPath); secs > 0 {
			tr.DurationSec = secs
		}
	}
	if tr.DurationSec > 0 && (tr.DurationText == "" || tr.DurationText == "0:00") {
		tr.DurationText = FormatDuration(tr.DurationSec)
	}
}

func deriveFFprobePath(ffmpegPath string) string {
	dir, base := filepath.Split(ffmpegPath)
	if strings.Contains(base, "ffmpeg") {
		return dir + strings.Replace(base, "ffmpeg", "ffprobe", 1)
	}
	return "ffprobe"
}
