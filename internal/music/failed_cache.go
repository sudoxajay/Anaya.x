package music

import (
	"strings"
	"sync"
	"time"
)

const failedTrackTTL = 10 * time.Minute

type failedTrackCache struct {
	mu      sync.RWMutex
	entries map[string]time.Time
}

var globalFailedTracks = &failedTrackCache{
	entries: make(map[string]time.Time),
}

// MarkTrackFailed records a track ID as recently unplayable/failing so Autoplay
// avoids retrying broken streams for the failedTrackTTL window.
func MarkTrackFailed(trackID string) {
	id := strings.TrimSpace(trackID)
	if id == "" {
		return
	}
	now := time.Now()
	globalFailedTracks.mu.Lock()
	globalFailedTracks.entries[id] = now
	for k, ts := range globalFailedTracks.entries {
		if now.Sub(ts) >= failedTrackTTL {
			delete(globalFailedTracks.entries, k)
		}
	}
	globalFailedTracks.mu.Unlock()
}

// IsTrackFailedRecently reports whether trackID failed download within the last 10 minutes.
func IsTrackFailedRecently(trackID string) bool {
	id := strings.TrimSpace(trackID)
	if id == "" {
		return false
	}
	now := time.Now()
	globalFailedTracks.mu.RLock()
	ts, ok := globalFailedTracks.entries[id]
	globalFailedTracks.mu.RUnlock()
	if !ok {
		return false
	}
	if now.Sub(ts) >= failedTrackTTL {
		globalFailedTracks.mu.Lock()
		if cur, exists := globalFailedTracks.entries[id]; exists && time.Since(cur) >= failedTrackTTL {
			delete(globalFailedTracks.entries, id)
		}
		globalFailedTracks.mu.Unlock()
		return false
	}
	return true
}
