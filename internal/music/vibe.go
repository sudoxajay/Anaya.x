package music

import (
	"math/rand/v2"
	"sort"
	"strings"
	"unicode"
)

// VibeProfile describes the musical character of a track (genre, mood, version, energy, confidence).
type VibeProfile struct {
	Genre      string  // "", bollywood, punjabi, haryanvi, south, phonk, hiphop, edm, lofi, rock, indie, pop, devotional, classical, instrumental
	Mood       string  // "", romantic, sad, emotional, chill, dreamy, peaceful, soft, party, energetic, dark, aggressive, motivational, devotional
	Version    string  // original, slowed_reverb, slowed, spedup, remix, lofi, acoustic, live, instrumental
	Energy     int     // 1 low, 2 medium, 3 high, 4 very high
	Confidence float64 // 0.0..1.0 classification confidence
}

// Known reports whether the profile has enough genre or mood signal to guide Autoplay.
func (p VibeProfile) Known() bool {
	return p.Genre != "" || p.Mood != "" || (p.Version != "" && p.Version != "original")
}

type tagRule struct {
	tag   string
	terms []string
}

var versionRules = []tagRule{
	{tag: "slowed_reverb", terms: []string{"slowed + reverb", "slowed & reverb", "slowed and reverb", "slowed reverb", "slow+reverb", "slowed n reverb"}},
	{tag: "slowed", terms: []string{"slowed", "slow down", "slwd"}},
	{tag: "spedup", terms: []string{"sped up", "speed up", "nightcore", "8d audio", "8d"}},
	{tag: "lofi", terms: []string{"lofi", "lo-fi", "lo fi"}},
	{tag: "remix", terms: []string{"remix", "dj mix", "mashup", "bootleg", "club mix", "rework"}},
	{tag: "acoustic", terms: []string{"acoustic", "unplugged"}},
	{tag: "live", terms: []string{"live", "concert", "coke studio", "tiny desk"}},
	{tag: "instrumental", terms: []string{"instrumental", "karaoke", "type beat", "bgm", "ost"}},
}

