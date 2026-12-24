package voice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/amarnathcjd/gogram/telegram"
	"github.com/annihilatorrrr/gotgcall"

	"anayamusic/internal/config"
	"anayamusic/internal/music"
)

// StreamEndFunc is invoked when an audio stream reaches EOF or fails.
type StreamEndFunc func(chatID int64, err error)

type rtcCallClient interface {
	CreateCall(chatID int64) (string, error)
	Connect(chatID int64, telegramParams string) error
	SetStreamSources(chatID int64, src gotgcall.Source) error
	Pause(chatID int64) (bool, error)
	Resume(chatID int64) (bool, error)
	SeekBy(chatID int64, deltaMs int64) error
	Time(chatID int64) (uint64, error)
	GetState(chatID int64) (gotgcall.MediaState, error)
	Stop(chatID int64) error
	Close() error
}

type callSignaler interface {
	GetMe() (*telegram.UserObj, error)
	ResolveOrCreateCall(chatID int64, allowCreate bool) (telegram.InputGroupCall, error)
	JoinGroupCall(params *telegram.PhoneJoinGroupCallParams) (telegram.Updates, error)
	EditGroupCallParticipant(ctx context.Context, req *editGroupCallParticipantReq) error
	LeaveGroupCall(call telegram.InputGroupCall) error
}

// editGroupCallParticipantReq mirrors phone.editGroupCallParticipant#a5273abf
// with pointer optional fields so unset flags are omitted instead of sending
// explicit zero values like Volume=0 from gogram's generated struct.
type editGroupCallParticipantReq struct {
	Call               telegram.InputGroupCall
	Participant        telegram.InputPeer
	Muted              *bool  `tl:"flag:0"`
	Volume             *int32 `tl:"flag:1"`
	RaiseHand          *bool  `tl:"flag:2"`
	VideoStopped       *bool  `tl:"flag:3"`
	VideoPaused        *bool  `tl:"flag:4"`
	PresentationPaused *bool  `tl:"flag:5"`
}

func (*editGroupCallParticipantReq) CRC() uint32 {
	return 0xa5273abf
}

func (*editGroupCallParticipantReq) FlagIndex() int {
	return 0
}

type participantMediaState struct {
	known              bool
	muted              bool
	videoPaused        bool
	videoStopped       bool
	presentationPaused bool
}

// Manager coordinates pure-Go WebRTC group calls (gotgcall) and MTProto
// assistant signalling (gogram).
type Manager struct {
	cfg          *config.Config
	logger       *slog.Logger
	tg           *telegram.Client
	sig          callSignaler
	call         rtcCallClient
	mu           sync.RWMutex
	active       map[int64]telegram.InputGroupCall
	mediaState   map[int64]participantMediaState
	suppressEnd  map[int64]int
	opMu         [64]sync.Mutex
	mediaSyncMu  [64]sync.Mutex
	ready        bool
	onEnd        StreamEndFunc
	onCallEnded  func(chatID int64)
	meID         int64
	meAccessHash int64
	meUser       string
}

