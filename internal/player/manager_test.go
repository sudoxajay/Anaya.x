package player

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
	"anayamusic/internal/music"
	"anayamusic/internal/voice"
)

type mockVoice struct {
	mu      sync.Mutex
	played  []string
	onEnd   voice.StreamEndFunc
	ready   bool
	active  map[int64]bool
	stopped int
	joinErr error
	joined  []string
}

func newMockVoice() *mockVoice {
	return &mockVoice{ready: true, active: make(map[int64]bool)}
}

func (v *mockVoice) OnStreamEnd(fn voice.StreamEndFunc) {
	v.mu.Lock()
	v.onEnd = fn
	v.mu.Unlock()
}

func (v *mockVoice) Play(_ context.Context, chatID int64, filePath string, _ bool, _ float64) error {
	v.mu.Lock()
	v.played = append(v.played, filePath)
	v.active[chatID] = true
	v.mu.Unlock()
	return nil
}

func (v *mockVoice) Pause(int64) (bool, error)      { return true, nil }
func (v *mockVoice) Resume(int64) (bool, error)     { return true, nil }
func (v *mockVoice) SeekBy(int64, int64) error      { return nil }
func (v *mockVoice) TimeMs(int64) (uint64, error)   { return 15000, nil }
func (v *mockVoice) Ready() bool                    { return v.ready }
func (v *mockVoice) AssistantInfo() (int64, string) { return 1, "assist" }
func (v *mockVoice) JoinInviteLink(inv string) error {
	v.mu.Lock()
	v.joined = append(v.joined, inv)
	err := v.joinErr
	v.mu.Unlock()
	return err
}
func (v *mockVoice) Leave(chatID int64) error {
	v.mu.Lock()
	delete(v.active, chatID)
	v.stopped++
	v.mu.Unlock()
	return nil
}
func (v *mockVoice) ActiveCalls() []int64 { return nil }
func (v *mockVoice) Close()               {}

func (v *mockVoice) triggerEnd(chatID int64) {
	v.mu.Lock()
	fn := v.onEnd
	v.mu.Unlock()
	if fn != nil {
		fn(chatID, nil)
	}
}

func TestAutoplayPrefetchesAndPlaysInstantlyOnEndAndSkip(t *testing.T) {
	var mu sync.Mutex
	var playlistRequests int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/playlist":
			mu.Lock()
			playlistRequests++
			mu.Unlock()
			link := r.URL.Query().Get("link")
			if link == "https://www.youtube.com/watch?v=trackSeed01&list=RDtrackSeed01" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"videos": []map[string]any{
						{"vidid": "trackNext02", "title": "Similar Track Two", "duration_min": "3:10", "duration_sec": 190},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"videos": []map[string]any{
					{"vidid": "trackNext03", "title": "Similar Track Three", "duration_min": "3:20", "duration_sec": 200},
				},
			})
		case "/api/musicbot/play/trackSeed01", "/api/musicbot/play/trackNext02", "/api/musicbot/play/trackNext03":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(make([]byte, 4096))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tmpDir := t.TempDir()
	cfg := &config.Config{
		DownloadTimeout:        10 * time.Second,
		HTTPTimeout:            5 * time.Second,
		MaxConcurrentDownloads: 4,
		MaxQueueSize:           50,
		AutoplayDefault:        true,
	}
	svc := music.NewService(
		music.NewRiteshClient(srv.URL, "rkey", 5*time.Second, 10*time.Second),
		music.NewYukiClient(srv.URL, srv.URL, "ykey", 5*time.Second, 10*time.Second),
		music.NewCache(5*time.Minute),
		tmpDir,
		4,
		slog.Default(),
	)

	mv := newMockVoice()
	rootCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr := NewManager(rootCtx, cfg, nil, svc, mv, nil, slog.Default())

	chatID := int64(-100777)
	started, _, _, err := mgr.EnqueueAndPlay(rootCtx, chatID, false, 99, "Ajay", []music.Track{
		{ID: "trackSeed01", Title: "Seed Song", DurationSec: 180, DurationText: "3:00", Source: "ritesh"},
	}, false)
	if err != nil || !started {
		t.Fatalf("EnqueueAndPlay failed: started=%v err=%v", started, err)
	}

	// Wait briefly for background prefetch to finish downloading trackNext02 before trackSeed01 ends.
	st := mgr.getOrCreateState(rootCtx, chatID)
	deadline := time.Now().Add(3 * time.Second)
	var preloaded *QueuedTrack
	for time.Now().Before(deadline) {
		st.mu.Lock()
		preloaded = st.PreparedAutoplay
		st.mu.Unlock()
		if preloaded != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if preloaded == nil || preloaded.Track == nil || preloaded.Track.ID != "trackNext02" {
		t.Fatalf("expected trackNext02 to be pre-fetched while seed song plays, got %+v", preloaded)
	}
	if _, err := os.Stat(preloaded.Track.LocalPath); err != nil {
		t.Fatalf("expected pre-fetched audio file on disk: %v", err)
	}

	// Simulate manual /skip — must immediately play pre-fetched trackNext02.
	skippedTo, err := mgr.Skip(rootCtx, chatID)
	if err != nil || skippedTo == nil || skippedTo.ID != "trackNext02" {
		t.Fatalf("expected /skip to play trackNext02 immediately, got %+v err=%v", skippedTo, err)
	}

	// Wait for next background prefetch (trackNext03) while trackNext02 plays.
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st.mu.Lock()
		preloaded = st.PreparedAutoplay
		st.mu.Unlock()
		if preloaded != nil && preloaded.Track != nil && preloaded.Track.ID == "trackNext03" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if preloaded == nil || preloaded.Track == nil || preloaded.Track.ID != "trackNext03" {
		t.Fatalf("expected trackNext03 to be pre-fetched, got %+v", preloaded)
	}

	// Simulate natural stream end — must immediately play pre-fetched trackNext03.
	mv.triggerEnd(chatID)
	time.Sleep(50 * time.Millisecond)
	cur, _, _, _, _, _, _ := mgr.Snapshot(rootCtx, chatID)
	if cur == nil || cur.Track == nil || cur.Track.ID != "trackNext03" {
		t.Fatalf("expected natural stream end to advance to trackNext03, got %+v", cur)
	}
}

