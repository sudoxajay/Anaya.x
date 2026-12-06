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
	"time"
)

var ffmpegDurationRe = regexp.MustCompile(`Duration:\s*(\d{2}):(\d{2}):(\d{2})(?:\.\d+)?`)

// EnsureFFmpegRuntime resolves the ffmpeg binary, wires Heroku apt/vendor library paths into
// PATH and LD_LIBRARY_PATH when present, and verifies `ffmpeg -version` succeeds.
func EnsureFFmpegRuntime(configured string) (binPath, versionLine string, err error) {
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

// VerifyPlayableMedia checks that filePath is readable audio/video when a working ffmpeg binary
// exists on the host. If ffmpeg is absent or broken on the host, it returns nil so callers don't
// delete valid downloaded tracks due to a host binary issue.
func VerifyPlayableMedia(filePath, ffmpegPath string) error {
	bin, _, verErr := EnsureFFmpegRuntime(ffmpegPath)
	if verErr != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	ffprobeBin := deriveFFprobePath(bin)
	if _, lpErr := exec.LookPath(ffprobeBin); lpErr == nil {
		out, pErr := exec.CommandContext(
			ctx,
			ffprobeBin,
			"-v", "error",
			"-select_streams", "a:0",
			"-show_entries", "stream=codec_type",
			"-of", "csv=p=0",
			filePath,
		).CombinedOutput()
		trimmed := strings.TrimSpace(string(out))
		if pErr == nil && strings.Contains(strings.ToLower(trimmed), "audio") {
			return nil
		}
		if pErr == nil && trimmed == "" {
			return errors.New("downloaded file contains no audio stream")
		}
		if pErr != nil && trimmed != "" {
			return fmt.Errorf("invalid media file: %s", compactDiagText(trimmed))
		}
	}

	out, runErr := exec.CommandContext(ctx, bin, "-hide_banner", "-v", "error", "-i", filePath, "-map", "0:a:0", "-t", "0.1", "-f", "null", "-").CombinedOutput()
	if runErr != nil {
		msg := compactDiagText(string(out))
		if msg == "" {
			msg = runErr.Error()
		}
		return fmt.Errorf("invalid media file: %s", msg)
	}
	return nil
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
