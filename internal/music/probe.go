package music

import (
	"context"
	"math"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var ffmpegDurationRe = regexp.MustCompile(`Duration:\s*(\d{2}):(\d{2}):(\d{2})(?:\.\d+)?`)

// ProbeMediaDuration returns the integer duration in seconds of a local audio/video file
// using ffprobe (derived from ffmpegPath) with an ffmpeg -i stderr fallback.
func ProbeMediaDuration(filePath, ffmpegPath string) int {
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return 0
	}
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}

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
