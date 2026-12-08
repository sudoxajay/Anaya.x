package music

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestExtractYouTubeID(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"dQw4w9WgXcQ", "dQw4w9WgXcQ"},
		{"https://www.youtube.com/watch?v=Zi_XLOBDo_Y&t=10", "Zi_XLOBDo_Y"},
		{"https://youtu.be/Zi_XLOBDo_Y?si=abc", "Zi_XLOBDo_Y"},
		{"https://youtube.com/shorts/Zi_XLOBDo_Y", "Zi_XLOBDo_Y"},
		{"https://youtu.be", ""},
		{"kesariya song", ""},
	}
	for _, tc := range cases {
		if got := ExtractYouTubeID(tc.in); got != tc.want {
			t.Errorf("ExtractYouTubeID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAnayaAPIBackupFailoverSearchStreamAndLyrics(t *testing.T) {
	var primarySearchHits atomic.Int32
	var backupSearchHits atomic.Int32
	var backupStreamHits atomic.Int32

	anayaPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/health":
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/api/search":
			primarySearchHits.Add(1)
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`<!DOCTYPE html><html><head><title>Application Error</title></head><body><script>cf()</script></body></html>`))
		case strings.HasPrefix(r.URL.Path, "/stream/") || strings.HasPrefix(r.URL.Path, "/api/musicbot/play/") || r.URL.Path == "/download":
			http.Error(w, "primary busy", http.StatusServiceUnavailable)
		case r.URL.Path == "/lyrics":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":  "Billie Jean",
				"artist": "Michael Jackson",
				"lyrics": "She was more like a beauty queen...",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer anayaPrimary.Close()

	anayaBackup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/search" && r.URL.Query().Get("api_key") == "anayaapi_test":
			backupSearchHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"id":       "Zi_XLOBDo_Y",
						"title":    "Billie Jean",
						"artist":   "Michael Jackson",
						"duration": "4:54",
					},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/stream/") && r.URL.Query().Get("type") == "audio" && r.URL.Query().Get("api_key") == "anayaapi_test":
			backupStreamHits.Add(1)
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(make([]byte, 4096))
		default:
			http.NotFound(w, r)
		}
	}))
	defer anayaBackup.Close()

	tmpDir := t.TempDir()
	cache := NewCache(5 * time.Minute)
	client := NewAnayaClient(anayaPrimary.URL, anayaBackup.URL, "anayaapi_test", 3*time.Second, 5*time.Second)
	svc := NewService(client, cache, tmpDir, 2, slog.Default())

	ctx := context.Background()
	if ok, err := svc.HealthCheck(ctx); !ok || err != nil {
		t.Fatalf("expected HealthCheck OK, got ok=%v err=%v", ok, err)
	}
	tracks, err := svc.ResolveQuery(ctx, "Billie Jean", false)
	if err != nil {
		t.Fatalf("ResolveQuery backup failover failed: %v", err)
	}
	if primarySearchHits.Load() != 1 || backupSearchHits.Load() != 1 {
		t.Fatalf("expected primary+backup search hits (1, 1), got (%d, %d)", primarySearchHits.Load(), backupSearchHits.Load())
	}
	if len(tracks) != 1 || tracks[0].ID != "Zi_XLOBDo_Y" || tracks[0].Source != "anaya" {
		t.Fatalf("unexpected resolved tracks: %+v", tracks)
	}

	path, src, err := svc.DownloadTrack(ctx, &tracks[0], false)
	if err != nil {
		t.Fatalf("DownloadTrack backup failover failed: %v", err)
	}
	if src != "anaya" {
		t.Fatalf("expected source anaya, got %q", src)
	}
	if backupStreamHits.Load() != 1 {
		t.Fatalf("expected failover to ANAYA backup stream, got %d hits", backupStreamHits.Load())
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("downloaded file missing: %v", err)
	}

	lyr, err := svc.Lyrics(ctx, "Billie Jean", "", "")
	if err != nil || !strings.Contains(lyr.Lyrics, "beauty queen") {
		t.Fatalf("expected lyrics from ANAYA API, got %+v, err=%v", lyr, err)
	}
}