// NewManager creates a Voice Chat manager. If API_ID, API_HASH, or ASSISTANT_SESSION
// are omitted, the manager stays unready rather than crashing the whole bot so
// UI/help/search commands remain available.
func NewManager(cfg *config.Config, logger *slog.Logger) (*Manager, error) {
	if logger == nil {
		logger = slog.Default()
	}

	resolvedFFmpeg, ffVer, ffErr := music.EnsureFFmpegRuntime(cfg.FFmpegPath)
	if ffErr != nil {
		logger.Error("ffmpeg runtime verification failed (VC playback may fail)", "path", resolvedFFmpeg, "error", ffErr, "output", ffVer)
	} else {
		cfg.FFmpegPath = resolvedFFmpeg
		logger.Info("ffmpeg runtime verified", "path", resolvedFFmpeg, "version", ffVer)
	}

	rtcOpts := []gotgcall.Option{
		gotgcall.WithFFmpegPath(resolvedFFmpeg),
		gotgcall.WithSharedUDPMux(),
		gotgcall.WithDTLSCertPool(8),
		gotgcall.WithConnectTimeout(15 * time.Second),
		gotgcall.WithLogger(logger.With("component", "gotgcall")),
	}
	if cfg.LogLevel <= slog.LevelDebug {
		rtcOpts = append(rtcOpts, gotgcall.WithFFmpegStderrLog())
	}
	rtc, err := gotgcall.New(rtcOpts...)
	if err != nil {
		return nil, fmt.Errorf("init gotgcall: %w", err)
	}

	m := &Manager{
		cfg:         cfg,
		logger:      logger,
		call:        rtc,
		active:      make(map[int64]telegram.InputGroupCall),
		mediaState:  make(map[int64]participantMediaState),
		suppressEnd: make(map[int64]int),
	}

	rtc.OnStreamEnd(func(chatID int64, t gotgcall.StreamType, _ gotgcall.Device, streamErr error) {
		if t != gotgcall.Audio {
			return
		}
		m.mu.RLock()
		suppressed := m.suppressEnd[chatID] > 0
		cb := m.onEnd
		m.mu.RUnlock()
		if suppressed {
			return
		}
		if cb != nil {
			go cb(chatID, streamErr)
		}
	})

	rtc.OnConnectionChange(func(chatID int64, info gotgcall.NetworkInfo) {
		m.logger.Debug("voice connection state changed", "chat_id", chatID, "state", info.State.String())
		if info.State == gotgcall.Failed || info.State == gotgcall.Closed {
			m.mu.Lock()
			delete(m.active, chatID)
			delete(m.mediaState, chatID)
			m.mu.Unlock()
		}
	})

	rtc.OnUpgrade(func(chatID int64, state gotgcall.MediaState) {
		go m.handleMediaUpgrade(chatID, state)
	})

	if cfg.AssistantSession == "" {
		logger.Warn("ASSISTANT_SESSION not set; voice chat playback disabled until ASSISTANT_SESSION is configured")
		return m, nil
	}

	parsed, err := ResolveAssistantSession(cfg.AssistantSession, cfg.APIID)
	if err != nil {
		_ = rtc.Close()
		return nil, fmt.Errorf("parse ASSISTANT_SESSION: %w", err)
	}

	appID := cfg.APIID
	if appID == 0 {
		appID = parsed.AppID
	}
	if appID == 0 {
		logger.Warn("API_ID missing; voice chat playback disabled until API_ID is set in .env")
		return m, nil
	}

	logger.Info("resolved assistant session",
		"kind", parsed.Kind,
		"dc_id", parsed.DCID,
		"session_user_id", parsed.UserID,
	)

	clientCfg := telegram.ClientConfig{
		AppID:    appID,
		AppHash:  cfg.APIHash,
		TestMode: parsed.TestMode,
		LogLevel: telegram.WarnLevel,
	}
	if parsed.SessionFile != "" {
		if cfg.APIHash == "" {
			logger.Warn("API_HASH missing for file session; voice chat playback disabled")
			return m, nil
		}
		clientCfg.Session = parsed.SessionFile
	} else {
		clientCfg.StringSession = parsed.GogramString
		clientCfg.MemorySession = true
		if parsed.DCID > 0 {
			clientCfg.DataCenter = parsed.DCID
		}
		if parsed.IPAddr != "" {
			clientCfg.IpAddr = parsed.IPAddr
		}
	}

	tgClient, err := telegram.NewClient(clientCfg)
	if err != nil {
		_ = rtc.Close()
		return nil, fmt.Errorf("create gogram assistant client: %w", err)
	}
	if err := tgClient.Connect(); err != nil {
		_ = rtc.Close()
		return nil, fmt.Errorf("connect gogram assistant: %w", err)
	}

	me, err := tgClient.GetMe()
	if err != nil {
		_ = tgClient.Disconnect()
		_ = rtc.Close()
		return nil, fmt.Errorf("assistant GetMe failed (verify ASSISTANT_SESSION): %w", err)
	}

	m.tg = tgClient
	m.sig = &gogramSignaler{tg: tgClient, cfg: cfg}
	m.ready = true
	m.meID = me.ID
	m.meAccessHash = me.AccessHash
	m.meUser = me.Username

	tgClient.AddRawHandler(&telegram.UpdateGroupCall{}, func(u telegram.Update, _ *telegram.Client) error {
		upd, ok := u.(*telegram.UpdateGroupCall)
		if !ok {
			return nil
		}
		discarded, ok := upd.Call.(*telegram.GroupCallDiscarded)
		if !ok {
			return nil
		}
		chatID, found := m.resolveEndedCallChatID(upd.Peer, discarded.ID)
		if !found {
			return nil
		}
		m.logger.Info("group call ended on Telegram", "chat_id", chatID, "call_id", discarded.ID)
		m.handleExternalCallEnd(chatID)
		return nil
	})

	meID := me.ID
	tgClient.AddRawHandler(&telegram.UpdateGroupCallParticipants{}, func(u telegram.Update, _ *telegram.Client) error {
		upd, ok := u.(*telegram.UpdateGroupCallParticipants)
		if !ok {
			return nil
		}
		for _, p := range upd.Participants {
			usr, ok := p.Peer.(*telegram.PeerUser)
			if !ok || usr.UserID != meID {
				continue
			}
			if p.Left {
				if callObj, ok := upd.Call.(*telegram.InputGroupCallObj); ok {
					if chatID, found := m.findChatIDByGroupCallID(callObj.ID); found {
						m.logger.Info("assistant removed/left group call", "chat_id", chatID, "call_id", callObj.ID)
						m.handleExternalCallEnd(chatID)
						return nil
					}
				}
			}
			if p.Muted && !p.CanSelfUnmute {
				m.logger.Info("assistant server-muted in group call")
			}
		}
		return nil
	})

	logger.Info("assistant connected for voice chats", "assistant_id", me.ID, "username", me.Username)
	// Pre-warm MemorySession peer cache across assistant's recent dialogs so
	// supergroups aren't missed right after a restart due to GetDialogs() defaulting to Limit=1.
	go func() {
		warmupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, dlErr := tgClient.GetDialogs(&telegram.DialogOptions{Limit: 200, Context: warmupCtx}); dlErr != nil {
			logger.Debug("initial assistant dialog warmup note", "error", dlErr)
		}
	}()
	return m, nil
}