var genreRules = []tagRule{
	{tag: "phonk", terms: []string{"phonk", "drift phonk", "brazilian phonk", "funk ostentacao", "kordhell", "dxrk", "interworld", "moondeity", "dvrst", "playaphonk", "ghostface playa"}},
	{tag: "lofi", terms: []string{"lofi", "lo-fi", "chillhop", "study beats"}},
	{tag: "devotional", terms: []string{"bhajan", "aarti", "chalisa", "mantra", "kirtan", "shabad", "gurbani", "naat", "qawwali", "bhakti", "stotra", "shiv tandav"}},
	{tag: "classical", terms: []string{"classical", "sitar", "tabla", "raga", "ghazal", "hindustani", "carnatic", "orchestra", "symphony"}},
	{tag: "punjabi", terms: []string{"punjabi", "sidhu moose wala", "moose wala", "ap dhillon", "karan aujla", "diljit dosanjh", "shubh", "ammy virk", "gippy grewal", "hardy sandhu", "harrdy sandhu", "jass manak", "guru randhawa", "b praak", "jaani", "babbu maan", "talwiinder", "cheema y", "arpit bala", "arjan dhillon", "amrinder gill", "satinder sartaj", "hustinder", "navaan sandhu", "prophec", "the prophec", "nirvair pannu", "gurinder gill", "khan bhaini", "parmish verma", "prem dhillon", "juss", "ikky", "speed records", "white hill", "desi melodies", "geet mp3"}},
	{tag: "bhojpuri", terms: []string{"bhojpuri", "khesari lal", "pawan singh", "dinesh lal yadav", "nirahua", "akansha dubey", "neelkamal singh", "ankush raja", "arvind akela", "khesari", "wave music bhojpuri"}},
	{tag: "haryanvi", terms: []string{"haryanvi", "masoom sharma", "sapna choudhary", "renuka panwar", "gulzaar chhaniwala", "kp kundu", "dhanda nyoliwala", "raju punjabi", "khasa aala chahar", "ajay hooda", "amit saini rohtakiya", "bintu pabra", "ndj film"}},
	{tag: "marathi", terms: []string{"marathi", "ajay atul", "ajay-atul", "swapnil bandodkar", "avadhoot gupte", "bela shende", "vaishali samant"}},
	{tag: "gujarati", terms: []string{"gujarati", "aditya gadhvi", "kirtidan gadhvi", "jigardan gadhavi", "geeta rabari", "kinjal dave", "darshan raval gujarati"}},
	{tag: "bengali", terms: []string{"bengali", "bangla", "anupam roy", "arijit singh bengali", "shreya ghoshal bengali", "rupan islam", "fossils band", "svf music"}},
	{tag: "south", terms: []string{"tamil", "telugu", "malayalam", "kannada", "anirudh", "yuvan", "thaman", "devi sri prasad", "ilayaraja", "sid sriram", "k.j. yesudas", "g.v. prakash", "santhosh narayanan", "kpop", "k-pop", "blackpink", "bts", "jungkook", "newjeans", "stray kids"}},
	{tag: "bollywood", terms: []string{"bollywood", "hindi", "arijit singh", "atif aslam", "shreya ghoshal", "jubin nautiyal", "kk", "sonu nigam", "armaan malik", "vishal mishra", "sachet", "parampara", "mithoon", "pritam", "a.r. rahman", "ar rahman", "kishore kumar", "mohammed rafi", "lata mangeshkar", "asha bhosle", "shaan", "sunidhi chauhan", "kailash kher", "shankar mahadevan", "sachin-jigar", "sachin jigar", "amit trivedi", "salim sulaiman", "vishal-shekhar", "javed ali", "rekha bhardwaj", "shilpa rao", "asees kaur", "palak muchhal", "faheem abdullah", "anuv jain", "prateek kuhad", "mohit chauhan", "rahat fateh ali khan", "nusrat fateh ali khan", "udit narayan", "alka yagnik", "kumar sanu", "neha kakkar", "darshan raval", "tulsi kumar", "stebin ben", "t-series", "zee music", "tips official", "tips music", "sony music india", "saregama", "yash raj", "yrf", "kesariya", "tum hi ho", "aashiqui"}},
	{tag: "hiphop", terms: []string{"hip hop", "hip-hop", "rap", "trap", "drill", "freestyle", "diss", "cypher", "eminem", "drake", "kendrick", "travis scott", "kanye", "2pac", "biggie", "divine", "raftaar", "krsna", "kr$na", "emiway", "mc stan", "seedhe maut", "talha anjum", "young stunners", "badshah", "yo yo honey singh", "honey singh", "king", "ikka", "hasan raheem", "hanumankind", "central cee", "metro boomin", "playboi carti", "j cole"}},
	{tag: "edm", terms: []string{"edm", "techno", "house music", "trance", "dubstep", "electro", "synthwave", "retrowave", "alan walker", "marshmello", "martin garrix", "avicii", "david guetta", "calvin harris", "skrillex", "chainsmokers", "kygo", "dj snake"}},
	{tag: "rock", terms: []string{"rock", "metal", "punk", "grunge", "alt rock", "guitar solo", "linkin park", "metallica", "nirvana", "green day", "ac/dc", "pink floyd", "queen", "imagine dragons"}},
	{tag: "indie", terms: []string{"indie", "singer-songwriter", "coke studio", "when chai met toast", "local train", "the local train", "tame impala", "cigarettes after sex", "arctic monkeys", "mitraz", "oaff", "aditya rikhari", "zaeden", "ritviz", "dikshant", "bayaan", "kaavish", "laufey", "maanu", "annural khalid"}},
	{tag: "instrumental", terms: []string{"instrumental", "type beat", "bgm", "soundtrack", "piano cover", "violin cover"}},
	{tag: "pop", terms: []string{"pop", "taylor swift", "the weeknd", "weeknd", "dua lipa", "billie eilish", "justin bieber", "ariana grande", "ed sheeran", "bruno mars", "coldplay", "shawn mendes", "lana del rey", "olivia rodrigo", "the neighbourhood", "chase atlantic", "post malone", "charlie puth", "harry styles", "sza", "sabrina carpenter", "benson boone", "stephen sanchez", "chappell roan"}},
}

var moodRules = []tagRule{
	{tag: "romantic", terms: []string{"romantic", "love", "pyar", "pyaar", "ishq", "mohabbat", "dil ", "kesariya", "tum hi ho", "raataan", "sanam", "humsafar", "aashiqui", "janam", "rabta", "raabta", "chahun", "zindagi", "muskurane", "valentine", "couple", "shaadi", "mehendi", "sajni", "heeriye", "apna bana le", "satranga", "chaleya", "ve kamleya", "khairiyat", "tera hone"}},
	{tag: "sad", terms: []string{"sad", "broken", "heartbreak", "tears", "dard", "bewafa", "judai", "tanha", "alone", "cry", "depress", "miss you", "hurt", "alvida", "khamosh", "adhura", "zakhmi", "rona", "yaad", "channa mereya", "bekhayali", "hamdard", "tadap", "afsos", "shayad", "agar tum saath"}},
	{tag: "emotional", terms: []string{"emotional", "feelings", "pain", "memories", "nostalgia", "soulful", "touching", "melancholy"}},
	{tag: "devotional", terms: []string{"bhajan", "aarti", "chalisa", "mantra", "kirtan", "bhakti", "mahadev", "krishna", "hanuman", "ram", "shiva", "ganesh", "mata", "waheguru", "allah", "naat", "qawwali"}},
	{tag: "motivational", terms: []string{"motivational", "motivation", "gym", "workout", "grind", "hustle", "sigma", "beast mode", "never give up", "hustler", "training"}},
	{tag: "aggressive", terms: []string{"aggressive", "rage", "murder", "kill", "slaughter", "violent", "war", "gangsta", "beast", "mafia", "kordhell", "dxrk"}},
	{tag: "dark", terms: []string{"dark", "night", "shadow", "demon", "void", "evil", "goth", "horror", "phonk", "after dark"}},
	{tag: "party", terms: []string{"party", "club", "dance", "bhangra", "dj ", "disco", "bass", "floor", "nach", "patiala", "peg", "weekend", "festival"}},
	{tag: "energetic", terms: []string{"hype", "pump", "energy", "power", "boost", "fast", "running", "cardio", "thunder", "adrenaline"}},
	{tag: "dreamy", terms: []string{"dreamy", "aesthetic", "late night", "night drive", "midnight", "cosmic", "float", "ether", "nostalgic", "vaporwave"}},
	{tag: "peaceful", terms: []string{"peaceful", "sleep", "meditation", "calm", "healing", "zen", "rain", "ambient", "nature"}},
	{tag: "soft", terms: []string{"soft", "melody", "soothing", "gentle", "sweet", "tender", "softly", "baarish", "barish"}},
	{tag: "chill", terms: []string{"chill", "vibe", "lofi", "lo-fi", "relax", "drive", "cruise", "sunset", "coffee", "study"}},
}