func TestAnayaAPIInfoAndPlatformExtract(t *testing.T) {
	var extractMediaHits atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/info/dQw4w9WgXcQ" && r.URL.Query().Get("api_key") == "anayaapi_k":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           "dQw4w9WgXcQ",
				"vidid":        "dQw4w9WgXcQ",
				"title":        "Never Gonna Give You Up",
				"artist":       "Rick Astley",
				"duration_sec": 213,
				"duration":     "3:33",
			})
		case r.URL.Path == "/api/platform/extract" && r.URL.Query().Get("api_key") == "anayaapi_k":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success":      true,
				"platform":     "instagram",
				"id":           "igReel01",
				"title":        "Cool Reel Audio",
				"duration":     45,
				"media_type":   "audio",
				"download_url": "/api/platform/media/tok123",
			})
		case r.URL.Path == "/api/platform/media/tok123" && r.URL.Query().Get("api_key") == "anayaapi_k":
			extractMediaHits.Add(1)
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(make([]byte, 4096))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	svc := NewService(
		NewAnayaClient(srvURL, "", "anayaapi_k", 3*time.Second, 5*time.Second),
		NewCache(5*time.Minute),
		t.TempDir(),
		4,
		slog.Default(),
	)

	tracks, err := svc.ResolveQuery(context.Background(), "https://www.youtube.com/watch?v=dQw4w9WgXcQ", false)
	if err != nil || len(tracks) != 1 || tracks[0].ID != "dQw4w9WgXcQ" || tracks[0].Source != "anaya" {
		t.Fatalf("expected YouTube info resolution, got tracks=%+v err=%v", tracks, err)
	}

	extTracks, err := svc.ResolveQuery(context.Background(), "https://www.instagram.com/reel/abc123/", false)
	if err != nil || len(extTracks) != 1 || extTracks[0].Platform != "instagram" {
		t.Fatalf("expected platform extract resolution, got tracks=%+v err=%v", extTracks, err)
	}
	if !strings.HasPrefix(extTracks[0].DirectURL, srvURL+"/api/platform/media/tok123") || !strings.Contains(extTracks[0].DirectURL, "api_key=anayaapi_k") {
		t.Fatalf("expected resolved relative platform download URL with api_key, got %q", extTracks[0].DirectURL)
	}
	_, src, err := svc.DownloadTrack(context.Background(), &extTracks[0], false)
	if err != nil || src != "anaya" || extractMediaHits.Load() != 1 {
		t.Fatalf("expected extracted media download via DirectURL, got src=%q hits=%d err=%v", src, extractMediaHits.Load(), err)
	}
}

func TestAnayaAPIRejectsEmptyConfigCleanly(t *testing.T) {
	svc := NewService(
		NewAnayaClient("", "", "", 2*time.Second, 2*time.Second),
		NewCache(time.Minute),
		t.TempDir(),
		2,
		slog.Default(),
	)
	if _, err := svc.ResolveQuery(context.Background(), "kesariya", false); err == nil {
		t.Fatal("expected error when ANAYA_API_BASE/KEY is unconfigured")
	}
	if ok, err := svc.HealthCheck(context.Background()); ok || err == nil {
		t.Fatalf("expected HealthCheck false + error when unconfigured, got ok=%v err=%v", ok, err)
	}
}