// OnStreamEnd registers the callback invoked when an audio track finishes.
func (m *Manager) OnStreamEnd(fn StreamEndFunc) {
	m.mu.Lock()
	m.onEnd = fn
	m.mu.Unlock()
}

// OnCallEnded registers the callback invoked when Telegram discards a VC or removes the assistant.
func (m *Manager) OnCallEnded(fn func(chatID int64)) {
	m.mu.Lock()
	m.onCallEnded = fn
	m.mu.Unlock()
}

func (m *Manager) findChatIDByGroupCallID(groupCallID int64) (int64, bool) {
	if groupCallID == 0 {
		return 0, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for chatID, call := range m.active {
		if obj, ok := call.(*telegram.InputGroupCallObj); ok && obj.ID == groupCallID {
			return chatID, true
		}
	}
	return 0, false
}

func (m *Manager) resolveEndedCallChatID(peer telegram.Peer, groupCallID int64) (int64, bool) {
	if chatID, ok := m.findChatIDByGroupCallID(groupCallID); ok {
		return chatID, true
	}
	switch p := peer.(type) {
	case *telegram.PeerChannel:
		return -1000000000000 - p.ChannelID, true
	case *telegram.PeerChat:
		return -p.ChatID, true
	default:
		return 0, false
	}
}

func (m *Manager) handleExternalCallEnd(chatID int64) {
	pop := m.pushSuppressEnd(chatID)
	defer pop()

	m.mu.Lock()
	delete(m.active, chatID)
	delete(m.mediaState, chatID)
	cb := m.onCallEnded
	m.mu.Unlock()

	_ = m.call.Stop(chatID)
	if cb != nil {
		go cb(chatID)
	}
}

// Ready reports whether the MTProto assistant is connected and ready for voice chats.
func (m *Manager) Ready() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.ready && m.sig != nil
}

// AssistantInfo returns the connected assistant user ID and username.
func (m *Manager) AssistantInfo() (int64, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.meID, m.meUser
}

func extractInviteHash(invite string) (string, bool) {
	raw := strings.TrimSpace(invite)
	var hash string
	switch {
	case strings.Contains(raw, "/+"):
		parts := strings.Split(raw, "/+")
		hash = parts[len(parts)-1]
	case strings.Contains(raw, "joinchat/"):
		parts := strings.Split(raw, "joinchat/")
		hash = parts[len(parts)-1]
	default:
		return "", false
	}
	if cut := strings.IndexAny(hash, "?#/"); cut >= 0 {
		hash = hash[:cut]
	}
	hash = strings.TrimSpace(hash)
	return hash, hash != ""
}

func cacheUpdatesPeers(tg *telegram.Client, upd telegram.Updates) {
	if tg == nil || upd == nil {
		return
	}
	switch u := upd.(type) {
	case *telegram.UpdatesObj:
		tg.Cache.UpdatePeersToCache(u.Users, u.Chats)
	case *telegram.UpdatesCombined:
		tg.Cache.UpdatePeersToCache(u.Users, u.Chats)
	}
}

// JoinInviteLink makes the assistant join a group using an invite link or username
// and populates Gogram's peer cache for that chat even if already a member.
func (m *Manager) JoinInviteLink(invite string) error {
	if !m.Ready() || m.tg == nil {
		return errors.New("voice assistant is not configured")
	}
	invite = strings.TrimSpace(invite)
	if invite == "" {
		return errors.New("empty invite link")
	}
	if hash, ok := extractInviteHash(invite); ok {
		res, err := m.tg.MessagesImportChatInvite(hash)
		if err == nil {
			if okRes, isOk := res.(*telegram.MessagesChatInviteJoinResultOk); isOk {
				cacheUpdatesPeers(m.tg, okRes.Updates)
			}
			_, _ = m.tg.GetDialogs(&telegram.DialogOptions{Limit: 20})
			return nil
		}
		if telegram.MatchError(err, "USER_ALREADY_PARTICIPANT") {
			if chk, chkErr := m.tg.MessagesCheckChatInvite(hash); chkErr == nil {
				if already, isAlready := chk.(*telegram.ChatInviteAlready); isAlready && already.Chat != nil {
					m.tg.Cache.UpdatePeersToCache(nil, []telegram.Chat{already.Chat})
					return nil
				}
			}
			_, _ = m.tg.GetDialogs(&telegram.DialogOptions{Limit: 100})
			return nil
		}
		return err
	}
	ch, err := m.tg.JoinChannel(invite)
	if ch != nil {
		m.tg.Cache.UpdatePeersToCache(nil, []telegram.Chat{ch})
	}
	if err != nil && telegram.MatchError(err, "USER_ALREADY_PARTICIPANT") {
		peerArg := invite
		if matches := telegram.UsernameRe.FindStringSubmatch(invite); len(matches) >= 2 {
			peerArg = matches[1]
		}
		_, _ = m.tg.ResolvePeer(peerArg)
		return nil
	}
	return err
}

