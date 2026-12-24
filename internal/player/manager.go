package player

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
	"anayamusic/internal/database"
	"anayamusic/internal/keyboards"
	"anayamusic/internal/music"
	"anayamusic/internal/voice"
)

// ErrMissingInvitePerm is returned when the bot lacks Invite Users via Link permission
// required to invite the assistant userbot into the target chat.
var ErrMissingInvitePerm = errors.New("» ʙᴏᴛ ʀᴇǫᴜɪʀᴇs ɪɴᴠɪᴛᴇ ᴜsᴇʀs ᴠɪᴀ ʟɪɴᴋ ᴘᴇʀᴍɪssɪᴏɴ ᴛᴏ ɪɴᴠɪᴛᴇ ᴀssɪsᴛᴀɴᴛ ᴛᴏ ʏᴏᴜʀ ᴄʜᴀᴛ.")

// ErrTrackNotFound is returned when the requested track cannot be fetched or downloaded.
var ErrTrackNotFound = errors.New("track not found")

// VoiceEngine defines voice-chat operations consumed by Manager.
// *voice.Manager implements this interface.
type VoiceEngine interface {
	OnStreamEnd(fn voice.StreamEndFunc)
	Play(ctx context.Context, chatID int64, filePath string, isVideo bool, speed float64) error
	Pause(chatID int64) (bool, error)
	Resume(chatID int64) (bool, error)
	SeekBy(chatID int64, deltaMs int64) error
	TimeMs(chatID int64) (uint64, error)
	Leave(chatID int64) error
	Ready() bool
	AssistantInfo() (int64, string)
	JoinInviteLink(invite string) error
	ActiveCalls() []int64
	Close()
}

type callLifecycleEngine interface {
	OnCallEnded(fn func(chatID int64))
	HasOpenGroupCall(chatID int64) (bool, error)
	PlayExisting(ctx context.Context, chatID int64, filePath string, isVideo bool, speed float64) error
}

// QueuedTrack holds track metadata and requester info inside a chat queue.
const autoplayRequesterName = "♪ ᴀᴜᴛᴏᴘʟᴀʏ"

type QueuedTrack struct {
	Track         *music.Track
	RequesterID   int64
	RequesterName string
	IsVideo       bool
	IsAutoplay    bool
	Verified      bool
}

// ChatState holds active playback, queue, history, and pre-fetched autoplay state for one chat.
type ChatState struct {
	opMu sync.Mutex // serializes playback start/force/advance/stop transitions
	mu   sync.Mutex

	ChatID           int64
	CallChatID       int64 // equals ChatID unless /cplay links a channel
	Current          *QueuedTrack
	Queue            []*QueuedTrack
	PreparedAutoplay *QueuedTrack
	// PreparedAutoplayNext is a second pre-downloaded track queued behind PreparedAutoplay.
	PreparedAutoplayNext *QueuedTrack
	SessionVibe          *music.VibeProfile
	LastManualVibe       *music.VibeProfile
	VibeHistory          []music.VibeProfile
	AutoplayPool         []music.Track
	PrefetchCancel       context.CancelFunc
	OpGen                uint64
	PlayedIDs            map[string]struct{}
	PlayedTitles         map[string]struct{}
	// PlayedIDOrder/PlayedTitleOrder remember insertion order so the played memory rolls
	// (oldest forgotten first) instead of being wiped all at once.
	PlayedIDOrder    []string
	PlayedTitleOrder []string
	// RecentTracks (oldest first) feed multi-seed Autoplay radio.
	RecentTracks []music.Track
	// SkippedArtists holds artist keys of Autoplay picks the user skipped within seconds.
	SkippedArtists []string
	// FavArtists counts artists the chat played on purpose (manual /play), used to boost familiar singers.
	FavArtists map[string]int
	// RecentArtists holds artist keys of the last few tracks so Autoplay avoids bouncing back to them.
	RecentArtists        []string
	IsPlaying            bool
	IsPaused             bool
	LoopMode             database.LoopMode
	Autoplay             bool
	Speed                float64
	PanelChatID          int64
	PanelMessageID       int64
	PanelThumbID         string
	PanelThumbRef        string
	LastRenderKey        string
	ColorPhase           int
	RateLimitUntil       time.Time
	AssistantJoinedUntil time.Time
	StartedAt            time.Time
	BaseOffsetSec        int
}

// Manager coordinates multi-group music playback across all Telegram chats.
type Manager struct {
	cfg    *config.Config
	db     *database.Store
	music  *music.Service
	voice  VoiceEngine
	bot    *gotgbot.Bot
	logger *slog.Logger

	rootCtx context.Context
	mu      sync.RWMutex
	chats   map[int64]*ChatState
}

// NewManager initializes the playback manager and wires voice-chat stream-end hooks.
func NewManager(
	rootCtx context.Context,
	cfg *config.Config,
	db *database.Store,
	musicSvc *music.Service,
	voiceMgr VoiceEngine,
	bot *gotgbot.Bot,
	logger *slog.Logger,
) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	m := &Manager{
		cfg:     cfg,
		db:      db,
		music:   musicSvc,
		voice:   voiceMgr,
		bot:     bot,
		logger:  logger,
		rootCtx: rootCtx,
		chats:   make(map[int64]*ChatState),
	}

	voiceMgr.OnStreamEnd(func(callChatID int64, streamErr error) {
		m.handleStreamEnd(callChatID, streamErr)
	})
	if lc, ok := voiceMgr.(callLifecycleEngine); ok {
		lc.OnCallEnded(func(callChatID int64) {
			m.HandleCallEnded(m.rootCtx, callChatID)
		})
	}
	return m
}