func TestForcePlayInterruptsCurrentWithoutClearingQueue(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/musicbot/play/trackBase01", "/api/musicbot/play/trackQueue1", "/api/musicbot/play/trackForce1":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(make([]byte, 4096))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := &config.Config{
		DownloadTimeout:        10 * time.Second,
		HTTPTimeout:            5 * time.Second,
		MaxConcurrentDownloads: 4,
		MaxQueueSize:           50,
	}
	svc := music.NewService(
		music.NewRiteshClient(srv.URL, "rkey", 5*time.Second, 10*time.Second),
		music.NewYukiClient(srv.URL, srv.URL, "ykey", 5*time.Second, 10*time.Second),
		music.NewCache(5*time.Minute),
		t.TempDir(),
		4,
		slog.Default(),
	)

	mv := newMockVoice()
	rootCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr := NewManager(rootCtx, cfg, nil, svc, mv, nil, slog.Default())

	chatID := int64(-100888)
	_, _, _, err := mgr.EnqueueAndPlay(rootCtx, chatID, false, 1, "UserA", []music.Track{
		{ID: "trackBase01", Title: "First Track", DurationSec: 120, DurationText: "2:00"},
	}, false)
	if err != nil {
		t.Fatalf("EnqueueAndPlay trackBase01 failed: %v", err)
	}

	started, qPos, _, err := mgr.EnqueueAndPlay(rootCtx, chatID, false, 2, "UserB", []music.Track{
		{ID: "trackQueue1", Title: "Queued Track", DurationSec: 130, DurationText: "2:10"},
	}, false)
	if err != nil || started || qPos != 1 {
		t.Fatalf("expected trackQueue1 at position 1, got started=%v qPos=%d err=%v", started, qPos, err)
	}

	forced, err := mgr.ForcePlay(rootCtx, chatID, false, 3, "Admin", []music.Track{
		{ID: "trackForce1", Title: "Forced Track", DurationSec: 140, DurationText: "2:20"},
	}, false)
	if err != nil || forced == nil || forced.ID != "trackForce1" {
		t.Fatalf("ForcePlay failed: forced=%+v err=%v", forced, err)
	}

	cur, q, _, _, _, _, _ := mgr.Snapshot(rootCtx, chatID)
	if cur == nil || cur.Track == nil || cur.Track.ID != "trackForce1" {
		t.Fatalf("expected active trackForce1 after ForcePlay, got %+v", cur)
	}
	if len(q) != 1 || q[0].Track.ID != "trackQueue1" {
		t.Fatalf("expected existing queue preserved after ForcePlay, got len=%d", len(q))
	}
}