func (m *Manager) pushSuppressEnd(chatID int64) func() {
	m.mu.Lock()
	m.suppressEnd[chatID]++
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		if n := m.suppressEnd[chatID]; n <= 1 {
			delete(m.suppressEnd, chatID)
		} else {
			m.suppressEnd[chatID] = n - 1
		}
		m.mu.Unlock()
	}
}

// Play joins the voice chat (creating one if permitted) and streams the source,
// bounded by ctx (or a 25s safety timeout) so WebRTC/MTProto stalls cannot hang callers.
func (m *Manager) Play(ctx context.Context, chatID int64, filePath string, isVideo bool, speed float64) error {
	return m.play(ctx, chatID, filePath, isVideo, speed, true)
}

// PlayExisting streams inside an already-open voice chat without ever creating a new call.
func (m *Manager) PlayExisting(ctx context.Context, chatID int64, filePath string, isVideo bool, speed float64) error {
	return m.play(ctx, chatID, filePath, isVideo, speed, false)
}

// HasOpenGroupCall checks Telegram's group info to confirm an active Voice Chat still exists.
func (m *Manager) HasOpenGroupCall(chatID int64) (bool, error) {
	if !m.Ready() {
		return false, errors.New("voice assistant is not ready")
	}
	// Fast path: a call we are already connected to is still open (Telegram's UpdateGroupCall
	// event removes it from m.active when it ends), so skip the GetFullChannel round trip that
	// otherwise delayed every automatic track change.
	m.mu.RLock()
	_, tracked := m.active[chatID]
	m.mu.RUnlock()
	if tracked {
		if _, stateErr := m.call.GetState(chatID); stateErr == nil {
			return true, nil
		}
	}
	_, err := m.sig.ResolveOrCreateCall(chatID, false)
	if err == nil {
		return true, nil
	}
	if IsGroupCallEndedError(err) {
		m.mu.Lock()
		delete(m.active, chatID)
		delete(m.mediaState, chatID)
		m.mu.Unlock()
		return false, nil
	}
	return false, err
}

