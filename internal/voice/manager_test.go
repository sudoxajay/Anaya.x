package voice

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/amarnathcjd/gogram/telegram"
	"github.com/annihilatorrrr/gotgcall"

	"anayamusic/internal/config"
)

type fakeRTCClient struct {
	mu           sync.Mutex
	connected    map[int64]bool
	createCalls  []int64
	connectCalls []int64
	stopCalls    []int64
	sources      []gotgcall.Source
	sourceTracks []gotgcall.Track
	stateByChat  map[int64]gotgcall.MediaState
	setSourceErr func(chatID int64, src gotgcall.Source) error
}

func newFakeRTCClient() *fakeRTCClient {
	return &fakeRTCClient{
		connected:   make(map[int64]bool),
		stateByChat: make(map[int64]gotgcall.MediaState),
	}
}

func (f *fakeRTCClient) CreateCall(chatID int64) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls = append(f.createCalls, chatID)
	return `{"ufrag":"u","pwd":"p","ssrc":123}`, nil
}

func (f *fakeRTCClient) Connect(chatID int64, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connectCalls = append(f.connectCalls, chatID)
	f.connected[chatID] = true
	return nil
}

func (f *fakeRTCClient) SetStreamSources(chatID int64, src gotgcall.Source) error {
	f.mu.Lock()
	errFn := f.setSourceErr
	f.mu.Unlock()
	if errFn != nil {
		if err := errFn(chatID, src); err != nil {
			return err
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.sources = append(f.sources, src)
	tracks := src.Tracks()
	f.sourceTracks = append(f.sourceTracks, tracks)
	st := f.stateByChat[chatID]
	st.VideoStopped = !tracks.Has(gotgcall.TrackVideo)
	f.stateByChat[chatID] = st
	return nil
}

func (f *fakeRTCClient) Pause(chatID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.stateByChat[chatID]
	st.Paused = true
	st.PresentationPaused = true
	f.stateByChat[chatID] = st
	return true, nil
}

func (f *fakeRTCClient) Resume(chatID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.stateByChat[chatID]
	st.Paused = false
	st.PresentationPaused = false
	f.stateByChat[chatID] = st
	return true, nil
}

func (f *fakeRTCClient) SeekBy(int64, int64) error  { return nil }
func (f *fakeRTCClient) Time(int64) (uint64, error) { return 0, nil }

func (f *fakeRTCClient) GetState(chatID int64) (gotgcall.MediaState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.connected[chatID] {
		return gotgcall.MediaState{}, gotgcall.ErrConnectionNotFound
	}
	return f.stateByChat[chatID], nil
}

func (f *fakeRTCClient) Stop(chatID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalls = append(f.stopCalls, chatID)
	delete(f.connected, chatID)
	delete(f.stateByChat, chatID)
	return nil
}

func (f *fakeRTCClient) Close() error { return nil }

type fakeCallSignaler struct {
	mu          sync.Mutex
	joins       []*telegram.PhoneJoinGroupCallParams
	edits       []*editGroupCallParticipantReq
	leaves      []telegram.InputGroupCall
	editErr     error
	resolveCall telegram.InputGroupCall
}

func newFakeCallSignaler() *fakeCallSignaler {
	return &fakeCallSignaler{
		resolveCall: &telegram.InputGroupCallObj{ID: 42, AccessHash: 99},
	}
}

func (s *fakeCallSignaler) GetMe() (*telegram.UserObj, error) {
	return &telegram.UserObj{ID: 1001, AccessHash: 2002}, nil
}

func (s *fakeCallSignaler) ResolveOrCreateCall(int64, bool) (telegram.InputGroupCall, error) {
	return s.resolveCall, nil
}

func (s *fakeCallSignaler) JoinGroupCall(params *telegram.PhoneJoinGroupCallParams) (telegram.Updates, error) {
	s.mu.Lock()
	s.joins = append(s.joins, params)
	s.mu.Unlock()
	return &telegram.UpdatesObj{
		Updates: []telegram.Update{
			&telegram.UpdateGroupCallConnection{
				Params: &telegram.DataJson{Data: `{"transport":{"ufrag":"ru","pwd":"rp"}}`},
			},
		},
	}, nil
}

func (s *fakeCallSignaler) EditGroupCallParticipant(_ context.Context, req *editGroupCallParticipantReq) error {
	s.mu.Lock()
	err := s.editErr
	if err == nil {
		s.edits = append(s.edits, req)
	}
	s.mu.Unlock()
	return err
}

func (s *fakeCallSignaler) LeaveGroupCall(call telegram.InputGroupCall) error {
	s.mu.Lock()
	s.leaves = append(s.leaves, call)
	s.mu.Unlock()
	return nil
}

func newTestVoiceManager(rtc rtcCallClient, sig callSignaler) *Manager {
	return &Manager{
		cfg:         &config.Config{},
		logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		sig:         sig,
		call:        rtc,
		active:      make(map[int64]telegram.InputGroupCall),
		mediaState:  make(map[int64]participantMediaState),
		suppressEnd: make(map[int64]int),
		ready:       true,
		meID:        1001,
		meUser:      "anaya_assistant",
	}
}

func TestPlayAudioJoinsWithVideoStoppedAndNoExtraEditRPC(t *testing.T) {
	rtc := newFakeRTCClient()
	sig := newFakeCallSignaler()
	mgr := newTestVoiceManager(rtc, sig)

	const chatID = int64(-100123456)
	if err := mgr.Play(context.Background(), chatID, "downloads/song1.mp3", false, 1.0); err != nil {
		t.Fatalf("Play audio failed: %v", err)
	}

	if len(sig.joins) != 1 {
		t.Fatalf("expected 1 JoinGroupCall call, got %d", len(sig.joins))
	}
	if !sig.joins[0].VideoStopped {
		t.Fatalf("expected /play JoinGroupCall to set VideoStopped=true, got false")
	}
	if len(rtc.sourceTracks) != 1 || rtc.sourceTracks[0] != gotgcall.TrackAudio {
		t.Fatalf("expected audio-only source track, got %v", rtc.sourceTracks)
	}
	if len(sig.edits) != 0 {
		t.Fatalf("expected 0 EditGroupCallParticipant calls on fresh audio join, got %d", len(sig.edits))
	}

	// Second audio-only /play on same active VC must neither re-join nor send redundant participant edits.
	if err := mgr.Play(context.Background(), chatID, "downloads/song2.mp3", false, 1.0); err != nil {
		t.Fatalf("second Play audio failed: %v", err)
	}
	if len(sig.joins) != 1 {
		t.Fatalf("expected no rejoin on second /play, got %d joins", len(sig.joins))
	}
	if len(sig.edits) != 0 {
		t.Fatalf("expected 0 participant edits for audio -> audio switch, got %d", len(sig.edits))
	}
}

func TestSwitchBetweenVPlayAndPlaySyncsVideoStoppedOnly(t *testing.T) {
	rtc := newFakeRTCClient()
	sig := newFakeCallSignaler()
	mgr := newTestVoiceManager(rtc, sig)

	const chatID = int64(-100654321)

	// 1. Fresh /vplay joins with VideoStopped=false.
	if err := mgr.Play(context.Background(), chatID, "downloads/vid1.mp4", true, 1.0); err != nil {
		t.Fatalf("Play video failed: %v", err)
	}
	if len(sig.joins) != 1 || sig.joins[0].VideoStopped {
		t.Fatalf("expected /vplay JoinGroupCall with VideoStopped=false, got %+v", sig.joins)
	}
	if len(sig.edits) != 0 {
		t.Fatalf("expected 0 edits on fresh /vplay join, got %d", len(sig.edits))
	}

	// 2. Switching to /play must turn video off via EditGroupCallParticipant without touching Volume/RaiseHand/Muted.
	if err := mgr.Play(context.Background(), chatID, "downloads/song.mp3", false, 1.0); err != nil {
		t.Fatalf("Play audio after video failed: %v", err)
	}
	if len(sig.edits) != 1 {
		t.Fatalf("expected 1 participant edit on vplay -> play switch, got %d", len(sig.edits))
	}
	editOff := sig.edits[0]
	if editOff.VideoStopped == nil || !*editOff.VideoStopped {
		t.Fatalf("expected VideoStopped=true on vplay -> play switch, got %v", editOff.VideoStopped)
	}
	if editOff.Muted != nil || editOff.Volume != nil || editOff.RaiseHand != nil {
		t.Fatalf("unexpected Muted/Volume/RaiseHand mutation on vplay -> play: %+v", editOff)
	}
	if _, ok := editOff.Participant.(*telegram.InputPeerSelf); !ok {
		t.Fatalf("expected InputPeerSelf participant, got %T", editOff.Participant)
	}

	// 3. Switching back to /vplay must re-enable video.
	if err := mgr.Play(context.Background(), chatID, "downloads/vid2.mp4", true, 1.0); err != nil {
		t.Fatalf("Play video after audio failed: %v", err)
	}
	if len(sig.edits) != 2 {
		t.Fatalf("expected 2 participant edits after play -> vplay switch, got %d", len(sig.edits))
	}
	editOn := sig.edits[1]
	if editOn.VideoStopped == nil || *editOn.VideoStopped {
		t.Fatalf("expected VideoStopped=false on play -> vplay switch, got %v", editOn.VideoStopped)
	}
	if editOn.VideoPaused == nil || *editOn.VideoPaused {
		t.Fatalf("expected VideoPaused=false when resuming video stream, got %v", editOn.VideoPaused)
	}
	if editOn.PresentationPaused == nil || *editOn.PresentationPaused {
		t.Fatalf("expected PresentationPaused=false when resuming video stream, got %v", editOn.PresentationPaused)
	}
	if editOn.Muted != nil || editOn.Volume != nil || editOn.RaiseHand != nil {
		t.Fatalf("unexpected Muted/Volume/RaiseHand mutation on play -> vplay: %+v", editOn)
	}
}

func TestVPlayFallbackToAudioSyncsVideoStopped(t *testing.T) {
	rtc := newFakeRTCClient()
	rtc.setSourceErr = func(_ int64, src gotgcall.Source) error {
		if src.Tracks().Has(gotgcall.TrackVideo) {
			return errors.New("container has no video stream")
		}
		return nil
	}
	sig := newFakeCallSignaler()
	mgr := newTestVoiceManager(rtc, sig)

	const chatID = int64(-100998877)
	if err := mgr.Play(context.Background(), chatID, "downloads/audio_only.mp4", true, 1.0); err != nil {
		t.Fatalf("Play with video fallback failed: %v", err)
	}

	if len(sig.joins) != 1 || sig.joins[0].VideoStopped {
		t.Fatalf("expected initial join attempt with VideoStopped=false, got %+v", sig.joins)
	}
	if len(sig.edits) != 1 || sig.edits[0].VideoStopped == nil || !*sig.edits[0].VideoStopped {
		t.Fatalf("expected audio fallback to set VideoStopped=true, got edits=%+v", sig.edits)
	}
}

func TestOnUpgradeSyncsVideoPauseOnlyWhenVideoActive(t *testing.T) {
	rtc := newFakeRTCClient()
	sig := newFakeCallSignaler()
	mgr := newTestVoiceManager(rtc, sig)

	const chatID = int64(-100445566)

	// Audio-only call: Pause/Resume upgrade must NOT send VideoStopped=false or unnecessary pause RPCs.
	if err := mgr.Play(context.Background(), chatID, "downloads/song.mp3", false, 1.0); err != nil {
		t.Fatalf("Play audio failed: %v", err)
	}
	_, _ = rtc.Pause(chatID)
	mgr.handleMediaUpgrade(chatID, gotgcall.MediaState{Paused: true, VideoStopped: true, PresentationPaused: true})
	if len(sig.edits) != 0 {
		t.Fatalf("expected 0 edits when pausing audio-only call, got %+v", sig.edits)
	}

	// Switch to video, then pause -> must sync VideoPaused=true, VideoStopped stays unchanged (nil).
	_, _ = rtc.Resume(chatID)
	if err := mgr.Play(context.Background(), chatID, "downloads/vid.mp4", true, 1.0); err != nil {
		t.Fatalf("Play video failed: %v", err)
	}
	beforePause := len(sig.edits)
	_, _ = rtc.Pause(chatID)
	mgr.handleMediaUpgrade(chatID, gotgcall.MediaState{Paused: true, VideoStopped: false, PresentationPaused: true})
	if len(sig.edits) != beforePause+1 {
		t.Fatalf("expected 1 edit on video pause, got %d", len(sig.edits)-beforePause)
	}
	pauseEdit := sig.edits[beforePause]
	if pauseEdit.VideoPaused == nil || !*pauseEdit.VideoPaused {
		t.Fatalf("expected VideoPaused=true on video pause, got %v", pauseEdit.VideoPaused)
	}
	if pauseEdit.PresentationPaused == nil || !*pauseEdit.PresentationPaused {
		t.Fatalf("expected PresentationPaused=true on video pause, got %v", pauseEdit.PresentationPaused)
	}
	if pauseEdit.VideoStopped != nil || pauseEdit.Muted != nil || pauseEdit.Volume != nil {
		t.Fatalf("expected only pause flags on video pause, got %+v", pauseEdit)
	}
}

func TestEditGroupCallParticipantReqMatchesTLSchema(t *testing.T) {
	var req editGroupCallParticipantReq
	if req.CRC() != 0xa5273abf {
		t.Fatalf("unexpected CRC: 0x%x", req.CRC())
	}
	if req.FlagIndex() != 0 {
		t.Fatalf("unexpected FlagIndex: %d", req.FlagIndex())
	}

	rt := reflect.TypeOf(req)
	expected := []struct {
		name string
		tag  string
	}{
		{"Call", ""},
		{"Participant", ""},
		{"Muted", "flag:0"},
		{"Volume", "flag:1"},
		{"RaiseHand", "flag:2"},
		{"VideoStopped", "flag:3"},
		{"VideoPaused", "flag:4"},
		{"PresentationPaused", "flag:5"},
	}
	if rt.NumField() != len(expected) {
		t.Fatalf("expected %d fields, got %d", len(expected), rt.NumField())
	}
	for i, exp := range expected {
		f := rt.Field(i)
		if f.Name != exp.name {
			t.Fatalf("field %d: expected %s, got %s", i, exp.name, f.Name)
		}
		gotTag := f.Tag.Get("tl")
		if gotTag != exp.tag || strings.Contains(gotTag, "explicit") {
			t.Fatalf("field %s: expected tl=%q without explicit, got %q", f.Name, exp.tag, gotTag)
		}
	}
}

func TestErrFileSkipsPointlessLeaveAndRejoin(t *testing.T) {
	rtc := newFakeRTCClient()
	rtc.setSourceErr = func(int64, gotgcall.Source) error {
		return gotgcall.ErrFile
	}
	sig := newFakeCallSignaler()
	mgr := newTestVoiceManager(rtc, sig)

	err := mgr.Play(context.Background(), -100777888, "downloads/bad.mp3", false, 1.0)
	if !errors.Is(err, gotgcall.ErrFile) {
		t.Fatalf("expected gotgcall.ErrFile, got %v", err)
	}
	if len(sig.leaves) != 0 {
		t.Fatalf("expected 0 LeaveGroupCall calls on ErrFile (no pointless VC leave/rejoin), got %d", len(sig.leaves))
	}
	if len(sig.joins) != 1 {
		t.Fatalf("expected single JoinGroupCall attempt without rejoin retry, got %d", len(sig.joins))
	}
}

func TestBuildSourceTracksAndDoubleQuotePathHandling(t *testing.T) {
	if got := shellQuote(`/tmp/song "mix" 'v1'.mp3`); got != `"/tmp/song \"mix\" 'v1'.mp3"` {
		t.Fatalf("unexpected double-quoted ffmpeg argument: %s", got)
	}

	aud := buildSource("downloads/my song.mp3", false, 1.0)
	if aud.Tracks() != gotgcall.TrackAudio {
		t.Fatalf("expected TrackAudio for audio buildSource, got %v", aud.Tracks())
	}

	vid := buildSource("downloads/my video.mp4", true, 1.0)
	if vid.Tracks() != (gotgcall.TrackAudio | gotgcall.TrackVideo) {
		t.Fatalf("expected TrackAudio|TrackVideo for video buildSource, got %v", vid.Tracks())
	}

	vidSpd := buildSource("downloads/my video.mp4", true, 1.25)
	if vidSpd.Tracks() != (gotgcall.TrackAudio | gotgcall.TrackVideo) {
		t.Fatalf("expected TrackAudio|TrackVideo for speed video buildSource, got %v", vidSpd.Tracks())
	}
}