// getOrCreateState returns the ChatState for chatID, hydrating loop/autoplay/cplay/history from MongoDB.
func (m *Manager) getOrCreateState(ctx context.Context, chatID int64) *ChatState {
	m.mu.RLock()
	st, ok := m.chats[chatID]
	m.mu.RUnlock()
	if ok {
		return st
	}

	loopMode := database.LoopOff
	autoplay := m.cfg.AutoplayDefault
	callChatID := chatID
	playedIDs := make(map[string]struct{})
	playedTitles := make(map[string]struct{})
	var playedIDOrder, playedTitleOrder []string
	favArtists := make(map[string]int)

	if m.db != nil {
		if cs, err := m.db.GetOrCreateChat(ctx, chatID, "", m.cfg.AutoplayDefault); err == nil && cs != nil {
			if cs.LoopMode != "" {
				loopMode = cs.LoopMode
			}
			autoplay = cs.Autoplay
			if cs.CPlayChannelID != 0 {
				callChatID = cs.CPlayChannelID
			}
		}
		if recs, err := m.db.RecentChatPlays(ctx, chatID, 40); err == nil {
			// recs are newest first; walk oldest to newest so eviction order is correct.
			for i := len(recs) - 1; i >= 0; i-- {
				rec := recs[i]
				if rec.VideoID != "" {
					if _, dup := playedIDs[rec.VideoID]; !dup {
						playedIDs[rec.VideoID] = struct{}{}
						playedIDOrder = append(playedIDOrder, rec.VideoID)
					}
				}
				if norm := music.NormalizeTitle(rec.Title); norm != "" {
					if _, dup := playedTitles[norm]; !dup {
						playedTitles[norm] = struct{}{}
						playedTitleOrder = append(playedTitleOrder, norm)
					}
				}
				// UserID 0 means the track was an Autoplay pick, not something a person chose.
				if rec.UserID != 0 {
					for _, k := range music.ArtistKeys(music.Track{Title: rec.Title, Artist: rec.Artist}) {
						favArtists[k]++
					}
				}
			}
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, exists := m.chats[chatID]; exists {
		return existing
	}
	st = &ChatState{
		ChatID:           chatID,
		CallChatID:       callChatID,
		PlayedIDs:        playedIDs,
		PlayedTitles:     playedTitles,
		PlayedIDOrder:    playedIDOrder,
		PlayedTitleOrder: playedTitleOrder,
		FavArtists:       favArtists,
		LoopMode:         loopMode,
		Autoplay:         autoplay,
		Speed:            1.0,
	}
	m.chats[chatID] = st
	return st
}

func (m *Manager) findStateByCallChat(callChatID int64) *ChatState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if st, ok := m.chats[callChatID]; ok && st.CallChatID == callChatID {
		return st
	}
	for _, st := range m.chats {
		if st.CallChatID == callChatID {
			return st
		}
	}
	return nil
}

// EnqueueAndPlay starts playback immediately if idle, or appends tracks to the chat queue.
func (m *Manager) EnqueueAndPlay(
	ctx context.Context,
	chatID int64,
	useChannel bool,
	requesterID int64,
	requesterName string,
	tracks []music.Track,
	isVideo bool,
) (started bool, queuePos int, playedTrack *music.Track, err error) {
	if len(tracks) == 0 {
		return false, 0, nil, errors.New("no tracks provided")
	}

	st := m.getOrCreateState(ctx, chatID)
	items := toQueuedTracks(tracks, requesterID, requesterName, isVideo)

	// Pre-download track 0 before acquiring st.opMu when the chat is idle (or may become idle)
	// so concurrent /play or /skip downloads never serialize behind each other.
	st.mu.Lock()
	currentlyIdle := !st.IsPlaying || st.Current == nil
	st.mu.Unlock()
	if currentlyIdle {
		if dlErr := m.ensureTrackDownloaded(ctx, items[0]); dlErr != nil {
			return false, 0, nil, dlErr
		}
	}

	st.opMu.Lock()
	defer st.opMu.Unlock()

	st.mu.Lock()

	if err := m.applyTargetCallLocked(ctx, st, chatID, useChannel); err != nil {
		st.mu.Unlock()
		return false, 0, nil, err
	}

	if len(st.Queue)+len(tracks) > m.cfg.MaxQueueSize {
		allowed := m.cfg.MaxQueueSize - len(st.Queue)
		if allowed <= 0 {
			st.mu.Unlock()
			return false, 0, nil, fmt.Errorf("queue limit (%d) reached", m.cfg.MaxQueueSize)
		}
		items = items[:allowed]
	}

	if st.IsPlaying && st.Current != nil {
		startPos := len(st.Queue) + 1
		st.Queue = append(st.Queue, items...)
		// Manual queue supersedes any previously pre-fetched autoplay track.
		cancelPrefetchLocked(st)
		st.PreparedAutoplay = nil
		st.PreparedAutoplayNext = nil
		st.AutoplayPool = nil
		st.mu.Unlock()
		return false, startPos, items[0].Track, nil
	}

	qt := items[0]
	if len(items) > 1 {
		st.Queue = append(st.Queue, items[1:]...)
	}
	callChatID := st.CallChatID
	speed := st.Speed
	st.OpGen++
	gen := st.OpGen
	st.Current = qt
	m.updateSessionVibeLocked(st, qt.Track, !qt.IsAutoplay)
	st.IsPlaying = true
	st.IsPaused = false
	st.BaseOffsetSec = 0
	cancelPrefetchLocked(st)
	st.PreparedAutoplay = nil
	st.PreparedAutoplayNext = nil
	st.AutoplayPool = nil
	st.mu.Unlock()

	if err := m.startTrackLockedOut(ctx, st, callChatID, qt, speed, true, gen); err != nil {
		st.mu.Lock()
		if st.OpGen == gen {
			st.IsPlaying = false
			st.Current = nil
		}
		st.mu.Unlock()
		return false, 0, nil, err
	}

	return true, 0, qt.Track, nil
}

// ForcePlay immediately interrupts the active stream and starts tracks[0] now
// without discarding any pending songs already queued in the chat.
func (m *Manager) ForcePlay(
	ctx context.Context,
	chatID int64,
	useChannel bool,
	requesterID int64,
	requesterName string,
	tracks []music.Track,
	isVideo bool,
) (*music.Track, error) {
	if len(tracks) == 0 {
		return nil, errors.New("no tracks provided")
	}

	st := m.getOrCreateState(ctx, chatID)
	items := toQueuedTracks(tracks, requesterID, requesterName, isVideo)
	qt := items[0]

	// Pre-download before locking/interrupting the currently playing track so a failed
	// download doesn't break active playback and OnStreamEnd cannot race during fetch.
	if err := m.ensureTrackDownloaded(ctx, qt); err != nil {
		return nil, err
	}

	st.opMu.Lock()
	defer st.opMu.Unlock()

	st.mu.Lock()
	if err := m.applyTargetCallLocked(ctx, st, chatID, useChannel); err != nil {
		st.mu.Unlock()
		return nil, err
	}

	if len(items) > 1 {
		combined := make([]*QueuedTrack, 0, len(items)-1+len(st.Queue))
		combined = append(combined, items[1:]...)
		combined = append(combined, st.Queue...)
		if len(combined) > m.cfg.MaxQueueSize {
			combined = combined[:m.cfg.MaxQueueSize]
		}
		st.Queue = combined
	}

	callChatID := st.CallChatID
	speed := st.Speed
	st.OpGen++
	gen := st.OpGen
	st.Current = qt
	m.updateSessionVibeLocked(st, qt.Track, !qt.IsAutoplay)
	st.IsPlaying = true
	st.IsPaused = false
	st.BaseOffsetSec = 0
	cancelPrefetchLocked(st)
	st.PreparedAutoplay = nil
	st.PreparedAutoplayNext = nil
	st.AutoplayPool = nil
	st.mu.Unlock()

	if err := m.startTrackLockedOut(ctx, st, callChatID, qt, speed, true, gen); err != nil {
		st.mu.Lock()
		if st.OpGen == gen {
			st.IsPlaying = false
			st.Current = nil
		}
		st.mu.Unlock()
		return nil, err
	}
	return qt.Track, nil
}

func (m *Manager) applyTargetCallLocked(ctx context.Context, st *ChatState, chatID int64, useChannel bool) error {
	if useChannel && m.db != nil {
		if cs, dbErr := m.db.GetOrCreateChat(ctx, chatID, "", m.cfg.AutoplayDefault); dbErr == nil && cs.CPlayChannelID != 0 {
			st.CallChatID = cs.CPlayChannelID
			return nil
		}
		return errors.New("no channel linked yet; use /channelplay <channel_id> first")
	}
	st.CallChatID = chatID
	return nil
}

func toQueuedTracks(tracks []music.Track, requesterID int64, requesterName string, isVideo bool) []*QueuedTrack {
	items := make([]*QueuedTrack, 0, len(tracks))
	for i := range tracks {
		tr := tracks[i]
		items = append(items, &QueuedTrack{
			Track:         &tr,
			RequesterID:   requesterID,
			RequesterName: requesterName,
			IsVideo:       isVideo,
		})
	}
	return items
}

func (m *Manager) ensureTrackDownloaded(ctx context.Context, qt *QueuedTrack) error {
	if qt == nil || qt.Track == nil {
		return ErrTrackNotFound
	}
	filePath := qt.Track.LocalPath
	if filePath != "" {
		if info, err := os.Stat(filePath); err == nil && info.Size() >= 1024 {
			if qt.Verified {
				return nil
			}
			durSec, vErr := music.VerifyAndProbeMedia(filePath, m.cfg.FFmpegPath, qt.IsVideo)
			if vErr == nil {
				if qt.Track.DurationSec <= 0 && durSec > 0 {
					qt.Track.DurationSec = durSec
					qt.Track.DurationText = music.FormatDuration(durSec)
				}
				music.PopulateTrackDuration(qt.Track, m.cfg.FFmpegPath)
				qt.Verified = true
				return nil
			}
			m.logger.Warn("discarding unreadable cached media file", "path", filePath, "error", vErr)
			_ = os.Remove(filePath)
			m.music.InvalidateFile(qt.Track, qt.IsVideo)
		}
		qt.Track.LocalPath = ""
		qt.Verified = false
	}
	dlCtx, cancel := context.WithTimeout(ctx, m.cfg.DownloadTimeout)
	defer cancel()
	downloadedPath, srcName, err := m.music.DownloadTrack(dlCtx, qt.Track, qt.IsVideo)
	if err == nil && downloadedPath != "" {
		durSec, vErr := music.VerifyAndProbeMedia(downloadedPath, m.cfg.FFmpegPath, qt.IsVideo)
		if vErr != nil {
			m.logger.Warn("downloaded file failed media verification", "path", downloadedPath, "source", srcName, "error", vErr)
			_ = os.Remove(downloadedPath)
			m.music.InvalidateFile(qt.Track, qt.IsVideo)
			if qt.IsAutoplay && qt.Track != nil {
				music.MarkTrackFailed(qt.Track.ID)
			}
			return fmt.Errorf("%w: %v", ErrTrackNotFound, vErr)
		}
		if qt.Track.DurationSec <= 0 && durSec > 0 {
			qt.Track.DurationSec = durSec
			qt.Track.DurationText = music.FormatDuration(durSec)
		}
	}
	if err != nil && qt.IsAutoplay && qt.Track != nil && !music.IsConfigOrAuthError(err) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		music.MarkTrackFailed(qt.Track.ID)
	}
	if err != nil {
		m.logger.Warn("track download failed", "track_id", qt.Track.ID, "title", qt.Track.Title, "video", qt.IsVideo, "error", err)
		if music.IsConfigOrAuthError(err) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrTrackNotFound, err)
	}
	qt.Track.LocalPath = downloadedPath
	qt.Verified = true
	if srcName != "" && srcName != "cache" {
		qt.Track.Source = srcName
	}
	music.PopulateTrackDuration(qt.Track, m.cfg.FFmpegPath)
	return nil
}

func (m *Manager) startTrackLockedOut(ctx context.Context, st *ChatState, callChatID int64, qt *QueuedTrack, speed float64, allowCreateVC bool, expectedGen uint64) error {
	if err := m.ensureTrackDownloaded(ctx, qt); err != nil {
		return err
	}
	filePath := qt.Track.LocalPath

	st.mu.Lock()
	stale := st.OpGen != expectedGen || !st.IsPlaying
	st.mu.Unlock()
	if stale {
		return context.Canceled
	}

	if err := m.playVoiceWithPeerRetry(ctx, callChatID, filePath, qt.IsVideo, speed, allowCreateVC); err != nil {
		return err
	}

	st.mu.Lock()
	if st.OpGen != expectedGen || !st.IsPlaying {
		st.mu.Unlock()
		_ = m.voice.Leave(callChatID)
		return context.Canceled
	}
	st.StartedAt = time.Now()
	st.BaseOffsetSec = 0
	st.IsPlaying = true
	st.IsPaused = false
	recordPlayedLocked(st, qt.Track)
	st.mu.Unlock()

	if m.db != nil {
		go func(chatID, userID int64, tr music.Track) {
			_ = m.db.RecordPlay(context.Background(), database.PlayRecord{
				ChatID:      chatID,
				UserID:      userID,
				VideoID:     tr.ID,
				Title:       tr.Title,
				Artist:      tr.Artist,
				DurationSec: tr.DurationSec,
				Source:      tr.Source,
			})
		}(st.ChatID, qt.RequesterID, *qt.Track)
	}

	go m.publishNowPlaying(st, expectedGen)
	m.scheduleAutoplayPrefetch(st)
	return nil
}