func (m *Manager) play(ctx context.Context, chatID int64, filePath string, isVideo bool, speed float64, allowCreate bool) error {
	if !m.Ready() {
		return errors.New("voice assistant is not connected; configure API_ID, API_HASH, and ASSISTANT_SESSION in .env")
	}
	if speed <= 0 {
		speed = 1.0
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		timeout := 35 * time.Second
		if isVideo {
			timeout = 45 * time.Second
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- m.playSync(ctx, chatID, filePath, isVideo, speed, allowCreate)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		return fmt.Errorf("voice playback start timed out: %w", ctx.Err())
	}
}

func (m *Manager) playSync(ctx context.Context, chatID int64, filePath string, isVideo bool, speed float64, allowCreate bool) error {
	unlock := m.lockChatOp(chatID)
	defer unlock()

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.ensureConnected(ctx, chatID, allowCreate, isVideo); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	actualIsVideo := isVideo
	src := buildSource(filePath, isVideo, speed)
	pop := m.pushSuppressEnd(chatID)
	err := m.call.SetStreamSources(chatID, src)
	pop()
	if err != nil {
		// If the container lacks a valid video stream, fall back to audio-only smoothly without stalling VC.
		if isVideo && ctx.Err() == nil {
			audioSrc := buildSource(filePath, false, speed)
			popA := m.pushSuppressEnd(chatID)
			errA := m.call.SetStreamSources(chatID, audioSrc)
			popA()
			if errA == nil {
				// Keep playback alive, but make the downgrade loud in logs so a broken
				// video pipeline (missing libvpx, no video stream, encoder failure) can
				// be diagnosed instead of silently turning /vplay into /play.
				m.logger.Warn("vplay fell back to audio-only: video stream unavailable",
					"chat_id", chatID, "file", filePath, "video_err", err)
				if diag := music.DiagnoseFFmpegFile(m.cfg.FFmpegPath, filePath); diag != "" {
					m.logger.Error("vplay video diagnostics", "chat_id", chatID, "file", filePath, "diag", diag)
				}
				m.syncParticipantMediaState(chatID, true)
				return nil
			}
			// Only downgrade to audio-only on rejoin when the original failure was media/FFmpeg-related;
			// stale WebRTC errors should retry with the original video source.
			if isMediaOrFFmpegError(err) && !isMediaOrFFmpegError(errA) {
				src = audioSrc
				actualIsVideo = false
			}
		}
		if isMediaOrFFmpegError(err) {
			if diag := music.DiagnoseFFmpegFile(m.cfg.FFmpegPath, filePath); diag != "" {
				m.logger.Error("ffmpeg stream diagnostic failed", "chat_id", chatID, "file", filePath, "diag", diag, "error", err)
				return fmt.Errorf("%w (%s)", err, diag)
			}
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Retry full rejoin once if WebRTC connection went stale.
		_ = m.leaveLocked(chatID)
		if err := ctx.Err(); err != nil {
			return err
		}
		if err2 := m.ensureConnected(ctx, chatID, allowCreate, actualIsVideo); err2 != nil {
			return fmt.Errorf("stream start failed (%w) and rejoin failed (%v)", err, err2)
		}
		pop2 := m.pushSuppressEnd(chatID)
		err3 := m.call.SetStreamSources(chatID, src)
		pop2()
		if err3 != nil {
			return fmt.Errorf("set stream source after rejoin: %w", err3)
		}
	}
	m.syncParticipantMediaState(chatID, !actualIsVideo)
	return nil
}

func isMediaOrFFmpegError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gotgcall.ErrFile) || errors.Is(err, gotgcall.ErrFFmpegSpawn) || errors.Is(err, gotgcall.ErrFFmpegCrashed) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "input file unreadable") ||
		strings.Contains(low, "no playable audio or video stream") ||
		strings.Contains(low, "ffmpeg failed")
}

func (m *Manager) lockChatOp(chatID int64) func() {
	mu := &m.opMu[uint64(chatID)%uint64(len(m.opMu))]
	mu.Lock()
	return mu.Unlock
}

func (m *Manager) ensureConnected(ctx context.Context, chatID int64, allowCreate, isVideo bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.RLock()
	_, connected := m.active[chatID]
	m.mu.RUnlock()

	if connected {
		if _, err := m.call.GetState(chatID); err == nil {
			return nil
		}
		m.mu.Lock()
		delete(m.active, chatID)
		delete(m.mediaState, chatID)
		m.mu.Unlock()
	}

	inputCall, err := m.sig.ResolveOrCreateCall(chatID, allowCreate)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	_ = m.call.Stop(chatID)
	localParams, err := m.call.CreateCall(chatID)
	if err != nil {
		return fmt.Errorf("create local WebRTC call: %w", err)
	}
	if err := ctx.Err(); err != nil {
		_ = m.call.Stop(chatID)
		return err
	}

	remoteParams, err := m.joinAndGetRemoteParams(inputCall, localParams, isVideo)
	if err != nil {
		_ = m.call.Stop(chatID)
		return err
	}
	if err := ctx.Err(); err != nil {
		_ = m.sig.LeaveGroupCall(inputCall)
		_ = m.call.Stop(chatID)
		return err
	}

	if err := m.call.Connect(chatID, remoteParams); err != nil {
		_ = m.sig.LeaveGroupCall(inputCall)
		_ = m.call.Stop(chatID)
		return fmt.Errorf("connect WebRTC call: %w", err)
	}
	if err := ctx.Err(); err != nil {
		_ = m.sig.LeaveGroupCall(inputCall)
		_ = m.call.Stop(chatID)
		return err
	}

	m.mu.Lock()
	m.active[chatID] = inputCall
	m.mediaState[chatID] = participantMediaState{
		known:        true,
		videoStopped: !isVideo,
	}
	m.mu.Unlock()
	return nil
}

func (m *Manager) lockMediaSync(chatID int64) func() {
	mu := &m.mediaSyncMu[uint64(chatID)%uint64(len(m.mediaSyncMu))]
	mu.Lock()
	return mu.Unlock
}

func (m *Manager) handleMediaUpgrade(chatID int64, upgradeState gotgcall.MediaState) {
	m.syncParticipantMediaState(chatID, upgradeState.VideoStopped)
}

