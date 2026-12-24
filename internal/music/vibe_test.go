package music

import (
	"strings"
	"testing"
)

func TestClassifyVibeAndScore(t *testing.T) {
	seed := ClassifyVibe(Track{Title: "Kesariya (Official Video) | Arijit Singh", Artist: "T-Series"})
	if seed.Genre != "bollywood" || seed.Mood != "romantic" {
		t.Fatalf("unexpected seed profile: %+v", seed)
	}
	romantic := ClassifyVibe(Track{Title: "Tum Hi Ho - Love Song", Artist: "Atif Aslam"})
	phonk := ClassifyVibe(Track{Title: "Murder In My Mind Drift Phonk"})
	if VibeScore(seed, romantic) <= VibeScore(seed, phonk) {
		t.Fatalf("romantic bollywood must outscore phonk: %d vs %d", VibeScore(seed, romantic), VibeScore(seed, phonk))
	}
	if VibeScore(seed, phonk) >= 0 {
		t.Fatalf("conflicting genre must be negative, got %d", VibeScore(seed, phonk))
	}
}

func TestVibeQueriesAreGenericAndNotSeedSong(t *testing.T) {
	q := VibeQueries(VibeProfile{Genre: "bollywood", Mood: "sad", Version: "original"})
	if len(q) == 0 {
		t.Fatal("expected vibe queries")
	}
	if len(VibeQueries(VibeProfile{})) != 0 {
		t.Fatal("unknown vibe should produce no generic queries")
	}
}

func TestSlowedReverbVsSpedUpAndSessionAggregation(t *testing.T) {
	slowed := ClassifyVibe(Track{Title: "Apna Bana Le (Slowed + Reverb) Arijit Singh"})
	if slowed.Version != "slowed_reverb" {
		t.Fatalf("expected slowed_reverb version, got %q", slowed.Version)
	}
	if slowed.Genre != "bollywood" || slowed.Confidence < 0.65 {
		t.Fatalf("expected bollywood high confidence profile, got %+v", slowed)
	}

	sped := ClassifyVibe(Track{Title: "Trending Hindi Hit (Sped Up / Nightcore)"})
	slowMatch := ClassifyVibe(Track{Title: "Shayad (Slowed & Reverb) Arijit Singh"})
	if VibeScore(slowed, slowMatch) <= 0 {
		t.Fatalf("expected positive score for slowed_reverb match, got %d", VibeScore(slowed, slowMatch))
	}
	if VibeScore(slowed, sped) >= 0 {
		t.Fatalf("expected negative conflict between slowed_reverb and spedup, got %d", VibeScore(slowed, sped))
	}

	// Anchoring with lastManual retains genre and slowed_reverb even after generic/unknown tracks.
	agg := ComputeWeightedSessionVibe(
		[]VibeProfile{
			slowed,
			{Genre: "", Mood: "chill", Version: "original", Energy: 2, Confidence: 0.4},
		},
		&slowed,
	)
	if agg.Genre != "bollywood" || agg.Version != "slowed_reverb" {
		t.Fatalf("expected session vibe anchored to bollywood/slowed_reverb, got %+v", agg)
	}
}

func TestFailedTrackTTLExclusion(t *testing.T) {
	const id = "failed_test_id_123"
	if IsTrackFailedRecently(id) {
		t.Fatalf("unexpected failed state before marking")
	}
	MarkTrackFailed(id)
	if !IsTrackFailedRecently(id) {
		t.Fatalf("expected track to be marked failed within 10m TTL")
	}
	if !shouldRejectCandidate(Track{ID: id, Title: "Any Song"}, VibeProfile{}, false) {
		t.Fatalf("expected shouldRejectCandidate to reject recently failed track ID")
	}
}

func TestWordBoundaryVibePeerQueriesAndQualityScore(t *testing.T) {
	// Word boundary check: "Looking", "Average", "Making" must not match "king" or "rage".
	falsePos := ClassifyVibe(Track{Title: "Looking Good Average Day Making Sense"})
	if falsePos.Genre != "" || falsePos.Mood != "" {
		t.Fatalf("unexpected false-positive classification on substrings: %+v", falsePos)
	}

	// Normal studio VibeQueries must avoid playlist/jukebox spam keywords.
	for _, lane := range []VibeProfile{
		{Genre: "bollywood", Mood: "romantic", Version: "original"},
		{Genre: "punjabi", Mood: "chill", Version: "original"},
		{Genre: "pop", Mood: "", Version: "original"},
	} {
		for _, q := range VibeQueries(lane) {
			if strings.Contains(strings.ToLower(q), "playlist") {
				t.Fatalf("studio VibeQuery should not contain playlist spam keyword: %q", q)
			}
		}
	}

	// PeerArtistQueries must exclude the seed singer and explicit avoided singers.
	seed := Track{Title: "Kesariya - Arijit Singh", Artist: "T-Series"}
	seedVibe := VibeProfile{Genre: "bollywood", Mood: "romantic", Version: "original", Energy: 2}
	peers := PeerArtistQueries(seed, seedVibe, map[string]struct{}{"atif aslam": {}})
	if len(peers) == 0 {
		t.Fatal("expected peer artist queries")
	}
	for _, q := range peers {
		low := strings.ToLower(q)
		if strings.Contains(low, "arijit singh") || strings.Contains(low, "atif aslam") {
			t.Fatalf("peer query leaked seed or avoided singer: %q", q)
		}
	}

	official := Track{Title: "Apna Bana Le (Official Video)", Artist: "Zee Music Company", DurationSec: 261}
	spam := Track{Title: "Apna Bana Le #viral Whatsapp Status", Artist: "Random Edits", DurationSec: 70}
	if candidateQualityScore(seed, official, seedVibe) <= candidateQualityScore(seed, spam, seedVibe) {
		t.Fatalf("expected official label song to vastly outscore spam clip")
	}
}

func TestVibeQueriesAndRegionalGenresAreFocused(t *testing.T) {
	for genre, title := range map[string]string{
		"bhojpuri": "New Bhojpuri Hit | Khesari Lal Yadav",
		"marathi":  "Zingaat Marathi Song | Ajay Atul",
		"gujarati": "Khalasi Gujarati Song | Aditya Gadhvi",
		"bengali":  "Amake Amar Moto Thakte Dao | Anupam Roy",
	} {
		p := ClassifyVibe(Track{Title: title})
		if p.Genre != genre {
			t.Fatalf("ClassifyVibe(%q) genre = %q, want %q", title, p.Genre, genre)
		}
		if len(VibeQueries(p)) == 0 {
			t.Fatalf("expected VibeQueries for genre %q", genre)
		}
	}

	// PeerArtistQueries must list one artist per query (never pair two artists together).
	seed := Track{Title: "Kesariya - Arijit Singh", Artist: "T-Series"}
	seedVibe := VibeProfile{Genre: "bollywood", Mood: "romantic", Version: "original"}
	for _, q := range PeerArtistQueries(seed, seedVibe, nil) {
		matches := 0
		low := strings.ToLower(q)
		for _, name := range peerArtistsByLane["bollywood:romantic"] {
			if strings.Contains(low, strings.ToLower(name)) {
				matches++
			}
		}
		if matches != 1 {
			t.Fatalf("expected exactly 1 peer artist per query, got %d in %q", matches, q)
		}
	}
}