const (
	maxPlayedMemory    = 150 // tracks remembered so Autoplay never repeats them
	maxRecentArtists   = 5   // Spotify-radio style cooldown: avoid repeating same singer back-to-back (~2-3 songs)
	maxArtistsPerTrack = 2   // store primary lead singers per song so co-credits don't exhaust cooldown
	maxRecentTracks    = 6   // seeds available for multi-seed radio
	maxSkippedArtists  = 10  // artist keys penalised after quick skips
	maxAutoplayPool    = 3   // keep spare pool compact so Autoplay re-anchors on newest track frequently
)

func recordPlayedLocked(st *ChatState, tr *music.Track) {
	if tr == nil {
		return
	}
	if st.PlayedIDs == nil {
		st.PlayedIDs = make(map[string]struct{})
	}
	if st.PlayedTitles == nil {
		st.PlayedTitles = make(map[string]struct{})
	}
	if tr.ID != "" {
		if _, seen := st.PlayedIDs[tr.ID]; !seen {
			st.PlayedIDs[tr.ID] = struct{}{}
			st.PlayedIDOrder = append(st.PlayedIDOrder, tr.ID)
			for len(st.PlayedIDOrder) > maxPlayedMemory {
				delete(st.PlayedIDs, st.PlayedIDOrder[0])
				st.PlayedIDOrder = st.PlayedIDOrder[1:]
			}
		}
	}
	if norm := music.NormalizeTitle(tr.Title); norm != "" {
		if _, seen := st.PlayedTitles[norm]; !seen {
			st.PlayedTitles[norm] = struct{}{}
			st.PlayedTitleOrder = append(st.PlayedTitleOrder, norm)
			for len(st.PlayedTitleOrder) > maxPlayedMemory {
				delete(st.PlayedTitles, st.PlayedTitleOrder[0])
				st.PlayedTitleOrder = st.PlayedTitleOrder[1:]
			}
		}
	}
	keys := music.ArtistKeys(*tr)
	if len(keys) > maxArtistsPerTrack {
		keys = keys[:maxArtistsPerTrack]
	}
	st.RecentArtists = append(st.RecentArtists, keys...)
	if len(st.RecentArtists) > maxRecentArtists {
		st.RecentArtists = st.RecentArtists[len(st.RecentArtists)-maxRecentArtists:]
	}
	cp := *tr
	cp.LocalPath = ""
	cp.DirectURL = ""
	st.RecentTracks = append(st.RecentTracks, cp)
	if len(st.RecentTracks) > maxRecentTracks {
		st.RecentTracks = st.RecentTracks[len(st.RecentTracks)-maxRecentTracks:]
	}
}

func trackMatchesArtistSet(tr *music.Track, artistSet map[string]struct{}) bool {
	if tr == nil || len(artistSet) == 0 {
		return false
	}
	for _, k := range music.ArtistKeys(*tr) {
		if _, hit := artistSet[k]; hit {
			return true
		}
	}
	return false
}

// recordSkipLocked penalises an Autoplay pick the user skipped within seconds: its singers are
// avoided for a while, preloaded tracks by that singer are purged, and vibe history rolls back.
func recordSkipLocked(st *ChatState, qt *QueuedTrack) {
	if qt == nil || qt.Track == nil || !qt.IsAutoplay {
		return
	}
	st.SkippedArtists = append(st.SkippedArtists, music.ArtistKeys(*qt.Track)...)
	if len(st.SkippedArtists) > maxSkippedArtists {
		st.SkippedArtists = st.SkippedArtists[len(st.SkippedArtists)-maxSkippedArtists:]
	}
	skipped := make(map[string]struct{}, len(st.SkippedArtists))
	for _, k := range st.SkippedArtists {
		skipped[k] = struct{}{}
	}
	if st.PreparedAutoplay != nil && trackMatchesArtistSet(st.PreparedAutoplay.Track, skipped) {
		st.PreparedAutoplay = nil
	}
	if st.PreparedAutoplayNext != nil && trackMatchesArtistSet(st.PreparedAutoplayNext.Track, skipped) {
		st.PreparedAutoplayNext = nil
	}
	if n := len(st.VibeHistory); n > 0 {
		st.VibeHistory = st.VibeHistory[:n-1]
		if len(st.VibeHistory) > 0 {
			agg := music.ComputeWeightedSessionVibe(st.VibeHistory, st.LastManualVibe)
			st.SessionVibe = &agg
		}
	}
}

// bumpFavArtistsLocked counts the singers of a track a person chose on purpose.
func bumpFavArtistsLocked(st *ChatState, tr *music.Track) {
	if tr == nil {
		return
	}
	if st.FavArtists == nil || len(st.FavArtists) > 300 {
		st.FavArtists = make(map[string]int)
	}
	for _, k := range music.ArtistKeys(*tr) {
		st.FavArtists[k]++
	}
}

// autoplayHintsLocked builds the multi-seed and favourite-artist hints for Autoplay discovery.
func autoplayHintsLocked(st *ChatState, seedID string) *music.AutoplayHints {
	h := &music.AutoplayHints{}
	skipped := make(map[string]struct{}, len(st.SkippedArtists))
	for _, k := range st.SkippedArtists {
		skipped[k] = struct{}{}
	}
	for i := len(st.RecentTracks) - 1; i >= 0 && len(h.ExtraSeeds) < 3; i-- {
		t := st.RecentTracks[i]
		if t.ID == "" || t.ID == seedID {
			continue
		}
		bad := false
		for _, k := range music.ArtistKeys(t) {
			if _, hit := skipped[k]; hit {
				bad = true
				break
			}
		}
		if !bad {
			h.ExtraSeeds = append(h.ExtraSeeds, t)
		}
	}
	if len(st.FavArtists) > 0 {
		h.FavArtists = maps.Clone(st.FavArtists)
	}
	return h
}

func recentArtistSet(st *ChatState) map[string]struct{} {
	out := make(map[string]struct{}, len(st.RecentArtists))
	for _, k := range st.RecentArtists {
		out[k] = struct{}{}
	}
	return out
}

func autoplayExclusionSetsLocked(st *ChatState, extra *music.Track) (excludeIDs, excludeTitles, avoidArtists map[string]struct{}) {
	excludeIDs = maps.Clone(st.PlayedIDs)
	if excludeIDs == nil {
		excludeIDs = make(map[string]struct{})
	}
	excludeTitles = maps.Clone(st.PlayedTitles)
	if excludeTitles == nil {
		excludeTitles = make(map[string]struct{})
	}
	avoidArtists = recentArtistSet(st)
	for _, k := range st.SkippedArtists {
		avoidArtists[k] = struct{}{}
	}
	if extra != nil {
		if extra.ID != "" {
			excludeIDs[extra.ID] = struct{}{}
		}
		if norm := music.NormalizeTitle(extra.Title); norm != "" {
			excludeTitles[norm] = struct{}{}
		}
		for _, k := range music.ArtistKeys(*extra) {
			avoidArtists[k] = struct{}{}
		}
	}
	return excludeIDs, excludeTitles, avoidArtists
}

func cancelPrefetchLocked(st *ChatState) {
	if st.PrefetchCancel != nil {
		st.PrefetchCancel()
		st.PrefetchCancel = nil
	}
}

// filterPoolLocked returns unplayed, quality-eligible tracks from st.AutoplayPool matching isVid.
func filterPoolLocked(st *ChatState, isVid bool) []music.Track {
	if len(st.AutoplayPool) == 0 {
		return nil
	}
	avoid := make(map[string]struct{}, len(st.SkippedArtists)+4)
	for _, k := range st.SkippedArtists {
		avoid[k] = struct{}{}
	}
	if st.Current != nil && st.Current.Track != nil {
		for _, k := range music.ArtistKeys(*st.Current.Track) {
			avoid[k] = struct{}{}
		}
	}

	out := make([]music.Track, 0, len(st.AutoplayPool))
	for _, c := range st.AutoplayPool {
		if c.ID == "" || music.IsTrackFailedRecently(c.ID) {
			continue
		}
		if st.Current != nil && st.Current.Track != nil && c.ID == st.Current.Track.ID {
			continue
		}
		if _, seen := st.PlayedIDs[c.ID]; seen {
			continue
		}
		if norm := music.NormalizeTitle(c.Title); norm != "" {
			if st.Current != nil && st.Current.Track != nil && norm == music.NormalizeTitle(st.Current.Track.Title) {
				continue
			}
			if _, seenT := st.PlayedTitles[norm]; seenT {
				continue
			}
		}
		if trackMatchesArtistSet(&c, avoid) {
			continue
		}
		if st.SessionVibe != nil && st.SessionVibe.Known() {
			if music.VibeScore(*st.SessionVibe, music.ClassifyVibe(c)) < 0 {
				continue
			}
		}
		c.IsVideo = isVid
		out = append(out, c)
	}
	return out
}