func (m *Manager) syncParticipantMediaState(chatID int64, fallbackVideoStopped bool) {
	if !m.Ready() {
		return
	}
	unlock := m.lockMediaSync(chatID)
	defer unlock()

	m.mu.RLock()
	call, hasCall := m.active[chatID]
	prev := m.mediaState[chatID]
	m.mu.RUnlock()
	if !hasCall || call == nil {
		return
	}

	desired := participantMediaState{
		known:        true,
		videoStopped: fallbackVideoStopped,
	}
	if cur, err := m.call.GetState(chatID); err == nil {
		desired.muted = cur.Muted
		desired.videoPaused = cur.Paused
		desired.videoStopped = cur.VideoStopped
		desired.presentationPaused = cur.PresentationPaused
	}

	if prev.known {
		videoSame := prev.videoStopped == desired.videoStopped
		muteSame := prev.muted == desired.muted
		pauseSame := desired.videoStopped || (prev.videoPaused == desired.videoPaused && prev.presentationPaused == desired.presentationPaused)
		if videoSame && muteSame && pauseSame {
			return
		}
	}

	req := &editGroupCallParticipantReq{
		Call:        call,
		Participant: &telegram.InputPeerSelf{},
	}
	if !prev.known || prev.videoStopped != desired.videoStopped {
		v := desired.videoStopped
		req.VideoStopped = &v
	}
	if !prev.known || prev.muted != desired.muted {
		v := desired.muted
		req.Muted = &v
	}
	if !desired.videoStopped && (!prev.known || prev.videoStopped != desired.videoStopped || prev.videoPaused != desired.videoPaused) {
		v := desired.videoPaused
		req.VideoPaused = &v
	}
	if !desired.videoStopped && (!prev.known || prev.videoStopped != desired.videoStopped || prev.presentationPaused != desired.presentationPaused) {
		v := desired.presentationPaused
		req.PresentationPaused = &v
	}
	if prev.known && !prev.videoStopped && desired.videoStopped && (prev.videoPaused || prev.presentationPaused) {
		vFalse := false
		req.VideoPaused = &vFalse
		req.PresentationPaused = &vFalse
		desired.videoPaused = false
		desired.presentationPaused = false
	}

	if req.VideoStopped == nil && req.Muted == nil && req.VideoPaused == nil && req.PresentationPaused == nil {
		return
	}

	rpcCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := m.sig.EditGroupCallParticipant(rpcCtx, req); err != nil {
		m.logger.Warn("failed syncing participant media state", "chat_id", chatID, "video_stopped", desired.videoStopped, "error", err)
		return
	}

	m.mu.Lock()
	if _, stillActive := m.active[chatID]; stillActive {
		if desired.videoStopped {
			desired.videoPaused = false
			desired.presentationPaused = false
		}
		m.mediaState[chatID] = desired
	}
	m.mu.Unlock()
}

type gogramSignaler struct {
	tg  *telegram.Client
	cfg *config.Config
}

func (g *gogramSignaler) GetMe() (*telegram.UserObj, error) {
	return g.tg.GetMe()
}

func (g *gogramSignaler) JoinGroupCall(params *telegram.PhoneJoinGroupCallParams) (telegram.Updates, error) {
	return g.tg.PhoneJoinGroupCall(params)
}

func (g *gogramSignaler) EditGroupCallParticipant(ctx context.Context, req *editGroupCallParticipantReq) error {
	_, err := g.tg.MakeRequestCtx(ctx, req)
	return err
}

func (g *gogramSignaler) LeaveGroupCall(call telegram.InputGroupCall) error {
	_, err := g.tg.PhoneLeaveGroupCall(call, 0)
	return err
}

func (g *gogramSignaler) resolvePeerWithRefresh(chatID int64) (telegram.InputPeer, error) {
	if peer, err := g.tg.ResolvePeer(chatID); err == nil {
		return peer, nil
	}
	// Bare GetDialogs() in Gogram defaults to Limit=1; fetch progressive batches so
	// MemorySession populates supergroups/chats deeper than the newest dialog.
	for _, lim := range []int32{100, 500} {
		_, _ = g.tg.GetDialogs(&telegram.DialogOptions{Limit: lim})
		if peer, err := g.tg.ResolvePeer(chatID); err == nil {
			return peer, nil
		}
	}
	return g.tg.ResolvePeer(chatID)
}