func TestEnsureAssistantApprovesPendingAndInviteJoinRequests(t *testing.T) {
	// Subcase 1: Assistant already has a pending join request -> approved directly without exporting invite link.
	var exportedOnPending int
	var approvedOnPending int
	srvPending := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"left","user":{"id":1,"is_bot":false,"first_name":"Assist"}}}`))
		case strings.HasSuffix(r.URL.Path, "/approveChatJoinRequest"):
			approvedOnPending++
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/exportChatInviteLink"):
			exportedOnPending++
			_, _ = w.Write([]byte(`{"ok":true,"result":"https://t.me/+testinvite"}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer srvPending.Close()

	bPending := &gotgbot.Bot{
		Token: "123:TEST",
		User:  gotgbot.User{Id: 999, IsBot: true, FirstName: "Bot"},
		BotClient: &gotgbot.BaseBotClient{
			Client:             http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{APIURL: srvPending.URL},
		},
	}
	mv1 := newMockVoice()
	m1 := NewManager(context.Background(), &config.Config{}, nil, nil, mv1, bPending, slog.Default())
	if err := m1.ensureAssistantInChat(-100999); err != nil {
		t.Fatalf("expected pending join request approval to succeed, got %v", err)
	}
	if approvedOnPending != 1 || exportedOnPending != 0 || len(mv1.joined) != 0 {
		t.Fatalf("expected direct approval without invite link, approved=%d exported=%d joined=%d", approvedOnPending, exportedOnPending, len(mv1.joined))
	}

	// Subcase 2: Request-only GC returns INVITE_REQUEST_SENT on JoinInviteLink -> bot approves join request automatically.
	var approveCalls int
	srvInvite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			if strings.Contains(body, "999") {
				_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"administrator","can_be_edited":false,"can_manage_chat":true,"can_delete_messages":false,"can_manage_video_chats":true,"can_restrict_members":false,"can_promote_members":false,"can_change_info":false,"can_invite_users":true,"can_post_stories":false,"can_edit_stories":false,"can_delete_stories":false,"is_anonymous":false,"user":{"id":999,"is_bot":true,"first_name":"Bot"}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"status":"left","user":{"id":1,"is_bot":false,"first_name":"Assist"}}}`))
		case strings.HasSuffix(r.URL.Path, "/approveChatJoinRequest"):
			approveCalls++
			if approveCalls == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: HIDE_REQUESTER_MISSING"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/exportChatInviteLink"):
			_, _ = w.Write([]byte(`{"ok":true,"result":"https://t.me/+requestonly"}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer srvInvite.Close()

	bInvite := &gotgbot.Bot{
		Token: "123:TEST",
		User:  gotgbot.User{Id: 999, IsBot: true, FirstName: "Bot"},
		BotClient: &gotgbot.BaseBotClient{
			Client:             http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{APIURL: srvInvite.URL},
		},
	}
	mv2 := newMockVoice()
	mv2.joinErr = errors.New("RPC error 400: INVITE_REQUEST_SENT")
	m2 := NewManager(context.Background(), &config.Config{}, nil, nil, mv2, bInvite, slog.Default())
	if err := m2.ensureAssistantInChat(-100888); err != nil {
		t.Fatalf("expected INVITE_REQUEST_SENT + ApproveChatJoinRequest to succeed, got %v", err)
	}
	if approveCalls != 2 || len(mv2.joined) != 1 || mv2.joined[0] != "https://t.me/+requestonly" {
		t.Fatalf("expected invite join + auto-approve, approveCalls=%d joined=%v", approveCalls, mv2.joined)
	}
}