func trimAutoplayPool(in []music.Track, limit int) []music.Track {
	if limit <= 0 || len(in) == 0 {
		return nil
	}
	if len(in) > limit {
		in = in[:limit]
	}
	return append([]music.Track(nil), in...)
}

// SuspendPrefetch cancels any in-flight Autoplay prefetch so a user's /play gets the full
// network/API capacity instead of competing with background searches and downloads.
func (m *Manager) SuspendPrefetch(ctx context.Context, chatID int64) {
	st := m.getOrCreateState(ctx, chatID)
	st.mu.Lock()
	cancelPrefetchLocked(st)
	st.mu.Unlock()
}

// ResumePrefetch restarts Autoplay prefetch (after SuspendPrefetch) when nothing new was queued.
func (m *Manager) ResumePrefetch(ctx context.Context, chatID int64) {
	m.scheduleAutoplayPrefetch(m.getOrCreateState(ctx, chatID))
}

// scheduleAutoplayPrefetch finds and pre-downloads the next similar track in the background
// while the current track is playing, so ending or skipping starts Autoplay instantaneously.
func (m *Manager) scheduleAutoplayPrefetch(st *ChatState) {
	st.mu.Lock()
	cancelPrefetchLocked(st)

	if !st.Autoplay || !st.IsPlaying || st.Current == nil || st.Current.Track == nil || len(st.Queue) > 0 {
		st.PreparedAutoplay = nil
		st.PreparedAutoplayNext = nil
		st.mu.Unlock()
		return
	}
	if st.PreparedAutoplay != nil && st.PreparedAutoplay.Track != nil && st.PreparedAutoplay.Track.LocalPath != "" {
		if info, err := os.Stat(st.PreparedAutoplay.Track.LocalPath); err == nil && info.Size() >= 1024 {
			if st.PreparedAutoplayNext == nil {
				seedID := st.Current.Track.ID
				ctx2, cancel2 := context.WithTimeout(m.rootCtx, 60*time.Second)
				st.PrefetchCancel = cancel2
				st.mu.Unlock()
				go func() {
					defer cancel2()
					m.prefetchSecondAutoplay(ctx2, st, seedID)
				}()
				return
			}
			st.mu.Unlock()
			return
		}
		st.PreparedAutoplay = nil
		st.PreparedAutoplayNext = nil
	}

	seedTrack := *st.Current.Track
	sessVibe := m.sessionVibeLocked(st)
	isVid := st.Current.IsVideo

	excludeIDs, excludeTitles, avoidArtists := autoplayExclusionSetsLocked(st, nil)
	hints := autoplayHintsLocked(st, seedTrack.ID)
	warmPool := filterPoolLocked(st, isVid)
	prefetchCtx, cancel := context.WithTimeout(m.rootCtx, 60*time.Second)
	st.PrefetchCancel = cancel
	st.mu.Unlock()

	go func() {
		defer cancel()

		candidates := warmPool
		if len(candidates) == 0 {
			found, err := m.music.FindRelatedCandidatesHinted(prefetchCtx, &seedTrack, sessVibe, hints, excludeIDs, excludeTitles, avoidArtists)
			if err != nil || len(found) == 0 {
				if err != nil && prefetchCtx.Err() == nil {
					m.logger.Debug("autoplay prefetch search missed", "chat_id", st.ChatID, "seed", seedTrack.Title, "error", err)
				}
				return
			}
			candidates = found
		}

		// Try up to 4 ranked candidates, verifying media playability in the background
		// so a dead or corrupt upstream stream never stalls or kills the VC on track change.
		var chosen *QueuedTrack
		var remaining []music.Track
		limit := len(candidates)
		if limit > 4 {
			limit = 4
		}
		for i := 0; i < limit; i++ {
			if prefetchCtx.Err() != nil {
				return
			}
			cand := candidates[i]
			qt := &QueuedTrack{
				Track:         &cand,
				RequesterID:   0,
				RequesterName: autoplayRequesterName,
				IsAutoplay:    true,
				IsVideo:       isVid,
			}
			candCtx, candCancel := context.WithTimeout(prefetchCtx, 15*time.Second)
			err := m.ensureTrackDownloaded(candCtx, qt)
			candCancel()
			if err != nil {
				if prefetchCtx.Err() == nil && !music.IsConfigOrAuthError(err) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
					music.MarkTrackFailed(cand.ID)
					m.logger.Debug("autoplay prefetch candidate failed, trying next", "chat_id", st.ChatID, "track", cand.Title, "error", err)
				}
				continue
			}
			chosen = qt
			if i+1 < len(candidates) {
				remaining = append(remaining, candidates[i+1:]...)
			}
			break
		}
		if chosen == nil {
			return
		}

		st.mu.Lock()
		stillEligible := prefetchCtx.Err() == nil &&
			st.Autoplay &&
			st.IsPlaying &&
			st.Current != nil &&
			st.Current.Track != nil &&
			st.Current.Track.ID == seedTrack.ID &&
			len(st.Queue) == 0
		if stillEligible {
			st.PreparedAutoplay = chosen
			st.AutoplayPool = trimAutoplayPool(remaining, maxAutoplayPool)
		}
		st.mu.Unlock()

		if stillEligible {
			m.logger.Info("autoplay track preloaded and ready", "chat_id", st.ChatID, "seed", seedTrack.Title, "next", chosen.Track.Title)
			m.refreshPanel(st)
			m.prefetchSecondAutoplay(prefetchCtx, st, seedTrack.ID)
		}
	}()
}

// prefetchSecondAutoplay pre-downloads one more track behind the prepared Autoplay track
// (preferring a different singer than it) so consecutive skips and track ends are instant.
func (m *Manager) prefetchSecondAutoplay(ctx context.Context, st *ChatState, seedID string) {
	st.mu.Lock()
	head := st.PreparedAutoplay
	if ctx.Err() != nil || !st.Autoplay || !st.IsPlaying || st.Current == nil || st.Current.Track == nil ||
		st.Current.Track.ID != seedID || len(st.Queue) > 0 || head == nil || head.Track == nil || st.PreparedAutoplayNext != nil {
		st.mu.Unlock()
		return
	}
	seed := *st.Current.Track
	headTrack := *head.Track
	isVid := head.IsVideo
	sessVibe := m.sessionVibeLocked(st)

	excludeIDs, excludeTitles, avoid := autoplayExclusionSetsLocked(st, &headTrack)
	hints := autoplayHintsLocked(st, seed.ID)
	headArtists := make(map[string]struct{})
	for _, k := range music.ArtistKeys(headTrack) {
		headArtists[k] = struct{}{}
	}
	cands := filterPoolLocked(st, isVid)
	st.mu.Unlock()

	if len(cands) == 0 {
		found, err := m.music.FindRelatedCandidatesHinted(ctx, &seed, sessVibe, hints, excludeIDs, excludeTitles, avoid)
		if err != nil || len(found) == 0 {
			return
		}
		cands = found
	}

	// Different singer than the prepared track first; same singer only as a last resort.
	ordered := make([]music.Track, 0, len(cands))
	var same []music.Track
	for _, c := range cands {
		if c.ID == headTrack.ID {
			continue
		}
		dup := false
		for _, k := range music.ArtistKeys(c) {
			if _, hit := headArtists[k]; hit {
				dup = true
				break
			}
		}
		if dup {
			same = append(same, c)
		} else {
			ordered = append(ordered, c)
		}
	}
	ordered = append(ordered, same...)

	limit := len(ordered)
	if limit > 4 {
		limit = 4
	}
	for i := 0; i < limit; i++ {
		if ctx.Err() != nil {
			return
		}
		cand := ordered[i]
		qt := &QueuedTrack{
			Track:         &cand,
			RequesterID:   0,
			RequesterName: autoplayRequesterName,
			IsVideo:       isVid,
			IsAutoplay:    true,
		}
		candCtx, candCancel := context.WithTimeout(ctx, 15*time.Second)
		err := m.ensureTrackDownloaded(candCtx, qt)
		candCancel()
		if err != nil {
			if ctx.Err() == nil && !music.IsConfigOrAuthError(err) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				music.MarkTrackFailed(cand.ID)
			}
			continue
		}
		st.mu.Lock()
		if ctx.Err() == nil && st.Autoplay && st.IsPlaying && st.Current != nil && st.Current.Track != nil &&
			st.Current.Track.ID == seedID && len(st.Queue) == 0 && st.PreparedAutoplay == head && st.PreparedAutoplayNext == nil {
			st.PreparedAutoplayNext = qt
			st.AutoplayPool = trimAutoplayPool(ordered[i+1:], maxAutoplayPool)
			m.logger.Info("second autoplay track preloaded", "chat_id", st.ChatID, "next", cand.Title)
		}
		st.mu.Unlock()
		return
	}
}

func (m *Manager) sessionVibeLocked(st *ChatState) *music.VibeProfile {
	if st == nil || st.SessionVibe == nil {
		return nil
	}
	cp := *st.SessionVibe
	return &cp
}