// ClassifyVibe derives a VibeProfile from a track's title and artist.
func ClassifyVibe(t Track) VibeProfile {
	title := strings.ToLower(t.Title)
	artist := strings.ToLower(t.Artist)
	hay := strings.TrimSpace(title + " " + artist)

	p := VibeProfile{
		Version:    "original",
		Energy:     2,
		Confidence: 0.25,
	}

	if v := firstMatch(versionRules, hay); v != "" {
		p.Version = v
		p.Confidence += 0.15
	}
	if g := firstMatch(genreRules, hay); g != "" {
		p.Genre = g
		p.Confidence += 0.40
	}
	if p.Genre == "" {
		if g := scriptGenre(t.Title + " " + t.Artist); g != "" {
			p.Genre = g
			p.Confidence += 0.30
		}
	}
	if m := firstMatch(moodRules, title); m != "" {
		p.Mood = m
		p.Confidence += 0.25
	} else if m := firstMatch(moodRules, artist); m != "" {
		p.Mood = m
		p.Confidence += 0.15
	}

	// Infer subtle default mood/version alignment when explicit cues exist.
	if p.Version == "lofi" && p.Genre == "" {
		p.Genre = "lofi"
		p.Confidence += 0.30
	}
	if p.Mood == "" {
		switch p.Genre {
		case "phonk":
			p.Mood = "dark"
		case "devotional":
			p.Mood = "devotional"
		case "lofi":
			p.Mood = "chill"
		case "edm":
			p.Mood = "energetic"
		case "classical":
			p.Mood = "peaceful"
		case "haryanvi":
			p.Mood = "energetic"
		}
		if p.Mood != "" {
			p.Confidence += 0.10
		}
	}

	if p.Confidence > 1.0 {
		p.Confidence = 1.0
	}

	// Energy calibration (1 low .. 4 very high).
	switch p.Mood {
	case "sad", "emotional", "peaceful", "chill", "soft", "dreamy", "devotional":
		p.Energy = 1
	case "party", "energetic", "motivational":
		p.Energy = 3
	case "aggressive", "dark":
		p.Energy = 3
		if p.Genre == "phonk" || p.Genre == "edm" {
			p.Energy = 4
		}
	}
	switch p.Version {
	case "slowed_reverb", "slowed", "lofi", "acoustic":
		if p.Energy > 1 {
			p.Energy--
		}
	case "spedup", "remix":
		if p.Energy < 4 {
			p.Energy++
		}
	}
	if p.Genre == "phonk" && p.Version == "original" && p.Energy < 3 {
		p.Energy = 3
	}

	return p
}

func firstMatch(rules []tagRule, hay string) string {
	padded := " " + normalizeSearchSpace(hay) + " "
	for _, r := range rules {
		for _, term := range r.terms {
			norm := normalizeSearchSpace(term)
			if norm == "" {
				continue
			}
			// Match whole token boundaries for short/medium single words to prevent substring false positives
			// (e.g. "kk", "king" inside "making", "trap" inside "strap", "rage" inside "average").
			if !strings.Contains(norm, " ") && len(norm) <= 5 {
				if strings.Contains(padded, " "+norm+" ") {
					return r.tag
				}
				continue
			}
			if strings.Contains(hay, strings.TrimSpace(term)) || strings.Contains(padded, " "+norm+" ") {
				return r.tag
			}
		}
	}
	return ""
}