func TestSessionVibeRetentionAndAutoplaySkip(t *testing.T) {
	mgr := NewManager(context.Background(), &config.Config{}, nil, nil, newMockVoice(), nil, slog.Default())
	st := mgr.getOrCreateState(context.Background(), -100777)

	// Manual Hindi Romantic Slowed+Reverb song anchors SessionVibe.
	mgr.updateSessionVibeLocked(st, &music.Track{Title: "Kesariya (Slowed + Reverb) Arijit Singh"}, true)
	if st.SessionVibe == nil || st.SessionVibe.Genre != "bollywood" || st.SessionVibe.Version != "slowed_reverb" {
		t.Fatalf("expected bollywood/slowed_reverb session vibe, got %+v", st.SessionVibe)
	}

	// Autoplay playing an unlabelled/generic track keeps genre and slowed_reverb anchored.
	mgr.updateSessionVibeLocked(st, &music.Track{Title: "Unknown Ambient Track"}, false)
	if st.SessionVibe == nil || st.SessionVibe.Genre != "bollywood" || st.SessionVibe.Version != "slowed_reverb" {
		t.Fatalf("expected autoplay track to retain manual genre/version, got %+v", st.SessionVibe)
	}

	// Explicit manual switch to high-confidence Phonk resets SessionVibe immediately.
	mgr.updateSessionVibeLocked(st, &music.Track{Title: "Murder In My Mind Drift Phonk", Artist: "Kordhell"}, true)
	if st.SessionVibe == nil || st.SessionVibe.Genre != "phonk" {
		t.Fatalf("expected manual high-confidence switch to phonk, got %+v", st.SessionVibe)
	}

	// AutoplaySkip rejects when playing manually with Autoplay disabled and empty queue.
	st.mu.Lock()
	st.Autoplay = false
	st.IsPlaying = true
	st.Queue = nil
	st.mu.Unlock()
	if _, err := mgr.AutoplaySkip(context.Background(), -100777); err == nil {
		t.Fatal("expected AutoplaySkip to fail when autoplay is disabled")
	}
}

type lifecycleMockVoice struct {
	*mockVoice
	callOpen       bool
	onCallEnded    func(int64)
	playExistingCt int
}

func (v *lifecycleMockVoice) OnCallEnded(fn func(int64)) {
	v.onCallEnded = fn
}

func (v *lifecycleMockVoice) HasOpenGroupCall(int64) (bool, error) {
	return v.callOpen, nil
}

func (v *lifecycleMockVoice) PlayExisting(ctx context.Context, chatID int64, filePath string, isVideo bool, speed float64) error {
	v.playExistingCt++
	return v.Play(ctx, chatID, filePath, isVideo, speed)
}

func TestClosedVCPreventsAutoplaySearchAndClearsState(t *testing.T) {
	searchHits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		searchHits++
		http.NotFound(w, r)
	}))
	defer srv.Close()

	svc := music.NewService(
		music.NewRiteshClient(srv.URL, "rkey", 2*time.Second, 5*time.Second),
		music.NewYukiClient(srv.URL, srv.URL, "ykey", 2*time.Second, 5*time.Second),
		music.NewCache(time.Minute),
		t.TempDir(),
		2,
		slog.Default(),
	)
	mv := &lifecycleMockVoice{mockVoice: newMockVoice(), callOpen: false}
	mgr := NewManager(context.Background(), &config.Config{AutoplayDefault: true, DownloadTimeout: 5 * time.Second}, nil, svc, mv, nil, slog.Default())

	st := mgr.getOrCreateState(context.Background(), -100555)
	st.mu.Lock()
	st.Autoplay = true
	st.IsPlaying = true
	st.Current = &QueuedTrack{Track: &music.Track{ID: "track123456", Title: "Seed Track"}, RequesterName: "Ajay"}
	st.Queue = []*QueuedTrack{{Track: &music.Track{ID: "queued12345", Title: "Queued Track"}}}
	st.mu.Unlock()

	// Stream end when VC is closed must clear queue/state without searching or playing queued tracks.
	if _, err := mgr.advanceNext(context.Background(), st, false); err != nil {
		t.Fatalf("expected clean exit on closed VC, got %v", err)
	}
	if searchHits != 0 {
		t.Fatalf("expected 0 autoplay search requests when VC is closed, got %d", searchHits)
	}
	if st.IsPlaying || st.Current != nil || len(st.Queue) != 0 {
		t.Fatalf("expected cleared state after VC close, got playing=%v cur=%v queue=%d", st.IsPlaying, st.Current, len(st.Queue))
	}

	// External OnCallEnded callback stops active playback cleanly.
	st.mu.Lock()
	st.IsPlaying = true
	st.Current = &QueuedTrack{Track: &music.Track{ID: "track789012", Title: "Playing Track"}}
	st.mu.Unlock()
	if mv.onCallEnded == nil {
		t.Fatal("expected Manager to register OnCallEnded handler")
	}
	mv.onCallEnded(-100555)
	if st.IsPlaying || st.Current != nil {
		t.Fatalf("expected OnCallEnded to reset active playback, got playing=%v cur=%v", st.IsPlaying, st.Current)
	}
}