func (m *Manager) updateSessionVibeLocked(st *ChatState, tr *music.Track, isManual bool) {
	if st == nil || tr == nil {
		return
	}
	const maxVibeHistory = 8
	profile := music.ClassifyVibe(*tr)

	if isManual {
		previous := st.SessionVibe
		clearHistory := false
		genreChanged := false
		if previous != nil && profile.Confidence >= 0.5 {
			genreChanged = profile.Genre != "" && previous.Genre != "" && profile.Genre != previous.Genre
			moodChanged := profile.Mood != "" && previous.Mood != "" && profile.Mood != previous.Mood
			versionChanged := profile.Version != "" && profile.Version != "original" && previous.Version != profile.Version
			energyDelta := profile.Energy - previous.Energy
			if energyDelta < 0 {
				energyDelta = -energyDelta
			}
			energyChanged := profile.Energy > 0 && previous.Energy > 0 && energyDelta >= 2
			clearHistory = genreChanged || moodChanged || versionChanged || energyChanged
		}
		if clearHistory {
			// A manually selected track is a clear radio-station change. Old session
			// seeds would otherwise add their YouTube mixes to discovery and pull the
			// previous genre back into Autoplay.
			st.VibeHistory = []music.VibeProfile{profile}
			st.RecentTracks = nil
			st.RecentArtists = nil
			if genreChanged {
				st.FavArtists = make(map[string]int)
			}
			bumpFavArtistsLocked(st, tr)
			st.LastManualVibe = &profile
			cp := profile
			st.SessionVibe = &cp
			return
		}
		bumpFavArtistsLocked(st, tr)
		st.LastManualVibe = &profile
		if profile.Confidence >= 0.65 && profile.Genre != "" {
			if st.SessionVibe == nil || st.SessionVibe.Genre == "" || st.SessionVibe.Genre != profile.Genre {
				st.VibeHistory = []music.VibeProfile{profile}
				cp := profile
				st.SessionVibe = &cp
				return
			}
		} else if st.SessionVibe != nil && st.SessionVibe.Genre != "" {
			if profile.Genre == "" && profile.Mood == "" && isDistinctManualGenre(st.SessionVibe.Genre) {
				// Avoid dragging a very specific prior station (e.g. phonk/devotional) into an unrelated manual song.
				st.VibeHistory = nil
				st.RecentTracks = nil
				st.RecentArtists = nil
				st.LastManualVibe = nil
				st.SessionVibe = nil
				bumpFavArtistsLocked(st, tr)
				return
			}
			st.VibeHistory = append(st.VibeHistory, profile)
			if len(st.VibeHistory) > maxVibeHistory {
				st.VibeHistory = st.VibeHistory[len(st.VibeHistory)-maxVibeHistory:]
			}
			return
		}
	}

	st.VibeHistory = append(st.VibeHistory, profile)
	if len(st.VibeHistory) > maxVibeHistory {
		st.VibeHistory = st.VibeHistory[len(st.VibeHistory)-maxVibeHistory:]
	}
	agg := music.ComputeWeightedSessionVibe(st.VibeHistory, st.LastManualVibe)
	st.SessionVibe = &agg
}

const assistantMemberCacheTTL = 5 * time.Minute

func isDistinctManualGenre(genre string) bool {
	switch genre {
	case "phonk", "devotional", "classical", "haryanvi", "south", "bhojpuri", "rock", "edm", "marathi", "gujarati", "bengali":
		return true
	default:
		return false
	}
}

func (m *Manager) ensureAssistantInChat(callChatID int64) error {
	if !m.voice.Ready() || m.bot == nil {
		return nil
	}
	// Fast path: if this chat already has an active voice connection, assistant is already inside.
	for _, activeID := range m.voice.ActiveCalls() {
		if activeID == callChatID {
			return nil
		}
	}
	if st := m.lookupStateByChatOrCall(callChatID); st != nil {
		st.mu.Lock()
		cachedOK := time.Now().Before(st.AssistantJoinedUntil)
		st.mu.Unlock()
		if cachedOK {
			return nil
		}
	}
	assistID, _ := m.voice.AssistantInfo()
	if assistID <= 0 {
		return nil
	}
	markJoined := func() {
		if st := m.lookupStateByChatOrCall(callChatID); st != nil {
			st.mu.Lock()
			st.AssistantJoinedUntil = time.Now().Add(assistantMemberCacheTTL)
			st.mu.Unlock()
		}
	}
	member, err := m.bot.GetChatMember(callChatID, assistID, nil)
	if err == nil {
		status := member.GetStatus()
		if rm, ok := member.(gotgbot.ChatMemberRestricted); ok {
			if rm.IsMember {
				markJoined()
				return nil
			}
		} else if status == "kicked" {
			if _, unbanErr := m.bot.UnbanChatMember(callChatID, assistID, &gotgbot.UnbanChatMemberOpts{OnlyIfBanned: true}); unbanErr != nil {
				return fmt.Errorf("assistant is banned in this group — please unban the assistant first: %w", unbanErr)
			}
		} else if status != "left" {
			markJoined()
			return nil
		}
	}

	// If the assistant already has a pending join request in a request-only group,
	// approve it right away so it can enter the group and join the VC immediately.
	if ok, appErr := m.bot.ApproveChatJoinRequest(callChatID, assistID, nil); appErr == nil && ok {
		m.logger.Info("approved pending assistant join request", "chat_id", callChatID, "assistant_id", assistID)
		markJoined()
		return nil
	}

	if m.bot.Id > 0 {
		if botMember, bErr := m.bot.GetChatMember(callChatID, m.bot.Id, nil); bErr == nil {
			switch bm := botMember.(type) {
			case gotgbot.ChatMemberOwner:
				// Creator always has invite permission.
			case gotgbot.ChatMemberAdministrator:
				if !bm.CanInviteUsers {
					return ErrMissingInvitePerm
				}
			default:
				return ErrMissingInvitePerm
			}
		}
	}

	invite, err := fetchChatInviteLink(m.bot, callChatID)
	if err != nil {
		return err
	}

	if err := m.joinInviteAndApproveIfRequested(callChatID, assistID, invite); err != nil {
		return err
	}
	markJoined()
	return nil
}

func (m *Manager) clearAssistantMemberCache(callChatID int64) {
	if st := m.lookupStateByChatOrCall(callChatID); st != nil {
		st.mu.Lock()
		st.AssistantJoinedUntil = time.Time{}
		st.mu.Unlock()
	}
}

func (m *Manager) playVoiceWithPeerRetry(ctx context.Context, callChatID int64, filePath string, isVideo bool, speed float64, allowCreateVC bool) error {
	joinErr := m.ensureAssistantInChat(callChatID)
	if joinErr != nil {
		if errors.Is(joinErr, ErrMissingInvitePerm) || isAssistantJoinBlockedError(joinErr) {
			return joinErr
		}
		m.logger.Debug("assistant auto-join check note", "chat_id", callChatID, "error", joinErr)
	}

	voiceTimeout := 35 * time.Second
	if isVideo {
		voiceTimeout = 45 * time.Second
	}
	voiceCtx, voiceCancel := context.WithTimeout(ctx, voiceTimeout)
	err := m.invokeVoicePlay(voiceCtx, callChatID, filePath, isVideo, speed, allowCreateVC)
	voiceCancel()
	if err != nil && isUnresolvedChatError(err) {
		m.clearAssistantMemberCache(callChatID)
		if warmErr := m.warmAssistantChatPeer(callChatID); warmErr == nil {
			retryCtx, retryCancel := context.WithTimeout(ctx, voiceTimeout)
			err = m.invokeVoicePlay(retryCtx, callChatID, filePath, isVideo, speed, allowCreateVC)
			retryCancel()
		} else {
			m.logger.Debug("assistant peer warmup skipped", "chat_id", callChatID, "error", warmErr)
		}
	}
	if err != nil && joinErr != nil && isUnresolvedChatError(err) {
		return fmt.Errorf("%w (auto-join: %v)", err, joinErr)
	}
	return err
}

func (m *Manager) invokeVoicePlay(ctx context.Context, callChatID int64, filePath string, isVideo bool, speed float64, allowCreateVC bool) error {
	if !allowCreateVC {
		if lc, ok := m.voice.(callLifecycleEngine); ok {
			return lc.PlayExisting(ctx, callChatID, filePath, isVideo, speed)
		}
	}
	return m.voice.Play(ctx, callChatID, filePath, isVideo, speed)
}

func fetchChatInviteLink(bot *gotgbot.Bot, chatID int64) (string, error) {
	invite, err := bot.ExportChatInviteLink(chatID, nil)
	if err == nil && invite != "" {
		return invite, nil
	}
	if link, cErr := bot.CreateChatInviteLink(chatID, &gotgbot.CreateChatInviteLinkOpts{MemberLimit: 1}); cErr == nil && link != nil && link.InviteLink != "" {
		return link.InviteLink, nil
	}
	if isInvitePermissionError(err) {
		return "", ErrMissingInvitePerm
	}
	return "", err
}