func (g *gogramSignaler) ResolveOrCreateCall(chatID int64, allowCreate bool) (telegram.InputGroupCall, error) {
	peer, err := g.resolvePeerWithRefresh(chatID)
	if err != nil {
		return nil, fmt.Errorf("assistant could not resolve chat %d (make sure assistant joined the group): %w", chatID, err)
	}

	switch p := peer.(type) {
	case *telegram.InputPeerChannel:
		full, err := g.tg.ChannelsGetFullChannel(&telegram.InputChannelObj{
			ChannelID:  p.ChannelID,
			AccessHash: p.AccessHash,
		})
		if err != nil {
			return nil, fmt.Errorf("get full channel: %w", err)
		}
		cf, ok := full.FullChat.(*telegram.ChannelFull)
		if !ok {
			return nil, errors.New("unexpected channel full response")
		}
		if cf.Call != nil {
			return cf.Call, nil
		}
		if !allowCreate {
			return nil, ErrGroupCallAlreadyEnded
		}
		// Try creating a voice chat if assistant has admin privileges.
		upds, createErr := g.tg.PhoneCreateGroupCall(&telegram.PhoneCreateGroupCallParams{
			Peer:     p,
			RandomID: rand.Int32(),
			Title:    g.cfg.BotName() + " Voice Chat",
		})
		if createErr != nil {
			return nil, errors.New("no active voice chat in this group — please start a Video/Voice Chat first")
		}
		if call := extractInputGroupCall(upds); call != nil {
			return call, nil
		}
		// Re-fetch full channel after creating call.
		full2, err := g.tg.ChannelsGetFullChannel(&telegram.InputChannelObj{
			ChannelID:  p.ChannelID,
			AccessHash: p.AccessHash,
		})
		if err == nil {
			if cf2, ok := full2.FullChat.(*telegram.ChannelFull); ok && cf2.Call != nil {
				return cf2.Call, nil
			}
		}
		return nil, errors.New("no active voice chat found after creation attempt")

	case *telegram.InputPeerChat:
		full, err := g.tg.MessagesGetFullChat(p.ChatID)
		if err != nil {
			return nil, fmt.Errorf("get full chat: %w", err)
		}
		cf, ok := full.FullChat.(*telegram.ChatFullObj)
		if !ok {
			return nil, errors.New("unexpected chat full response")
		}
		if cf.Call != nil {
			return cf.Call, nil
		}
		if !allowCreate {
			return nil, ErrGroupCallAlreadyEnded
		}
		upds, createErr := g.tg.PhoneCreateGroupCall(&telegram.PhoneCreateGroupCallParams{
			Peer:     p,
			RandomID: rand.Int32(),
			Title:    g.cfg.BotName() + " Voice Chat",
		})
		if createErr != nil {
			return nil, errors.New("no active voice chat in this group — please start a Voice Chat first")
		}
		if call := extractInputGroupCall(upds); call != nil {
			return call, nil
		}
		return nil, errors.New("no active voice chat found")
	default:
		return nil, fmt.Errorf("unsupported peer type %T", peer)
	}
}

func extractInputGroupCall(upds telegram.Updates) telegram.InputGroupCall {
	uObj, ok := upds.(*telegram.UpdatesObj)
	if !ok {
		return nil
	}
	for _, u := range uObj.Updates {
		if gc, ok := u.(*telegram.UpdateGroupCall); ok {
			if callObj, ok := gc.Call.(*telegram.GroupCallObj); ok {
				return &telegram.InputGroupCallObj{
					ID:         callObj.ID,
					AccessHash: callObj.AccessHash,
				}
			}
		}
	}
	return nil
}

func (m *Manager) joinAndGetRemoteParams(call telegram.InputGroupCall, localParams string, isVideo bool) (string, error) {
	m.mu.RLock()
	meID := m.meID
	meAccessHash := m.meAccessHash
	m.mu.RUnlock()

	if meID == 0 || meAccessHash == 0 {
		me, err := m.sig.GetMe()
		if err != nil {
			return "", fmt.Errorf("assistant GetMe: %w", err)
		}
		meID = me.ID
		meAccessHash = me.AccessHash
		m.mu.Lock()
		m.meID = meID
		m.meAccessHash = meAccessHash
		m.mu.Unlock()
	}

	updates, err := m.sig.JoinGroupCall(&telegram.PhoneJoinGroupCallParams{
		Call:         call,
		VideoStopped: !isVideo,
		JoinAs: &telegram.InputPeerUser{
			UserID:     meID,
			AccessHash: meAccessHash,
		},
		Params: &telegram.DataJson{Data: localParams},
	})
	if err != nil {
		return "", fmt.Errorf("phone.JoinGroupCall: %w", err)
	}
	if u, ok := updates.(*telegram.UpdatesObj); ok {
		for _, upd := range u.Updates {
			if conn, ok := upd.(*telegram.UpdateGroupCallConnection); ok && conn.Params != nil {
				return conn.Params.Data, nil
			}
		}
	}
	return "", errors.New("no UpdateGroupCallConnection returned by Telegram")
}

// Pause pauses active playback in chatID.
func (m *Manager) Pause(chatID int64) (bool, error) {
	return m.call.Pause(chatID)
}

// Resume resumes paused playback in chatID.
func (m *Manager) Resume(chatID int64) (bool, error) {
	return m.call.Resume(chatID)
}

// SeekBy shifts playback position by deltaMs milliseconds.
func (m *Manager) SeekBy(chatID int64, deltaMs int64) error {
	return m.call.SeekBy(chatID, deltaMs)
}

// TimeMs returns elapsed playback duration in milliseconds.
func (m *Manager) TimeMs(chatID int64) (uint64, error) {
	return m.call.Time(chatID)
}