func TestAutoplayCooldownAllowsTopArtistsToReturnAndPurgesSkippedPool(t *testing.T) {
	mgr := NewManager(context.Background(), &config.Config{AutoplayDefault: true}, nil, nil, newMockVoice(), nil, slog.Default())
	st := mgr.getOrCreateState(context.Background(), -100666)

	// Playing several songs must cap RecentArtists to compact cooldown (<= maxRecentArtists=5)
	// so early genre stars are never permanently locked out.
	tracks := []*music.Track{
		{ID: "t1", Title: "Song 1 - Arijit Singh", Artist: "T-Series"},
		{ID: "t2", Title: "Song 2 - Atif Aslam", Artist: "Tips Official"},
		{ID: "t3", Title: "Song 3 - Vishal Mishra", Artist: "T-Series"},
		{ID: "t4", Title: "Song 4 - Jubin Nautiyal", Artist: "Zee Music Company"},
		{ID: "t5", Title: "Song 5 - Armaan Malik", Artist: "T-Series"},
		{ID: "t6", Title: "Song 6 - Darshan Raval", Artist: "Indie Music"},
	}
	for _, tr := range tracks {
		recordPlayedLocked(st, tr)
	}
	if len(st.RecentArtists) > maxRecentArtists {
		t.Fatalf("expected compact RecentArtists cooldown <= %d, got %d (%v)", maxRecentArtists, len(st.RecentArtists), st.RecentArtists)
	}
	avoid := recentArtistSet(st)
	if _, stillBlocked := avoid["arijit singh"]; stillBlocked {
		t.Fatalf("expected earlier singer to roll off cooldown cleanly after several different artists: %v", avoid)
	}

	// Setup session vibe + AutoplayPool + preloaded PreparedAutoplay/Next.
	st.SessionVibe = &music.VibeProfile{Genre: "bollywood", Mood: "romantic", Version: "original", Energy: 2, Confidence: 0.9}
	st.Current = &QueuedTrack{
		Track:      &music.Track{ID: "curAuto01", Title: "BadTrack (Official) | BadSinger", Artist: "T-Series"},
		IsAutoplay: true,
	}
	st.AutoplayPool = []music.Track{
		{ID: "poolBadArtist", Title: "Another Song | BadSinger", Artist: "T-Series", DurationSec: 220},
		{ID: "poolPhonkConflict", Title: "Murder Drift Phonk", Artist: "Kordhell", DurationSec: 180},
		{ID: "poolGoodHit", Title: "Hawayein (Official Video) | Pritam, Arijit Singh", Artist: "Sony Music India", DurationSec: 290},
	}
	st.PreparedAutoplayNext = &QueuedTrack{
		Track:      &music.Track{ID: "nextBadArtist", Title: "Second Bad Track | BadSinger"},
		IsAutoplay: true,
	}

	recordSkipLocked(st, st.Current)
	if st.PreparedAutoplayNext != nil {
		t.Fatal("expected PreparedAutoplayNext from skipped artist to be purged immediately")
	}

	filtered := filterPoolLocked(st, false)
	if len(filtered) != 1 || filtered[0].ID != "poolGoodHit" {
		t.Fatalf("expected filterPoolLocked to exclude skipped artist & conflicting genre, got %+v", filtered)
	}

	trimmed := trimAutoplayPool([]music.Track{{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}, {ID: "5"}}, maxAutoplayPool)
	if len(trimmed) != maxAutoplayPool {
		t.Fatalf("expected trimmed pool len %d, got %d", maxAutoplayPool, len(trimmed))
	}
}