func (m *Manager) warmAssistantChatPeer(callChatID int64) error {
	if !m.voice.Ready() || m.bot == nil {
		return errors.New("voice or bot unavailable")
	}
	if chat, err := m.bot.GetChat(callChatID, nil); err == nil && chat != nil && strings.TrimSpace(chat.Username) != "" {
		if joinErr := m.voice.JoinInviteLink("@" + strings.TrimSpace(chat.Username)); joinErr == nil || isAlreadyParticipantError(joinErr) {
			return nil
		}
	}
	invite, err := fetchChatInviteLink(m.bot, callChatID)
	if err != nil {
		return err
	}
	assistID, _ := m.voice.AssistantInfo()
	return m.joinInviteAndApproveIfRequested(callChatID, assistID, invite)
}

func isUnresolvedChatError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "could not resolve chat") ||
		strings.Contains(low, "missing from cache") ||
		strings.Contains(low, "there is no channel with id")
}

func isAssistantJoinBlockedError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "assistant is banned") ||
		strings.Contains(low, "user_banned_in_channel") ||
		strings.Contains(low, "channels_too_much")
}

func (m *Manager) joinInviteAndApproveIfRequested(callChatID, assistID int64, invite string) error {
	joinErr := m.voice.JoinInviteLink(invite)
	if joinErr == nil || isAlreadyParticipantError(joinErr) {
		return nil
	}
	if !isJoinRequestSentError(joinErr) {
		return joinErr
	}

	// Group has "Approve New Members" enabled: joining via link put the assistant in pending
	// join requests. Approve its request automatically so it can join VC right away.
	if ok, appErr := m.bot.ApproveChatJoinRequest(callChatID, assistID, nil); appErr == nil && ok {
		m.logger.Info("approved assistant join request after invite", "chat_id", callChatID, "assistant_id", assistID)
		return nil
	}
	time.Sleep(250 * time.Millisecond)
	if ok, appErr := m.bot.ApproveChatJoinRequest(callChatID, assistID, nil); appErr == nil && ok {
		m.logger.Info("approved assistant join request after retry", "chat_id", callChatID, "assistant_id", assistID)
		return nil
	} else if appErr != nil {
		if member, mErr := m.bot.GetChatMember(callChatID, assistID, nil); mErr == nil {
			status := member.GetStatus()
			if status != "left" && status != "kicked" {
				return nil
			}
		}
		if isInvitePermissionError(appErr) {
			return ErrMissingInvitePerm
		}
		return appErr
	}
	return nil
}

func isJoinRequestSentError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "invite_request_sent") ||
		strings.Contains(low, "request_sent") ||
		strings.Contains(low, "join request")
}

func isAlreadyParticipantError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "user_already_participant") ||
		strings.Contains(low, "already_participant")
}

func isInvitePermissionError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "not enough rights") ||
		strings.Contains(low, "chat_admin_required") ||
		strings.Contains(low, "need administrator rights") ||
		strings.Contains(low, "no rights") ||
		strings.Contains(low, "can't invite") ||
		strings.Contains(low, "invite_users")
}

func (m *Manager) handleStreamEnd(callChatID int64, streamErr error) {
	if streamErr != nil {
		m.logger.Warn("voice stream ended with error", "call_chat_id", callChatID, "error", streamErr)
	}
	st := m.findStateByCallChat(callChatID)
	if st == nil {
		return
	}
	if _, err := m.advanceNext(m.rootCtx, st, false); err != nil {
		m.logger.Warn("failed advancing queue", "chat_id", st.ChatID, "error", err)
	}
}

// Skip advances immediately to the next queued or pre-fetched autoplay track.
func (m *Manager) Skip(ctx context.Context, chatID int64) (*music.Track, error) {
	st := m.getOrCreateState(ctx, chatID)
	return m.advanceNext(ctx, st, true)
}

// AutoplaySkip skips directly to the next Autoplay (or queued) track when Autoplay is active.
func (m *Manager) AutoplaySkip(ctx context.Context, chatID int64) (*music.Track, error) {
	st := m.getOrCreateState(ctx, chatID)
	st.mu.Lock()
	emptyQueueOff := len(st.Queue) == 0 && !st.Autoplay && st.IsPlaying
	st.mu.Unlock()
	if emptyQueueOff {
		return nil, errors.New("autoplay is disabled for this chat")
	}
	return m.advanceNext(ctx, st, true)
}

func (m *Manager) advanceNext(ctx context.Context, st *ChatState, manualSkip bool) (*music.Track, error) {
	st.opMu.Lock()
	opLocked := true
	defer func() {
		if opLocked {
			st.opMu.Unlock()
		}
	}()

	st.mu.Lock()
	cancelPrefetchLocked(st)
	st.OpGen++
	gen := st.OpGen

	if !manualSkip && !st.IsPlaying && st.Current == nil && len(st.Queue) == 0 {
		st.mu.Unlock()
		return nil, nil
	}

	if !manualSkip {
		if lc, ok := m.voice.(callLifecycleEngine); ok {
			checkCallID := st.CallChatID
			st.mu.Unlock()
			open, err := lc.HasOpenGroupCall(checkCallID)
			st.mu.Lock()
			if st.OpGen != gen {
				st.mu.Unlock()
				return nil, nil
			}
			if err == nil && !open {
				resetPlaybackLocked(st)
				st.mu.Unlock()
				_ = m.voice.Leave(checkCallID)
				return nil, nil
			}
		}
	}

	prev := st.Current
	var next *QueuedTrack

	// Spotify-style feedback: skipping an Autoplay pick within seconds means "not this".
	if manualSkip && prev != nil && prev.IsAutoplay && m.computeElapsedLocked(st) < 40 {
		recordSkipLocked(st, prev)
	}

	switch {
	case !manualSkip && st.LoopMode == database.LoopTrack && prev != nil:
		next = prev
	case len(st.Queue) > 0:
		if st.LoopMode == database.LoopQueue && prev != nil {
			st.Queue = append(st.Queue, prev)
		}
		next = st.Queue[0]
		st.Queue = st.Queue[1:]
	case st.Autoplay && st.PreparedAutoplay != nil:
		// Consume pre-fetched & pre-downloaded autoplay track immediately.
		next = st.PreparedAutoplay
		// Promote the second pre-downloaded track so back-to-back skips stay instant.
		st.PreparedAutoplay = st.PreparedAutoplayNext
		st.PreparedAutoplayNext = nil
	}

	// If Autoplay needs network discovery/download, release opMu so /play, /vplay, /playforce,
	// or /stop never block waiting for Autoplay search/downloads.
	if next == nil && st.Autoplay && prev != nil && prev.Track != nil {
		seed := *prev.Track
		sessVibe := m.sessionVibeLocked(st)
		isVid := prev.IsVideo
		excludeIDs, excludeTitles, avoidArtists := autoplayExclusionSetsLocked(st, nil)
		hints := autoplayHintsLocked(st, seed.ID)
		poolCands := filterPoolLocked(st, isVid)
		st.mu.Unlock()
		opLocked = false
		st.opMu.Unlock()

		cands := poolCands
		if len(cands) == 0 {
			searchCtx, searchCancel := context.WithTimeout(ctx, 12*time.Second)
			found, err := m.music.FindRelatedCandidatesHinted(searchCtx, &seed, sessVibe, hints, excludeIDs, excludeTitles, avoidArtists)
			searchCancel()
			if err == nil && len(found) > 0 {
				cands = found
			}
		}

		// Pre-download up to 4 candidates cleanly outside locks.
		var readyCand *QueuedTrack
		var remaining []music.Track
		var lastDLErr error
		limit := len(cands)
		if limit > 4 {
			limit = 4
		}
		for i := 0; i < limit; i++ {
			st.mu.Lock()
			stale := st.OpGen != gen
			st.mu.Unlock()
			if stale || ctx.Err() != nil {
				return nil, nil
			}
			cand := cands[i]
			qt := &QueuedTrack{
				Track:         &cand,
				RequesterID:   0,
				RequesterName: autoplayRequesterName,
				IsAutoplay:    true,
				IsVideo:       isVid,
			}
			dlCtx, dlCancel := context.WithTimeout(ctx, 12*time.Second)
			dlErr := m.ensureTrackDownloaded(dlCtx, qt)
			dlCancel()
			if dlErr != nil {
				lastDLErr = dlErr
				continue
			}
			readyCand = qt
			if i+1 < len(cands) {
				remaining = append([]music.Track(nil), cands[i+1:]...)
			}
			break
		}

		st.opMu.Lock()
		opLocked = true
		st.mu.Lock()
		if st.OpGen != gen {
			st.mu.Unlock()
			return nil, nil
		}
		if readyCand == nil {
			callID := st.CallChatID
			st.Current = nil
			st.PreparedAutoplay = nil
			st.PreparedAutoplayNext = nil
			st.AutoplayPool = nil
			st.IsPlaying = false
			st.IsPaused = false
			st.mu.Unlock()
			_ = m.voice.Leave(callID)
			return nil, lastDLErr
		}
		next = readyCand
		st.AutoplayPool = trimAutoplayPool(remaining, maxAutoplayPool)
	}

	if next == nil {
		callID := st.CallChatID
		st.Current = nil
		st.PreparedAutoplay = nil
		st.PreparedAutoplayNext = nil
		st.AutoplayPool = nil
		st.IsPlaying = false
		st.IsPaused = false
		st.mu.Unlock()
		_ = m.voice.Leave(callID)
		return nil, nil
	}

	st.Current = next
	m.updateSessionVibeLocked(st, next.Track, !next.IsAutoplay)
	st.IsPlaying = true
	st.IsPaused = false
	callID := st.CallChatID
	speed := st.Speed
	st.mu.Unlock()

	if err := m.startTrackLockedOut(ctx, st, callID, next, speed, false, gen); err != nil {
		st.mu.Lock()
		if st.OpGen == gen {
			resetPlaybackLocked(st)
		}
		st.mu.Unlock()
		_ = m.voice.Leave(callID)
		if errors.Is(err, context.Canceled) || voice.IsGroupCallEndedError(err) {
			return nil, nil
		}
		return nil, err
	}
	return next.Track, nil
}