// ErrGroupCallAlreadyEnded indicates Telegram reported the group call is already closed.
var ErrGroupCallAlreadyEnded = errors.New("group call has already ended")

// IsGroupCallEndedError reports whether err indicates the Telegram VC has already ended.
func IsGroupCallEndedError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrGroupCallAlreadyEnded) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "groupcall_forbidden") ||
		strings.Contains(lower, "group call has already ended") ||
		strings.Contains(lower, "groupcall_invalid")
}

// Leave stops media and disconnects from the Telegram voice chat.
func (m *Manager) Leave(chatID int64) error {
	unlock := m.lockChatOp(chatID)
	defer unlock()
	return m.leaveLocked(chatID)
}

func (m *Manager) leaveLocked(chatID int64) error {
	pop := m.pushSuppressEnd(chatID)
	defer pop()

	m.mu.Lock()
	inputCall, hasCall := m.active[chatID]
	delete(m.active, chatID)
	delete(m.mediaState, chatID)
	m.mu.Unlock()

	errStop := m.call.Stop(chatID)
	if hasCall && m.sig != nil {
		if err := m.sig.LeaveGroupCall(inputCall); err != nil && errStop == nil {
			if IsGroupCallEndedError(err) {
				errStop = ErrGroupCallAlreadyEnded
			} else {
				errStop = err
			}
		}
	}
	return errStop
}

// ActiveCalls returns the list of chat IDs currently in voice calls.
func (m *Manager) ActiveCalls() []int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]int64, 0, len(m.active))
	for id := range m.active {
		out = append(out, id)
	}
	return out
}

// Close tears down all active calls and disconnects the assistant.
func (m *Manager) Close() {
	for _, chatID := range m.ActiveCalls() {
		_ = m.Leave(chatID)
	}
	if m.call != nil {
		_ = m.call.Close()
	}
	if m.tg != nil {
		_ = m.tg.Disconnect()
	}
}

func buildSource(source string, isVideo bool, speed float64) gotgcall.Source {
	quoted := shellQuote(source)
	isHTTP := strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://")

	probePrefix := "-fflags +discardcorrupt+genpts -err_detect ignore_err -analyzeduration 1000000 -probesize 512k"
	if isHTTP {
		probePrefix += " -reconnect 1 -reconnect_at_eof 1 -reconnect_streamed 1 -reconnect_delay_max 5 -timeout 10000000"
	}

	afFlag := ""
	vfFilter := "scale=640:360:force_original_aspect_ratio=decrease,pad=640:360:(ow-iw)/2:(oh-ih)/2"
	if speed != 1.0 && speed > 0 {
		afFlag = fmt.Sprintf(` -af "%s"`, buildAtempoFilter(speed))
		vfFilter = fmt.Sprintf("setpts=PTS/%.4f,%s", speed, vfFilter)
	}

	audioCmd := fmt.Sprintf(`ffmpeg -hide_banner -loglevel error -nostdin %s -i %s -map 0:a? -vn -sn -dn%s -c:a libopus -b:a 128k -vbr on -compression_level 6 -frame_duration 20 -page_duration 20000 -application audio -mapping_family 0 -ar 48000 -ac 2 -threads 1 -f ogg pipe:1`, probePrefix, quoted, afFlag)
	if !isVideo {
		return gotgcall.FromShell(audioCmd, gotgcall.TrackAudio)
	}
	videoCmd := fmt.Sprintf(`ffmpeg -hide_banner -loglevel error -nostdin -re %s -i %s -map 0:v? -an -sn -dn -c:v libvpx -b:v 400k -minrate 250k -maxrate 450k -bufsize 800k -deadline realtime -cpu-used 6 -threads 2 -vf %s -r 24 -g 48 -keyint_min 48 -auto-alt-ref 0 -error-resilient 1 -f ivf pipe:1`, probePrefix, quoted, vfFilter)
	ms := gotgcall.FromShells(audioCmd, videoCmd)
	if !isHTTP {
		ms.WithParallelSpawn()
	}
	return ms
}

// shellQuote double-quotes s using gotgcall's tokenizeShell escape rules (\\ and \")
// so file paths with spaces or single quotes pass safely without /bin/sh invocation.
func shellQuote(s string) string {
	repl := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + repl.Replace(s) + `"`
}

// buildAtempoFilter chains ffmpeg atempo filters for arbitrary ratios (atempo accepts [0.5, 2.0] per stage).
func buildAtempoFilter(speed float64) string {
	var parts []string
	rem := speed
	for rem > 2.0 {
		parts = append(parts, "atempo=2.0")
		rem /= 2.0
	}
	for rem < 0.5 {
		parts = append(parts, "atempo=0.5")
		rem /= 0.5
	}
	parts = append(parts, fmt.Sprintf("atempo=%.4f", rem))
	return strings.Join(parts, ",")
}