func normalizeSearchSpace(s string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '&' || r == '-' {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// VibeScore rates how well cand fits the seed's vibe. Higher is better; a clearly conflicting
// pair (e.g. Bollywood Romantic vs Phonk, or Slowed+Reverb vs Sped Up) returns a negative score.
func VibeScore(seed, cand VibeProfile) int {
	return ScoreCandidateDetails(seed, cand, false)
}

// ScoreCandidateDetails mirrors VibeScore and includes an artist-diversity bonus when the
// candidate comes from a different singer than the seed.
func ScoreCandidateDetails(seed, cand VibeProfile, sameArtist bool) int {
	if !seed.Known() {
		return 0
	}
	score := 0

	// 1. Genre matching (ExactGenre=30, RelatedGenre=12, Conflicting=-60)
	if seed.Genre != "" && cand.Genre != "" {
		switch {
		case seed.Genre == cand.Genre:
			score += 30
		case relatedGenres(seed.Genre, cand.Genre):
			score += 12
		case conflictingGenres(seed.Genre, cand.Genre):
			score -= 60
		default:
			score -= 20
		}
	} else if seed.Genre != "" && cand.Genre == "" && cand.Mood != "" && compatibleMoods(seed.Mood, cand.Mood) {
		score += 5
	}

	// 2. Mood / Vibe matching (ExactVibe=30, CompatibleVibe=15, Conflicting=-35)
	if seed.Mood != "" && cand.Mood != "" {
		switch {
		case seed.Mood == cand.Mood:
			score += 30
		case compatibleMoods(seed.Mood, cand.Mood):
			score += 15
		case conflictingMoods(seed.Mood, cand.Mood):
			score -= 35
		}
	}

	// 3. Version matching (ExactVersion=25, CompatibleVersion=12, Conflicting=-35)
	if seed.Version != "" && cand.Version != "" {
		switch {
		case seed.Version == cand.Version:
			if seed.Version == "original" {
				score += 15
			} else {
				score += 25
			}
		case compatibleVersions(seed.Version, cand.Version):
			score += 12
		case conflictingVersions(seed.Version, cand.Version):
			score -= 35
		case seed.Version != "original" && cand.Version == "original":
			// User explicitly wanted slowed/lofi/remix; penalize unstyled original slightly.
			score -= 15
		case seed.Version == "original" && cand.Version != "original":
			score -= 10
		}
	}

	// 4. Energy proximity (SimilarEnergy=15)
	diff := seed.Energy - cand.Energy
	if diff < 0 {
		diff = -diff
	}
	switch {
	case diff == 0:
		score += 15
	case diff == 1:
		score += 6
	case diff >= 3:
		score -= 25
	default:
		score -= 15
	}

	// 5. Artist diversity bonus (+5)
	if !sameArtist {
		score += 5
	}

	return score
}

func relatedGenres(a, b string) bool {
	if a > b {
		a, b = b, a
	}
	switch a + ":" + b {
	case "bollywood:indie", "bollywood:lofi", "bollywood:pop", "bollywood:punjabi",
		"edm:hiphop", "edm:phonk", "edm:pop",
		"haryanvi:punjabi",
		"hiphop:phonk", "hiphop:punjabi",
		"indie:lofi", "indie:pop", "indie:rock",
		"classical:devotional", "classical:instrumental", "instrumental:lofi":
		return true
	}
	return false
}

func conflictingGenres(a, b string) bool {
	if a > b {
		a, b = b, a
	}
	switch a + ":" + b {
	case "bollywood:edm", "bollywood:phonk", "bollywood:rock",
		"classical:edm", "classical:hiphop", "classical:phonk", "classical:rock",
		"devotional:edm", "devotional:hiphop", "devotional:party", "devotional:phonk", "devotional:rock",
		"edm:lofi", "haryanvi:lofi", "lofi:phonk", "lofi:rock",
		"phonk:punjabi", "phonk:south":
		return true
	}
	return false
}

func compatibleMoods(a, b string) bool {
	if a > b {
		a, b = b, a
	}
	switch a + ":" + b {
	case "chill:dreamy", "chill:peaceful", "chill:romantic", "chill:sad", "chill:soft",
		"dreamy:emotional", "dreamy:peaceful", "dreamy:romantic", "dreamy:sad", "dreamy:soft",
		"emotional:romantic", "emotional:sad", "emotional:soft",
		"romantic:sad", "romantic:soft", "sad:soft",
		"energetic:motivational", "energetic:party",
		"aggressive:dark", "aggressive:energetic", "aggressive:motivational", "dark:motivational":
		return true
	}
	return false
}

func conflictingMoods(a, b string) bool {
	if a > b {
		a, b = b, a
	}
	switch a + ":" + b {
	case "aggressive:devotional", "aggressive:peaceful", "aggressive:romantic", "aggressive:sad", "aggressive:soft",
		"dark:devotional", "dark:peaceful", "dark:romantic",
		"devotional:party",
		"party:peaceful", "party:sad", "party:soft":
		return true
	}
	return false
}

func compatibleVersions(a, b string) bool {
	if a > b {
		a, b = b, a
	}
	switch a + ":" + b {
	case "lofi:slowed", "lofi:slowed_reverb", "slowed:slowed_reverb",
		"acoustic:soft", "acoustic:live",
		"remix:spedup":
		return true
	}
	return false
}

func conflictingVersions(a, b string) bool {
	if a > b {
		a, b = b, a
	}
	switch a + ":" + b {
	case "lofi:remix", "lofi:spedup",
		"remix:slowed", "remix:slowed_reverb",
		"slowed:spedup", "slowed_reverb:spedup",
		"acoustic:remix", "acoustic:spedup":
		return true
	}
	return false
}

// ComputeWeightedSessionVibe combines recent VibeProfiles (newest weighted higher) while
// anchoring Genre and explicit Version with lastManual so Autoplay retains the session vibe.
func ComputeWeightedSessionVibe(history []VibeProfile, lastManual *VibeProfile) VibeProfile {
	if len(history) == 0 {
		if lastManual != nil {
			return *lastManual
		}
		return VibeProfile{Version: "original", Energy: 2, Confidence: 0.25}
	}

	genreVotes := make(map[string]float64)
	moodVotes := make(map[string]float64)
	versionVotes := make(map[string]float64)
	var weightedEnergy float64
	var totalWeight float64

	for i, p := range history {
		w := 1.0 + float64(i)*0.75
		conf := p.Confidence
		if conf <= 0 {
			conf = 0.5
		}
		if p.Genre != "" {
			genreVotes[p.Genre] += w * conf
		}
		if p.Mood != "" {
			moodVotes[p.Mood] += w * conf
		}
		if p.Version != "" {
			versionVotes[p.Version] += w
		}
		energy := p.Energy
		if energy <= 0 {
			energy = 2
		}
		weightedEnergy += float64(energy) * w
		totalWeight += w
	}

	topGenre := pickTopVote(genreVotes)
	topMood := pickTopVote(moodVotes)
	topVersion := history[len(history)-1].Version
	if topVersion == "" || topVersion == "original" {
		if bestVer := pickTopVote(versionVotes); bestVer != "" {
			topVersion = bestVer
		}
	}
	if topVersion == "" {
		topVersion = "original"
	}

	// Anchor genre & explicit style with the last manual track so Autoplay never drifts.
	if lastManual != nil {
		if lastManual.Genre != "" && (topGenre == "" || len(history) <= 4) {
			topGenre = lastManual.Genre
		}
		if lastManual.Mood != "" && topMood == "" {
			topMood = lastManual.Mood
		}
		if lastManual.Version != "" && lastManual.Version != "original" {
			topVersion = lastManual.Version
		}
	}

	avgEnergy := 2
	if totalWeight > 0 {
		avg := weightedEnergy / totalWeight
		switch {
		case avg >= 3.4:
			avgEnergy = 4
		case avg >= 2.4:
			avgEnergy = 3
		case avg <= 1.6:
			avgEnergy = 1
		default:
			avgEnergy = 2
		}
	}

	return VibeProfile{
		Genre:      topGenre,
		Mood:       topMood,
		Version:    topVersion,
		Energy:     avgEnergy,
		Confidence: history[len(history)-1].Confidence,
	}
}

func pickTopVote(votes map[string]float64) string {
	var best string
	var maxV float64
	for k, v := range votes {
		if v > maxV {
			maxV = v
			best = k
		}
	}
	return best
}

// VibeQueries returns genre/mood/version based discovery searches that do not depend on the seed's
// own title (so Autoplay never searches the same song repeatedly) and bias toward official tracks
// rather than multi-hour playlists/jukeboxes.
func VibeQueries(p VibeProfile) []string {
	if !p.Known() {
		return nil
	}
	switch p.Version {
	case "slowed_reverb":
		switch p.Genre {
		case "bollywood", "":
			return []string{"hindi slowed and reverb songs", "bollywood romantic slowed reverb song"}
		case "punjabi":
			return []string{"punjabi slowed and reverb songs", "punjabi chill slowed reverb song"}
		case "phonk":
			return []string{"slowed drift phonk track", "slowed phonk official audio"}
		default:
			return []string{p.Genre + " slowed and reverb song", p.Genre + " slowed reverb aesthetic"}
		}
	case "slowed":
		if p.Genre != "" {
			return []string{p.Genre + " slowed song", p.Genre + " slowed and reverb"}
		}
		return []string{"hindi slowed song", "slowed night drive song"}
	case "lofi":
		switch p.Genre {
		case "bollywood", "lofi", "":
			return []string{"hindi lofi chill song", "bollywood lofi version audio"}
		case "punjabi":
			return []string{"punjabi lofi chill song", "punjabi lofi audio"}
		default:
			return []string{p.Genre + " lofi chill song", "lofi chill beats audio"}
		}
	case "spedup":
		if p.Genre != "" {
			return []string{p.Genre + " sped up song", p.Genre + " nightcore audio"}
		}
		return []string{"sped up song audio", "nightcore trending song"}
	case "remix":
		if p.Genre != "" {
			return []string{p.Genre + " official remix song", p.Genre + " club party song"}
		}
		return []string{"bollywood official remix song", "hindi club remix song"}
	case "acoustic":
		if p.Genre != "" {
			return []string{p.Genre + " acoustic unplugged song", p.Genre + " unplugged official"}
		}
		return []string{"hindi acoustic unplugged song", "coke studio unplugged official"}
	}

	switch p.Genre {
	case "bollywood":
		switch p.Mood {
		case "romantic":
			return []string{
				"hindi romantic song official audio",
				"bollywood love song official video",
				"arijit singh romantic song",
				"atif aslam romantic song",
				"vishal mishra love song official",
			}
		case "sad", "emotional":
			return []string{
				"hindi sad song official audio",
				"bollywood emotional song official video",
				"arijit singh sad song",
				"darshan raval sad song",
				"kk emotional hindi song",
			}
		case "party", "energetic":
			return []string{
				"bollywood dance song official video",
				"hindi party song official audio",
				"diljit dosanjh party song official",
			}
		case "chill", "dreamy", "soft", "peaceful":
			return []string{
				"hindi chill song official audio",
				"anuv jain song official audio",
				"bollywood soothing song official",
			}
		default:
			return []string{
				"new hindi song official video",
				"bollywood song official audio",
				"arijit singh official song",
			}
		}
	case "punjabi":
		switch p.Mood {
		case "sad", "emotional", "romantic":
			return []string{
				"punjabi romantic song official audio",
				"amrinder gill song official",
				"b praak sad punjabi song",
			}
		case "chill", "dreamy":
			return []string{
				"punjabi chill song official audio",
				"ap dhillon song official",
				"talwiinder song official audio",
			}
		default:
			return []string{
				"new punjabi song official video",
				"karan aujla song official",
				"diljit dosanjh song official audio",
			}
		}
	case "bhojpuri":
		return []string{
			"new bhojpuri song official video",
			"khesari lal song official",
			"pawan singh song official",
		}
	case "marathi":
		return []string{
			"marathi song official audio",
			"ajay atul marathi song official",
		}
	case "gujarati":
		return []string{
			"gujarati song official video",
			"aditya gadhvi song official",
		}
	case "bengali":
		return []string{
			"bengali song official audio",
			"anupam roy song official",
		}
	case "haryanvi":
		return []string{
			"new haryanvi song official video",
			"masoom sharma haryanvi song official",
		}
	case "south":
		return []string{
			"anirudh song official audio",
			"new tamil song official video",
			"sid sriram song official audio",
		}
	case "phonk":
		switch p.Mood {
		case "motivational":
			return []string{"drift phonk gym song", "kordhell phonk official audio"}
		default:
			return []string{"drift phonk official audio", "kordhell song official"}
		}
	case "hiphop":
		return []string{
			"desi hip hop official audio",
			"seedhe maut song official",
			"divine rap song official",
		}
	case "edm":
		return []string{
			"alan walker song official audio",
			"martin garrix song official",
			"calvin harris song official audio",
		}
	case "rock":
		return []string{
			"linkin park song official audio",
			"imagine dragons song official",
		}
	case "indie":
		return []string{
			"indian indie song official audio",
			"aditya rikhari song official",
			"anuv jain song official",
		}
	case "devotional":
		return []string{"peaceful hindi bhajan official audio", "morning devotional bhakti song official"}
	case "classical":
		return []string{"indian classical ghazal official audio", "rahat fateh ali khan classical song"}
	case "instrumental":
		return []string{"chill instrumental theme official audio", "peaceful piano ambient track"}
	case "lofi":
		return []string{"hindi lofi chill song", "bollywood lofi audio"}
	case "pop":
		return []string{
			"the weeknd song official audio",
			"bruno mars song official audio",
			"dua lipa song official audio",
		}
	}

	switch p.Mood {
	case "romantic":
		return []string{"romantic love song official audio", "hindi romantic song official video"}
	case "sad", "emotional":
		return []string{"emotional heartbreak song official audio", "hindi sad song official video"}
	case "chill", "dreamy", "peaceful", "soft":
		return []string{"chill late night drive song official", "soothing aesthetic song official audio"}
	case "party", "energetic", "motivational":
		return []string{"high energy party song official video", "upbeat hit song official audio"}
	case "dark", "aggressive":
		return []string{"dark phonk trap track official", "night drive bass track"}
	case "devotional":
		return []string{"peaceful bhajan song official audio"}
	}
	return nil
}

// pickVibeQuery returns one vibe query at random so repeated Autoplay rounds explore different results.
func pickVibeQuery(p VibeProfile) string {
	q := VibeQueries(p)
	if len(q) == 0 {
		return ""
	}
	return q[rand.IntN(len(q))]
}

var peerArtistsByLane = map[string][]string{
	"bollywood:romantic":  {"Arijit Singh", "Atif Aslam", "Vishal Mishra", "Pritam", "Jubin Nautiyal", "Armaan Malik", "Sachet Parampara", "Shreya Ghoshal", "Darshan Raval", "Mohit Chauhan"},
	"bollywood:sad":       {"Arijit Singh", "Atif Aslam", "KK", "Mithoon", "B Praak", "Vishal Mishra", "Jubin Nautiyal", "Darshan Raval", "Rahat Fateh Ali Khan"},
	"bollywood:emotional": {"Arijit Singh", "Atif Aslam", "KK", "Mithoon", "Mohit Chauhan", "Vishal Mishra", "Javed Ali"},
	"bollywood:party":     {"Badshah", "Diljit Dosanjh", "Neha Kakkar", "Pritam", "Vishal Shekhar", "Yo Yo Honey Singh", "Mika Singh"},
	"bollywood:default":   {"Arijit Singh", "Pritam", "Atif Aslam", "Vishal Mishra", "Jubin Nautiyal", "Shreya Ghoshal", "Anuv Jain", "KK"},
	"punjabi:chill":       {"AP Dhillon", "Shubh", "Karan Aujla", "Talwiinder", "Diljit Dosanjh", "Arjan Dhillon", "The PropheC", "Gurinder Gill"},
	"punjabi:romantic":    {"Amrinder Gill", "AP Dhillon", "Satinder Sartaj", "B Praak", "Diljit Dosanjh", "Jass Manak", "Harrdy Sandhu"},
	"punjabi:sad":         {"B Praak", "Ammy Virk", "Amrinder Gill", "Sidhu Moose Wala", "Arjan Dhillon", "Jass Manak", "Babbu Maan"},
	"punjabi:default":     {"Karan Aujla", "Diljit Dosanjh", "Shubh", "AP Dhillon", "Sidhu Moose Wala", "Arjan Dhillon", "Talwiinder", "Navaan Sandhu"},
	"bhojpuri:default":    {"Khesari Lal Yadav", "Pawan Singh", "Neelkamal Singh", "Arvind Akela", "Ankush Raja"},
	"marathi:default":     {"Ajay Atul", "Swapnil Bandodkar", "Avadhoot Gupte", "Bela Shende"},
	"gujarati:default":    {"Aditya Gadhvi", "Kirtidan Gadhvi", "Jigardan Gadhavi", "Geeta Rabari"},
	"bengali:default":     {"Anupam Roy", "Shreya Ghoshal", "Rupam Islam", "Fossils"},
	"haryanvi:default":    {"Masoom Sharma", "Dhanda Nyoliwala", "Gulzaar Chhaniwala", "Khasa Aala Chahar", "Amit Saini Rohtakiya", "Renuka Panwar"},
	"hiphop:default":      {"DIVINE", "KR$NA", "Seedhe Maut", "Raftaar", "Talha Anjum", "Young Stunners", "King", "Hanumankind", "Karma"},
	"indie:default":       {"Anuv Jain", "Aditya Rikhari", "Prateek Kuhad", "Mitraz", "The Local Train", "Bayaan", "Zaeden", "Dikshant"},
	"pop:default":         {"The Weeknd", "Bruno Mars", "Dua Lipa", "Ed Sheeran", "Shawn Mendes", "Charlie Puth", "Sabrina Carpenter", "Billie Eilish", "Post Malone"},
	"phonk:default":       {"Kordhell", "DVRST", "Interworld", "MoonDeity", "Dxrk", "Ghostface Playa"},
	"edm:default":         {"Alan Walker", "Martin Garrix", "Avicii", "Kygo", "Calvin Harris", "Marshmello", "DJ Snake"},
	"south:default":       {"Anirudh Ravichander", "Sid Sriram", "Yuvan Shankar Raja", "A.R. Rahman", "Santhosh Narayanan", "G.V. Prakash"},
}

// PeerArtistQueries picks peer hit artists in the same genre/mood lane excluding artists in avoid,
// producing clean official-song search queries that feel like Spotify Artist Radio.
func PeerArtistQueries(seed Track, p VibeProfile, avoid map[string]struct{}) []string {
	pool := peerArtistsByLane[p.Genre+":"+p.Mood]
	if len(pool) == 0 {
		pool = peerArtistsByLane[p.Genre+":default"]
	}
	if len(pool) == 0 {
		return nil
	}

	seedText := strings.ToLower(seed.Title + " " + seed.Artist)
	eligible := make([]string, 0, len(pool))
	for _, art := range pool {
		low := strings.ToLower(art)
		if _, blocked := avoid[low]; blocked || strings.Contains(seedText, low) {
			continue
		}
		eligible = append(eligible, art)
	}
	if len(eligible) == 0 {
		eligible = append([]string(nil), pool...)
	}
	rand.Shuffle(len(eligible), func(i, j int) { eligible[i], eligible[j] = eligible[j], eligible[i] })

	moodSuffix := moodSearchWords(p.Mood)
	versionSuffix := "official audio"
	switch p.Version {
	case "slowed_reverb", "slowed":
		versionSuffix = "slowed reverb"
	case "lofi":
		versionSuffix = "lofi"
	case "acoustic":
		versionSuffix = "unplugged"
	case "remix":
		versionSuffix = "remix"
	}

	var queries []string
	limit := len(eligible)
	if limit > 3 {
		limit = 3
	}
	// Use one focused artist per query so search returns official single tracks instead of mashups/jukeboxes.
	for i := 0; i < limit; i++ {
		queries = append(queries, strings.TrimSpace(eligible[i]+" "+moodSuffix+" song "+versionSuffix))
	}
	return queries
}

// FavoriteArtistQueries builds personalized discovery searches from artists the chat
// deliberately played before. This works locally with no AI credentials and skips
// artists still in the recent-artist cooldown.
func FavoriteArtistQueries(p VibeProfile, hints *AutoplayHints, avoid map[string]struct{}) []string {
	if hints == nil || len(hints.FavArtists) == 0 {
		return nil
	}
	type favorite struct {
		name  string
		plays int
	}
	var favorites []favorite
	for name, plays := range hints.FavArtists {
		name = strings.TrimSpace(name)
		if len(name) < 3 || plays < 2 {
			continue
		}
		if _, blocked := avoid[name]; blocked {
			continue
		}
		favorites = append(favorites, favorite{name, plays})
	}
	sort.Slice(favorites, func(i, j int) bool {
		if favorites[i].plays == favorites[j].plays {
			return favorites[i].name < favorites[j].name
		}
		return favorites[i].plays > favorites[j].plays
	})
	if len(favorites) == 0 {
		return nil
	}

	suffix := strings.TrimSpace(moodSearchWords(p.Mood) + " " + p.Genre + " " + favoriteVersionWords(p.Version) + " official song audio")
	queries := make([]string, 0, 2)
	first := favorites[0].name
	if len(favorites) > 1 {
		queries = append(queries, strings.TrimSpace(first+" "+favorites[1].name+" "+suffix))
	}
	queries = append(queries, strings.TrimSpace(first+" "+suffix))
	return queries
}

func favoriteVersionWords(version string) string {
	switch version {
	case "slowed_reverb":
		return "slowed reverb"
	case "slowed":
		return "slowed"
	case "spedup":
		return "sped up"
	case "lofi":
		return "lofi"
	case "remix":
		return "remix"
	case "acoustic":
		return "acoustic"
	default:
		return ""
	}
}

var trustedLabelMarkers = []string{
	"t-series", "zee music", "sony music", "saregama", "tips official", "tips music",
	"yrf", "yash raj", "speed records", "white hill", "desi melodies", "geet mp3",
	"warner", "universal music", "republic records", "atlantic records", "columbia records",
	"interscope", "coke studio", "vevo", "- topic",
}

var officialTrackMarkers = []string{
	"official music video", "official video", "official audio", "full audio",
	"full video", "full song", "lyric video", "lyrical", "music video",
}

var clickbaitMarkers = []string{
	"#", "whatsapp status", "status video", "reels song", "tiktok", "viral song",
	"subscribe", "reaction", "live stage", "stage show", "ringtone", "karaoke",
}

// candidateQualityScore rewards verified label/official studio songs and penalizes spammy uploads.
func candidateQualityScore(seed, cand Track, seedVibe VibeProfile) int {
	score := 0
	artistLow := strings.ToLower(cand.Artist)
	titleLow := strings.ToLower(cand.Title)

	for _, lbl := range trustedLabelMarkers {
		if strings.Contains(artistLow, lbl) || strings.Contains(titleLow, lbl) {
			score += 18
			break
		}
	}
	for _, off := range officialTrackMarkers {
		if strings.Contains(titleLow, off) {
			score += 12
			break
		}
	}

	switch {
	case cand.DurationSec >= 115 && cand.DurationSec <= 360:
		score += 10
	case cand.DurationSec == 0:
		score -= 4
	case cand.DurationSec > 420 && seed.DurationSec <= 420:
		score -= 14
	}

	for _, spam := range clickbaitMarkers {
		if strings.Contains(titleLow, spam) {
			score -= 25
			break
		}
	}
	if seedVibe.Version == "original" && (strings.Contains(titleLow, "concert") || strings.Contains(titleLow, "stage")) {
		score -= 20
	}
	if strings.Count(cand.Title, "|") >= 4 {
		score -= 8
	}
	return score
}

func shouldRejectCandidate(cand Track, seedVibe VibeProfile, mixed bool) bool {
	if IsTrackFailedRecently(cand.ID) {
		return true
	}
	if !seedVibe.Known() {
		return false
	}
	sc := VibeScore(seedVibe, ClassifyVibe(cand))
	if !mixed {
		return sc < 0
	}
	return sc < -30
}

// scriptGenre guesses a language lane from the writing system of a title, e.g. a Gurmukhi
// title is Punjabi even when no known artist keyword matches.
func scriptGenre(s string) string {
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Gurmukhi, r):
			return "punjabi"
		case unicode.Is(unicode.Tamil, r), unicode.Is(unicode.Telugu, r),
			unicode.Is(unicode.Kannada, r), unicode.Is(unicode.Malayalam, r):
			return "south"
		case unicode.Is(unicode.Devanagari, r):
			return "bollywood"
		}
	}
	return ""
}

// InferVibeFromTracks returns the dominant genre and mood of a group of tracks (for example a
// YouTube radio mix). A tag only wins when at least three tracks carry it and it covers at
// least half of the tracks that have any tag, so a noisy mix never forces a wrong vibe.
func InferVibeFromTracks(tracks []Track) VibeProfile {
	genres := make(map[string]int)
	moods := make(map[string]int)
	nGenre, nMood := 0, 0
	for _, t := range tracks {
		p := ClassifyVibe(t)
		if p.Genre != "" {
			genres[p.Genre]++
			nGenre++
		}
		if p.Mood != "" {
			moods[p.Mood]++
			nMood++
		}
	}
	out := VibeProfile{Version: "original", Energy: 2, Confidence: 0.5}
	if g, c := topCount(genres); c >= 3 && c*2 >= nGenre {
		out.Genre = g
	}
	if m, c := topCount(moods); c >= 3 && c*2 >= nMood {
		out.Mood = m
	}
	return out
}

// topCount returns the key with the highest count (ties broken alphabetically for determinism).
func topCount(m map[string]int) (string, int) {
	best, bestN := "", 0
	for k, n := range m {
		if n > bestN || (n == bestN && k < best) {
			best, bestN = k, n
		}
	}
	return best, bestN
}