// Pause pauses active voice playback.
func (m *Manager) Pause(ctx context.Context, chatID int64) error {
	st := m.getOrCreateState(ctx, chatID)
	st.mu.Lock()
	if !st.IsPlaying || st.Current == nil {
		st.mu.Unlock()
		return errors.New("nothing is currently playing")
	}
	if st.IsPaused {
		st.mu.Unlock()
		return errors.New("stream is already paused")
	}
	callID := st.CallChatID
	st.mu.Unlock()

	if _, err := m.voice.Pause(callID); err != nil {
		return err
	}

	st.mu.Lock()
	if ms, err := m.voice.TimeMs(callID); err == nil {
		st.BaseOffsetSec = int(ms / 1000)
	} else {
		st.BaseOffsetSec += int(time.Since(st.StartedAt).Seconds())
	}
	st.IsPaused = true
	st.mu.Unlock()

	m.refreshPanel(st)
	return nil
}

// Resume resumes paused playback.
func (m *Manager) Resume(ctx context.Context, chatID int64) error {
	st := m.getOrCreateState(ctx, chatID)
	st.mu.Lock()
	if !st.IsPlaying || st.Current == nil {
		st.mu.Unlock()
		return errors.New("nothing is currently playing")
	}
	if !st.IsPaused {
		st.mu.Unlock()
		return errors.New("stream is already playing")
	}
	callID := st.CallChatID
	st.mu.Unlock()

	if _, err := m.voice.Resume(callID); err != nil {
		return err
	}

	st.mu.Lock()
	st.IsPaused = false
	st.StartedAt = time.Now()
	st.mu.Unlock()

	m.refreshPanel(st)
	return nil
}

func resetPlaybackLocked(st *ChatState) {
	cancelPrefetchLocked(st)
	st.OpGen++
	st.Current = nil
	st.Queue = nil
	st.PreparedAutoplay = nil
	st.PreparedAutoplayNext = nil
	st.AutoplayPool = nil
	st.SessionVibe = nil
	st.LastManualVibe = nil
	st.VibeHistory = nil
	st.IsPlaying = false
	st.IsPaused = false
}

// HandleCallEnded resets playback, queue, and background Autoplay tasks when a chat's VC ends in Telegram.
func (m *Manager) HandleCallEnded(_ context.Context, chatOrCallID int64) {
	if chatOrCallID == 0 {
		return
	}
	st := m.lookupStateByChatOrCall(chatOrCallID)
	if st == nil {
		return
	}
	st.opMu.Lock()
	defer st.opMu.Unlock()

	st.mu.Lock()
	active := st.IsPlaying || st.Current != nil || len(st.Queue) > 0 || st.PreparedAutoplay != nil || st.PrefetchCancel != nil
	callID := st.CallChatID
	resetPlaybackLocked(st)
	st.mu.Unlock()

	if active {
		_ = m.voice.Leave(callID)
	}
}

func (m *Manager) lookupStateByChatOrCall(id int64) *ChatState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if st, ok := m.chats[id]; ok {
		return st
	}
	for _, st := range m.chats {
		if st.CallChatID == id {
			return st
		}
	}
	return nil
}

// Stop stops playback, clears the queue, cancels any autoplay prefetch, and disconnects from VC.
func (m *Manager) Stop(ctx context.Context, chatID int64) error {
	st := m.getOrCreateState(ctx, chatID)
	st.opMu.Lock()
	defer st.opMu.Unlock()

	st.mu.Lock()
	callID := st.CallChatID
	resetPlaybackLocked(st)
	st.mu.Unlock()

	return m.voice.Leave(callID)
}

// Shuffle randomizes the pending queue for chatID.
func (m *Manager) Shuffle(ctx context.Context, chatID int64) (int, error) {
	st := m.getOrCreateState(ctx, chatID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.Queue) < 2 {
		return len(st.Queue), errors.New("need at least 2 queued songs to shuffle")
	}
	rand.Shuffle(len(st.Queue), func(i, j int) {
		st.Queue[i], st.Queue[j] = st.Queue[j], st.Queue[i]
	})
	return len(st.Queue), nil
}

// Seek seeks relative deltaSec seconds forward or backward.
func (m *Manager) Seek(ctx context.Context, chatID int64, deltaSec int) error {
	st := m.getOrCreateState(ctx, chatID)
	st.mu.Lock()
	if !st.IsPlaying || st.Current == nil {
		st.mu.Unlock()
		return errors.New("nothing is currently playing")
	}
	callID := st.CallChatID
	st.mu.Unlock()

	if err := m.voice.SeekBy(callID, int64(deltaSec)*1000); err != nil {
		return err
	}
	m.refreshPanel(st)
	return nil
}

// SetLoop updates repeat mode ("off", "track", "queue") and persists to MongoDB.
func (m *Manager) SetLoop(ctx context.Context, chatID int64, mode database.LoopMode) error {
	st := m.getOrCreateState(ctx, chatID)
	st.mu.Lock()
	st.LoopMode = mode
	st.mu.Unlock()

	if m.db != nil {
		if err := m.db.UpdateChatLoop(ctx, chatID, mode); err != nil {
			return err
		}
	}
	m.refreshPanel(st)
	return nil
}

// ToggleAutoplay flips autoplay (or sets an explicit value), persists to MongoDB,
// and immediately pre-fetches or clears the next similar track.
func (m *Manager) ToggleAutoplay(ctx context.Context, chatID int64, explicit *bool) (bool, error) {
	st := m.getOrCreateState(ctx, chatID)
	st.mu.Lock()
	if explicit != nil {
		st.Autoplay = *explicit
	} else {
		st.Autoplay = !st.Autoplay
	}
	enabled := st.Autoplay
	if !enabled {
		cancelPrefetchLocked(st)
		st.PreparedAutoplay = nil
		st.PreparedAutoplayNext = nil
		st.AutoplayPool = nil
	}
	st.mu.Unlock()

	if m.db != nil {
		if err := m.db.UpdateChatAutoplay(ctx, chatID, enabled); err != nil {
			return enabled, err
		}
	}
	if enabled {
		m.scheduleAutoplayPrefetch(st)
	}
	m.refreshPanel(st)
	return enabled, nil
}

// SetSpeed applies playback speed [0.5, 2.0] via ffmpeg atempo filter.
func (m *Manager) SetSpeed(ctx context.Context, chatID int64, speed float64) error {
	if !(speed >= 0.5 && speed <= 2.0) {
		return errors.New("speed must be between 0.5 and 2.0")
	}
	st := m.getOrCreateState(ctx, chatID)
	st.opMu.Lock()
	defer st.opMu.Unlock()

	st.mu.Lock()
	st.Speed = speed
	active := st.IsPlaying && st.Current != nil && st.Current.Track != nil && st.Current.Track.LocalPath != ""
	var localPath string
	var isVid bool
	callID := st.CallChatID
	if active {
		localPath = st.Current.Track.LocalPath
		isVid = st.Current.IsVideo
	}
	st.mu.Unlock()

	if active {
		curMs, _ := m.voice.TimeMs(callID)
		if err := m.voice.Play(ctx, callID, localPath, isVid, speed); err != nil {
			return err
		}
		if curMs > 1000 {
			_ = m.voice.SeekBy(callID, int64(curMs))
		}
		m.refreshPanel(st)
	}
	return nil
}

// SetCPlayChannel updates the linked channel ID on an existing ChatState.
func (m *Manager) SetCPlayChannel(ctx context.Context, chatID, channelID int64) {
	st := m.getOrCreateState(ctx, chatID)
	st.mu.Lock()
	if channelID != 0 {
		st.CallChatID = channelID
	} else {
		st.CallChatID = chatID
	}
	st.mu.Unlock()
}

// Snapshot returns a thread-safe snapshot of current playback & queue for chatID.
func (m *Manager) Snapshot(ctx context.Context, chatID int64) (current *QueuedTrack, queue []*QueuedTrack, paused bool, loop database.LoopMode, autoplay bool, speed float64, elapsedSec int) {
	st := m.getOrCreateState(ctx, chatID)
	st.mu.Lock()
	defer st.mu.Unlock()

	if st.Current != nil {
		cp := *st.Current
		current = &cp
	}
	queue = make([]*QueuedTrack, len(st.Queue))
	copy(queue, st.Queue)
	paused = st.IsPaused
	loop = st.LoopMode
	autoplay = st.Autoplay
	speed = st.Speed
	elapsedSec = m.computeElapsedLocked(st)
	return
}