func TestHTML503ErrorIsSummarizedCleanly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><head><title>Application Error</title></head><body><script>alert(1)</script></body></html>`))
	}))
	defer srv.Close()

	svc := NewService(
		NewAnayaClient(srv.URL, "", "akey", 3*time.Second, 5*time.Second),
		NewCache(5*time.Minute),
		t.TempDir(),
		2,
		slog.Default(),
	)
	_, err := svc.ResolveQuery(context.Background(), "kesariya", false)
	if err == nil {
		t.Fatal("expected error for 503 HTML response")
	}
	if strings.Contains(strings.ToLower(err.Error()), "<html") || strings.Contains(strings.ToLower(err.Error()), "<script") {
		t.Fatalf("expected clean summarized error without raw HTML, got: %v", err)
	}
	if !strings.Contains(err.Error(), "503") || !strings.Contains(err.Error(), "Application Error") {
		t.Fatalf("expected status 503 and title in error, got: %v", err)
	}
}

func TestFindRelatedTrackFiltersDuplicatesAndPicksSimilarSong(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/playlist":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"videos": []map[string]any{
					{
						"vidid":        "seed1234567",
						"title":        "Kesariya (Official Video)",
						"duration_min": "4:28",
						"duration_sec": 268,
					},
					{
						"vidid":        "dupReupload",
						"title":        "Kesariya [Lyrics]",
						"duration_min": "4:28",
						"duration_sec": 268,
					},
					{
						"vidid":        "playedPrev1",
						"title":        "Raataan Lambiyan",
						"duration_min": "3:50",
						"duration_sec": 230,
					},
					{
						"vidid":        "similarNext",
						"title":        "Apna Bana Le",
						"duration_min": "4:21",
						"duration_sec": 261,
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(
		NewAnayaClient(srv.URL, "", "akey", 3*time.Second, 5*time.Second),
		NewCache(5*time.Minute),
		t.TempDir(),
		2,
		slog.Default(),
	)

	seed := &Track{
		ID:          "seed1234567",
		Title:       "Kesariya (Official Video)",
		Artist:      "Arijit Singh",
		DurationSec: 268,
	}
	excludeIDs := map[string]struct{}{"playedPrev1": {}}
	excludeTitles := map[string]struct{}{NormalizeTitle("Raataan Lambiyan"): {}}

	got, err := svc.FindRelatedTrack(context.Background(), seed, excludeIDs, excludeTitles)
	if err != nil {
		t.Fatalf("FindRelatedTrack failed: %v", err)
	}
	if got.ID != "similarNext" {
		t.Fatalf("expected similarNext (filtering seed, duplicate-title reupload, and played history), got %+v", got)
	}
}

func TestFindRelatedTrackPrefersDifferentSinger(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/playlist" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"videos": []map[string]any{
				{"vidid": "sameSinger1", "title": "Arijit Singh - Tum Hi Ho", "duration_min": "4:22", "duration_sec": 262},
				{"vidid": "recentSing1", "title": "Jubin Nautiyal - Lut Gaye", "duration_min": "4:10", "duration_sec": 250},
				{"vidid": "newSinger01", "title": "Atif Aslam - Tera Hone Laga Hoon", "duration_min": "5:00", "duration_sec": 300},
			},
		})
	}))
	defer srv.Close()

	svc := NewService(
		NewAnayaClient(srv.URL, "", "akey", 3*time.Second, 5*time.Second),
		NewCache(5*time.Minute),
		t.TempDir(),
		2,
		slog.Default(),
	)
	seed := &Track{ID: "seed1234567", Title: "Arijit Singh - Kesariya", Artist: "Arijit Singh", DurationSec: 268}
	avoid := map[string]struct{}{"jubin nautiyal": {}}

	got, err := svc.FindRelatedTrackAvoiding(context.Background(), seed, nil, nil, avoid)
	if err != nil {
		t.Fatalf("FindRelatedTrackAvoiding failed: %v", err)
	}
	if got.ID != "newSinger01" {
		t.Fatalf("expected a different singer (newSinger01), got %+v", got)
	}
}

func TestVideoDownloadUses360pAndBackupFailoverAndParallelAutoplayCandidates(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stream/vidFast1234", "/download":
			http.Error(w, "primary video busy", http.StatusBadGateway)
		case "/playlist":
			http.Error(w, "mix unavailable", http.StatusBadGateway)
		case "/api/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"id": "candAuto001", "title": "Singer A - Vibe Song 1", "duration": "3:15"},
					{"id": "candAuto002", "title": "Singer B - Vibe Song 2", "duration": "3:45"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer primary.Close()

	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stream/vidFast1234":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(make([]byte, 4096))
		default:
			http.NotFound(w, r)
		}
	}))
	defer backup.Close()

	client := NewAnayaClient(primary.URL, backup.URL, "akey", 3*time.Second, 5*time.Second)
	if dlURL := client.StreamURL(primary.URL, "vidFast1234", true, ""); !strings.Contains(dlURL, "quality=360") {
		t.Fatalf("expected 360p quality on ANAYA video stream URL for speed, got %q", dlURL)
	}
	if dlURL := client.DownloadURL(primary.URL, "vidFast1234", true); !strings.Contains(dlURL, "quality=360") {
		t.Fatalf("expected 360p quality on ANAYA video download URL for speed, got %q", dlURL)
	}

	svc := NewService(
		client,
		NewCache(5*time.Minute),
		t.TempDir(),
		2,
		slog.Default(),
	)

	path, src, err := svc.DownloadTrack(context.Background(), &Track{ID: "vidFast1234", Title: "Video Song"}, true)
	if err != nil || src != "anaya" || path == "" {
		t.Fatalf("expected fast ANAYA video backup failover, got path=%q src=%q err=%v", path, src, err)
	}

	cands, err := svc.FindRelatedCandidatesAvoiding(context.Background(), &Track{ID: "seed0000001", Title: "Other Song", Artist: "Other Singer"}, nil, nil, nil)
	if err != nil || len(cands) < 2 {
		t.Fatalf("expected multi-candidate autoplay pool from parallel search, got len=%d err=%v", len(cands), err)
	}
}

func TestArtistKeysIgnoreLabelsAndReadCredits(t *testing.T) {
	keys := ArtistKeys(Track{Artist: "T-Series", Title: "Tum Hi Ho (Official Video) | feat. Arijit Singh"})
	if len(keys) != 1 || keys[0] != "arijit singh" {
		t.Fatalf("expected only the singer, got %v", keys)
	}
}

func TestAutoplayRejectsCoversOfSameSongAndPrefersOtherSinger(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/playlist" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"videos": []map[string]any{
				{"vidid": "coverOfSeed1", "title": "Kesariya (Lofi Slowed Reverb)", "duration_sec": 200},
				{"vidid": "mashupAAA01", "title": "Bollywood Love Mashup 2025", "duration_sec": 330},
				{"vidid": "jukeboxBB01", "title": "Romantic Hits Jukebox", "duration_sec": 580},
				{"vidid": "sameSinger1", "title": "Arijit Singh - Tum Hi Ho", "duration_sec": 262},
				{"vidid": "newSinger01", "title": "Atif Aslam - Tera Hone Laga Hoon", "duration_sec": 300},
			},
		})
	}))
	defer srv.Close()

	svc := NewService(
		NewAnayaClient(srv.URL, "", "akey", 3*time.Second, 5*time.Second),
		NewCache(5*time.Minute), t.TempDir(), 2, slog.Default(),
	)
	seed := &Track{ID: "seed1234567", Title: "Kesariya", Artist: "T-Series", DurationSec: 268}
	cands, err := svc.FindRelatedCandidatesAvoiding(context.Background(), seed, nil, nil, map[string]struct{}{"arijit singh": {}})
	if err != nil || len(cands) == 0 {
		t.Fatalf("expected candidates, got %v err=%v", cands, err)
	}
	if cands[0].ID != "newSinger01" {
		t.Fatalf("expected different singer first, got %+v", cands)
	}
	for _, c := range cands {
		if c.ID == "coverOfSeed1" || c.ID == "mashupAAA01" || c.ID == "jukeboxBB01" {
			t.Fatalf("cover of the seed song must be filtered out: %+v", cands)
		}
	}
}

func TestParseDurationAndAnayaTrackDurationVariants(t *testing.T) {
	if got := ParseDuration("PT3M45S"); got != 225 {
		t.Fatalf("ParseDuration(PT3M45S) = %d, want 225", got)
	}
	if got := ParseDuration("195"); got != 195 {
		t.Fatalf("ParseDuration(195) = %d, want 195", got)
	}

	t1 := mapToAnayaTrack(map[string]any{"id": "abc12345678", "title": "Song A", "durationMs": float64(215000)})
	if t1.DurationSec != 215 || t1.DurationText != "3:35" {
		t.Fatalf("expected 215s / 3:35 from durationMs, got %ds / %q", t1.DurationSec, t1.DurationText)
	}

	t2 := mapToAnayaTrack(map[string]any{"id": "def12345678", "title": "Song B", "lengthText": map[string]any{"simpleText": "4:12"}})
	if t2.DurationSec != 252 || t2.DurationText != "4:12" {
		t.Fatalf("expected 252s / 4:12 from lengthText.simpleText, got %ds / %q", t2.DurationSec, t2.DurationText)
	}
}

func TestSongCoreKeysAvoidGenericSEOSpamAndShortsFilter(t *testing.T) {
	seed := Track{
		ID:          "seed1111111",
		Title:       "Brownie (Official Music Video) Cheema Y | Gur Sidhu | New Punjabi Song 2026",
		Artist:      "Cheema Y",
		DurationSec: 185,
	}
	cores := songCoreKeys(seed)
	if len(cores) != 1 || cores[0] != "brownie" {
		t.Fatalf("expected only core key [brownie], got %+v", cores)
	}
	if !promoShortRe.MatchString("Cheema Y Di Album Aa gyi #cheemay #gursidhu") {
		t.Fatal("expected hashtag promo clip to match promoShortRe")
	}
	if !compilationRe.MatchString("Best of Anuv Jain | Latest Nonstop 2026") {
		t.Fatal("expected nonstop compilation to match compilationRe")
	}
	if !variantRe.MatchString("Love Romantic Mashup | 8D→16D Song") {
		t.Fatal("expected 8D->16D variant to match variantRe")
	}
}

func TestDoDownloadWaiterIgnoresLeaderCancellationAndHonorsOwnContext(t *testing.T) {
	c := NewCache(time.Minute)

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	started := make(chan struct{})
	go func() {
		_, _, _ = c.DoDownload(leaderCtx, "k", func() (string, string, error) {
			close(started)
			<-leaderCtx.Done()
			return "", "", leaderCtx.Err()
		})
	}()
	<-started

	got := make(chan string, 1)
	go func() {
		p, _, err := c.DoDownload(context.Background(), "k", func() (string, string, error) {
			return "/tmp/ok.mp3", "anaya", nil
		})
		if err != nil {
			got <- "err:" + err.Error()
			return
		}
		got <- p
	}()
	time.Sleep(50 * time.Millisecond)
	cancelLeader() // leader's request ends; the waiter's own request is still alive
	select {
	case p := <-got:
		if p != "/tmp/ok.mp3" {
			t.Fatalf("waiter must retry as leader after leader cancellation, got %q", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiter hung after leader cancellation")
	}

	// A waiter whose own context ends stops waiting immediately.
	block := make(chan struct{})
	started2 := make(chan struct{})
	go func() {
		_, _, _ = c.DoDownload(context.Background(), "k2", func() (string, string, error) {
			close(started2)
			<-block
			return "p", "s", nil
		})
	}()
	<-started2
	wctx, wcancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer wcancel()
	if _, _, err := c.DoDownload(wctx, "k2", func() (string, string, error) { return "x", "y", nil }); err == nil {
		t.Fatal("waiter should return its own context error")
	}
	close(block)
}

func TestArtistKeysDropsSEOText(t *testing.T) {
	for _, k := range ArtistKeys(Track{Title: "Song | Latest Punjabi Songs 2023 | New Hits", Artist: "Zee Music Company"}) {
		t.Fatalf("unexpected singer key %q", k)
	}
}

func TestLearnedSingersFindLabelUploads(t *testing.T) {
	learned := learnSingerNames([]Track{
		{Title: "Softly (Official Video)", Artist: "Karan Aujla"},
		{Title: "Other", Artist: "T-Series"},
	})
	if _, ok := learned["karan aujla"]; !ok || len(learned) != 1 {
		t.Fatalf("learned = %v, want only karan aujla", learned)
	}
	got := mentionedNames("Tauba Tauba (Official) KARAN AUJLA | Ikky | T-Series", learned)
	if len(got) != 1 || got[0] != "karan aujla" {
		t.Fatalf("mentionedNames = %v", got)
	}
	if len(mentionedNames("Karan Aujlaa fan edit", learned)) != 0 {
		t.Fatal("partial word must not match")
	}
}

func TestDiversifySingersPutsNewSingersFirst(t *testing.T) {
	in := []Track{
		{ID: "a1", Title: "Song One", Artist: "Arijit Singh"},
		{ID: "a2", Title: "Song Two", Artist: "Arijit Singh"},
		{ID: "b1", Title: "Song Three", Artist: "Atif Aslam"},
	}
	out := diversifySingers(in, ArtistKeys)
	if out[0].ID != "a1" || out[1].ID != "b1" || out[2].ID != "a2" {
		t.Fatalf("unexpected order: %v %v %v", out[0].ID, out[1].ID, out[2].ID)
	}
}

func TestAutoplayBlocksJunkAndPrefersOfficialStudioHits(t *testing.T) {
	var seenQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/playlist":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"videos": []map[string]any{
					{"vidid": "reactJunk01", "title": "Pehle Bhi Main Reaction & Review", "channel": "ReactBro", "duration_sec": 240},
					{"vidid": "shortStat01", "title": "Whatsapp Status Romantic Hindi", "channel": "StatusHub", "duration_sec": 70},
					{"vidid": "coverLofi01", "title": "Shayad Acoustic Lofi Cover", "channel": "BedroomCover", "duration_sec": 210},
					{"vidid": "longClip001", "title": "Vishal Mishra Collection Audio", "channel": "RandomMix", "duration_sec": 720},
					{"vidid": "weakHit0001", "title": "Dil Diyan Gallan Audio", "channel": "RandomChannel99", "duration_sec": 220},
					{"vidid": "offHit00001", "title": "Pehle Bhi Main (Full Audio) | Vishal Mishra", "channel": map[string]any{"name": "T-Series"}, "duration_sec": 250},
				},
			})
		case "/api/search", "/search":
			q := r.URL.Query().Get("q")
			seenQueries = append(seenQueries, q)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"id": "offSearch01", "title": "Ve Kamleya (Official Video) | Arijit Singh", "artist": "Saregama Music", "duration": "4:08"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewService(
		NewAnayaClient(srv.URL, "", "akey", 3*time.Second, 5*time.Second),
		NewCache(5*time.Minute),
		t.TempDir(),
		2,
		slog.Default(),
	)

	seed := &Track{
		ID:          "seedOrig001",
		Title:       "Kesariya (Official Video) | Arijit Singh",
		Artist:      "Sony Music India",
		DurationSec: 268,
	}
	cands, err := svc.FindRelatedCandidatesAvoiding(context.Background(), seed, nil, nil, nil)
	if err != nil || len(cands) == 0 {
		t.Fatalf("expected studio hit candidates, got %v err=%v", cands, err)
	}
	if cands[0].ID != "offHit00001" && cands[0].ID != "offSearch01" {
		t.Fatalf("expected official studio hit to rank #1 ahead of weak/junk uploads, got %+v", cands)
	}
	for _, c := range cands {
		switch c.ID {
		case "reactJunk01", "shortStat01", "coverLofi01", "longClip001":
			t.Fatalf("junk/cover/status/long track leaked into candidates: %+v", c)
		}
	}
	for _, q := range seenQueries {
		if strings.Contains(strings.ToLower(q), "different artists") {
			t.Fatalf("legacy clickbait query should no longer be issued: %q", q)
		}
	}
}

func TestRejectsDisguisedHTMLErrorDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("<!DOCTYPE html><html><head><title>Upstream Blocked</title></head><body>" + strings.Repeat("x", 1500) + "</body></html>"))
	}))
	defer srv.Close()

	svc := NewService(
		NewAnayaClient(srv.URL, "", "akey", 3*time.Second, 5*time.Second),
		NewCache(5*time.Minute),
		t.TempDir(),
		2,
		slog.Default(),
	)
	_, _, err := svc.DownloadTrack(context.Background(), &Track{ID: "badHtml0001", Title: "Bad"}, false)
	if err == nil || !strings.Contains(err.Error(), "Upstream Blocked") {
		t.Fatalf("expected disguised HTML body > 1024 bytes to be rejected cleanly, got err=%v", err)
	}
}

func TestIsConfigOrAuthError(t *testing.T) {
	if !IsConfigOrAuthError(errors.New("ANAYA_API_BASE or ANAYA_API_KEY is not configured")) {
		t.Fatal("expected unconfigured error to be classified as config/auth error")
	}
	if !IsConfigOrAuthError(errors.New("anaya HTTP 401: invalid or missing API key")) {
		t.Fatal("expected 401 error to be classified as config/auth error")
	}
	if !IsConfigOrAuthError(&RateLimitError{Provider: "anaya", RetryAfter: 5 * time.Second}) {
		t.Fatal("expected RateLimitError to be classified as config/auth error")
	}
	if IsConfigOrAuthError(errors.New("anaya stream HTTP 502: bad gateway")) {
		t.Fatal("502 upstream media error should remain track-level error, not auth error")
	}
}