// ClearQueue removes all pending tracks without stopping the currently playing song,
// and triggers autoplay prefetch if autoplay is enabled.
func (m *Manager) ClearQueue(ctx context.Context, chatID int64) int {
	st := m.getOrCreateState(ctx, chatID)
	st.mu.Lock()
	n := len(st.Queue)
	st.Queue = nil
	st.mu.Unlock()
	m.scheduleAutoplayPrefetch(st)
	return n
}

func (m *Manager) computeElapsedLocked(st *ChatState) int {
	if !st.IsPlaying || st.Current == nil {
		return 0
	}
	if !st.IsPaused {
		if ms, err := m.voice.TimeMs(st.CallChatID); err == nil && ms > 0 {
			return int(ms / 1000)
		}
		return st.BaseOffsetSec + int(time.Since(st.StartedAt).Seconds())
	}
	return st.BaseOffsetSec
}

func (m *Manager) buildPanelStateLocked(st *ChatState, forceDevCb bool) keyboards.PlayerPanelState {
	var tr *music.Track
	var reqID int64
	var reqName string
	if st.Current != nil {
		tr = st.Current.Track
		reqID = st.Current.RequesterID
		reqName = st.Current.RequesterName
	}
	return keyboards.PlayerPanelState{
		ChatID:      st.ChatID,
		Track:       tr,
		RequesterID: reqID,
		Requester:   reqName,
		ElapsedSec:  m.computeElapsedLocked(st),
		Paused:      st.IsPaused,
		Autoplay:    st.Autoplay,
		LoopMode:    st.LoopMode,
		QueueLen:    len(st.Queue),
		Speed:       st.Speed,
		ColorPhase:  st.ColorPhase,
		ForceDevCb:  forceDevCb,
	}
}

func (m *Manager) publishNowPlaying(st *ChatState, expectedGen uint64) {
	if m.bot == nil {
		return
	}
	st.mu.Lock()
	if !st.IsPlaying || st.Current == nil || st.Current.Track == nil || st.OpGen != expectedGen {
		st.mu.Unlock()
		return
	}
	oldChatID := st.PanelChatID
	oldMsgID := st.PanelMessageID
	panelState := m.buildPanelStateLocked(st, false)
	thumb := st.Current.Track.Thumbnail
	targetChat := st.ChatID
	st.mu.Unlock()

	if oldChatID != 0 && oldMsgID != 0 {
		go m.bot.DeleteMessage(oldChatID, oldMsgID, nil)
	}

	rm, refs, cleanup := keyboards.NowPlayingRichMessage(m.cfg, panelState, thumb)
	defer cleanup()
	markup := keyboards.NowPlayingMarkup(m.cfg, panelState)

	msg, err := keyboards.SendRich(m.bot, targetChat, rm, refs, 0, &markup)
	if err != nil {
		if waitSec := keyboards.RetryAfterSeconds(err); waitSec > 0 {
			st.mu.Lock()
			st.RateLimitUntil = time.Now().Add(time.Duration(waitSec+1) * time.Second)
			curID := ""
			if st.Current != nil && st.Current.Track != nil {
				curID = st.Current.Track.ID
			}
			stillGen := st.IsPlaying && st.OpGen == expectedGen
			st.mu.Unlock()
			if stillGen && waitSec <= 8 && panelState.Track != nil && curID == panelState.Track.ID {
				select {
				case <-time.After(time.Duration(waitSec+1) * time.Second):
				case <-m.rootCtx.Done():
					return
				}
				st.mu.Lock()
				stillSame := st.IsPlaying && st.OpGen == expectedGen && st.Current != nil && st.Current.Track != nil && st.Current.Track.ID == panelState.Track.ID
				st.mu.Unlock()
				if stillSame {
					msg, err = keyboards.SendRich(m.bot, targetChat, rm, refs, 0, &markup)
				}
			}
		}
	}
	if err != nil {
		m.logger.Warn("failed sending now playing card", "chat_id", targetChat, "error", err)
		return
	}

	st.mu.Lock()
	staleAfterSend := !st.IsPlaying || st.OpGen != expectedGen
	if staleAfterSend {
		st.mu.Unlock()
		if msg != nil {
			go m.bot.DeleteMessage(msg.Chat.Id, msg.MessageId, nil)
		}
		return
	}
	st.mu.Unlock()

	thumbFileID := extractPanelMediaFileID(m.cfg, msg, thumb)

	st.mu.Lock()
	st.PanelChatID = msg.Chat.Id
	st.PanelMessageID = msg.MessageId
	st.PanelThumbID = thumbFileID
	st.PanelThumbRef = thumb
	st.LastRenderKey = panelRenderKey(panelState)
	st.ColorPhase = 0
	st.RateLimitUntil = time.Time{}
	st.mu.Unlock()
}

func extractPanelMediaFileID(cfg *config.Config, msg *gotgbot.Message, thumbRef string) string {
	if cfg != nil && cfg.PlayerVideo != "" {
		if vids := keyboards.ExtractVideoFileIDs(msg); len(vids) > 0 {
			return vids[0]
		}
		return ""
	}
	if photos := keyboards.ExtractPhotoFileIDs(msg); len(photos) > 0 {
		return photos[0]
	}
	if thumbRef != "" {
		if cached, ok := keyboards.CachedFileID(thumbRef); ok {
			return cached
		}
	}
	return ""
}

func panelRenderKey(panelState keyboards.PlayerPanelState) string {
	totalSec := 0
	trackID := ""
	if panelState.Track != nil {
		totalSec = panelState.Track.DurationSec
		trackID = panelState.Track.ID
	}
	return fmt.Sprintf(
		"%s|%v|%v|%s|%.2f|%d|%d|%s",
		trackID,
		panelState.Paused,
		panelState.Autoplay,
		panelState.LoopMode,
		panelState.Speed,
		panelState.QueueLen,
		panelState.ColorPhase,
		keyboards.ProgressBar(panelState.ElapsedSec, totalSec),
	)
}

func (m *Manager) refreshPanel(st *ChatState) {
	if m.bot == nil {
		return
	}
	st.mu.Lock()
	if st.PanelChatID == 0 || st.PanelMessageID == 0 || st.Current == nil {
		st.mu.Unlock()
		return
	}
	if !st.RateLimitUntil.IsZero() && time.Now().Before(st.RateLimitUntil) {
		st.mu.Unlock()
		return
	}
	chatID := st.PanelChatID
	msgID := st.PanelMessageID
	thumbID := st.PanelThumbID
	thumbRef := st.PanelThumbRef
	if thumbRef == "" && st.Current.Track != nil {
		thumbRef = st.Current.Track.Thumbnail
	}
	panelState := m.buildPanelStateLocked(st, false)
	renderKey := panelRenderKey(panelState)
	canSkipNoMedia := thumbID != "" || (thumbRef == "" && (m.cfg == nil || m.cfg.PlayerVideo == ""))
	if canSkipNoMedia && renderKey == st.LastRenderKey {
		st.mu.Unlock()
		return
	}
	st.LastRenderKey = renderKey
	st.mu.Unlock()

	markup := keyboards.NowPlayingMarkup(m.cfg, panelState)
	targetMsg := &gotgbot.Message{
		MessageId: msgID,
		Chat:      gotgbot.Chat{Id: chatID},
	}

	var (
		rm      gotgbot.InputRichMessage
		refs    []string
		cleanup = func() {}
	)
	if thumbID != "" {
		rm = keyboards.NowPlayingRichMessageByFileID(m.cfg, panelState, thumbID)
	} else {
		rm, refs, cleanup = keyboards.NowPlayingRichMessage(m.cfg, panelState, thumbRef)
	}
	defer cleanup()

	edited, editErr := keyboards.EditRichResult(m.bot, targetMsg, rm, markup, refs...)
	if editErr != nil {
		if waitSec := keyboards.RetryAfterSeconds(editErr); waitSec > 0 {
			st.mu.Lock()
			st.RateLimitUntil = time.Now().Add(time.Duration(waitSec+1) * time.Second)
			st.LastRenderKey = ""
			st.mu.Unlock()
		} else if keyboards.IsEditSupersededError(editErr) {
			st.mu.Lock()
			st.LastRenderKey = ""
			st.mu.Unlock()
			return
		} else if keyboards.IsMessageGoneError(editErr) {
			st.mu.Lock()
			if st.PanelMessageID == msgID {
				st.PanelMessageID = 0
			}
			st.mu.Unlock()
		}
		m.logger.Debug("refresh panel skipped", "chat_id", chatID, "error", editErr)
		return
	}
	if thumbID == "" {
		if extracted := extractPanelMediaFileID(m.cfg, edited, thumbRef); extracted != "" {
			st.mu.Lock()
			if st.PanelMessageID == msgID && st.PanelThumbID == "" {
				st.PanelThumbID = extracted
			}
			st.mu.Unlock()
		}
	}
}

// Shutdown stops all active chats cleanly.
func (m *Manager) Shutdown() {
	m.mu.RLock()
	list := make([]*ChatState, 0, len(m.chats))
	for _, st := range m.chats {
		list = append(list, st)
	}
	m.mu.RUnlock()

	for _, st := range list {
		st.mu.Lock()
		cancelPrefetchLocked(st)
		st.mu.Unlock()
	}
	m.voice.Close()
}
