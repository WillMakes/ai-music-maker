package app

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"aimusicmaker/internal/audioanalysis"
)

// ---------------------------------------------------------------------------
// Sound profiles: the arithmetic (see soundprofile.go for the workflow)
//
// Everything in this file is a pure function of the chosen songs, their
// preserved Suno prompts and lyrics, and whatever their audio measured. It
// never calls a model, so every statement it makes can be traced back to the
// songs it cites, and the tests can pin it down exactly.
//
// The artist base is what the selection shares. An album's profile is the
// same reading over its own songs, kept only where it differs from that base
// by more than the measurement's own wobble, so "the album" is what makes it
// not just the artist.
// ---------------------------------------------------------------------------

// Where a figure came from. A producer reading "104 BPM" has to know whether
// it was heard, or read off what Suno was asked for.
const (
	sourceAudio  = "audio"  // measured from the song's own audio file
	sourceSuno   = "suno"   // Suno's own metadata (its length)
	sourcePrompt = "prompt" // read out of the preserved style prompt
)

// Reliability floors, the same as the analysis itself uses for its caveats:
// below them a reading is shown on the song and kept out of the aggregate.
const (
	tempoReliable = 0.3
	keyReliable   = 0.1
)

// profileTrack is one chosen song as the arithmetic sees it.
type profileTrack struct {
	Key           string // "S1", the citation key
	ImportID      string
	Title         string
	Group         string // the album group key; "" is no album
	Style         string
	NegativeStyle string
	Lyrics        string
	Seconds       float64 // Suno's length
	Measured      *audioanalysis.Measurements
	// Why there are no measurements, when there are none.
	NoAudio string
}

// NumberStat is one measured quantity across a set of songs.
type NumberStat struct {
	Name   string  `json:"name"`
	Label  string  `json:"label"`
	Unit   string  `json:"unit"`
	Source string  `json:"source"`
	Median float64 `json:"median"`
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
	// N is how many songs the figure is from, Of how many are in the set.
	N  int `json:"n"`
	Of int `json:"of"`
	// Cites are the songs it is from; Excluded those measured but left out
	// as unreliable, with why in Note.
	Cites    []string `json:"cites"`
	Excluded []string `json:"excluded"`
	Note     string   `json:"note"`
}

// KeyCount is one key and the songs read in it.
type KeyCount struct {
	Key   string   `json:"key"`
	Count int      `json:"count"`
	Cites []string `json:"cites"`
}

// KeyStat is the set's keys and modes, from reliable readings only.
type KeyStat struct {
	Keys       []KeyCount `json:"keys"`
	Major      int        `json:"major"`
	Minor      int        `json:"minor"`
	MajorCites []string   `json:"majorCites"`
	MinorCites []string   `json:"minorCites"`
	// Ambiguous are songs whose key reading was too close to call.
	Ambiguous []string `json:"ambiguous"`
}

// TermStat is one phrase of the style prompts and the songs that used it.
type TermStat struct {
	Term  string   `json:"term"`
	Count int      `json:"count"`
	Share float64  `json:"share"`
	Cites []string `json:"cites"`
}

// LyricStat is what the preserved lyrics say about the set, without reading
// meaning into them: whether there are words, how many, and the section tags.
type LyricStat struct {
	WithLyrics   int        `json:"withLyrics"`
	Instrumental []string   `json:"instrumental"`
	MedianWords  float64    `json:"medianWords"`
	Sections     []TermStat `json:"sections"`
}

// SetProfile is one set of songs read whole: the artist base, or an album.
type SetProfile struct {
	Tracks   int          `json:"tracks"`
	Measured int          `json:"measured"`
	Cites    []string     `json:"cites"`
	Numbers  []NumberStat `json:"numbers"`
	Bands    []NumberStat `json:"bands"`
	Keys     KeyStat      `json:"keys"`
	// Terms are the style-prompt phrases the set shares; Excludes the same
	// for the "exclude styles" field.
	Terms    []TermStat `json:"terms"`
	Excludes []TermStat `json:"excludes"`
	Lyrics   LyricStat  `json:"lyrics"`
}

// Difference is one way an album departs from the artist base. Text is a
// plain statement of the numbers, not an interpretation of them.
type Difference struct {
	Aspect string   `json:"aspect"`
	Unit   string   `json:"unit"`
	Source string   `json:"source"`
	Text   string   `json:"text"`
	Album  float64  `json:"album"`
	Base   float64  `json:"base"`
	Cites  []string `json:"cites"`
}

// AlbumProfile is one album group: its own reading and how it differs.
type AlbumProfile struct {
	Key         string       `json:"key"`
	Name        string       `json:"name"`
	AlbumID     string       `json:"albumId"`
	Set         SetProfile   `json:"set"`
	Differences []Difference `json:"differences"`
	// Distinct are prompt phrases this album leans on that the base does not;
	// Dropped are base phrases none of its songs use.
	Distinct []TermStat `json:"distinct"`
	Dropped  []TermStat `json:"dropped"`
}

// Observation is one line of evidence behind a profile, with its citations.
// Kind is "measured", "prompt" or "interpretation" — the first two are this
// file's, the last only ever the model's.
type Observation struct {
	Kind  string   `json:"kind"`
	Text  string   `json:"text"`
	Cites []string `json:"cites"`
}

// numberSpec is one quantity read off Measurements.
type numberSpec struct {
	name, label, unit string
	places            int
	read              func(m *audioanalysis.Measurements) (float64, bool, string)
}

var numberSpecs = []numberSpec{
	{"tempoBpm", "Tempo", "BPM", 1, func(m *audioanalysis.Measurements) (float64, bool, string) {
		if m.TempoBPM <= 0 {
			return 0, false, "no tempo reading"
		}
		if m.TempoConfidence < tempoReliable {
			return m.TempoBPM, false, "no steady pulse"
		}
		return m.TempoBPM, true, ""
	}},
	{"integratedLufs", "Integrated loudness", "LUFS", 1, func(m *audioanalysis.Measurements) (float64, bool, string) {
		if !m.LoudnessMeasured {
			return 0, false, "ffmpeg's loudness meter could not be read"
		}
		return m.IntegratedLUFS, true, ""
	}},
	{"loudnessRangeLu", "Loudness range", "LU", 1, func(m *audioanalysis.Measurements) (float64, bool, string) {
		if !m.LoudnessMeasured {
			return 0, false, "ffmpeg's loudness meter could not be read"
		}
		return m.LoudnessRangeLU, true, ""
	}},
	{"truePeakDbtp", "True peak", "dBTP", 1, func(m *audioanalysis.Measurements) (float64, bool, string) {
		if !m.LoudnessMeasured {
			return 0, false, "ffmpeg's loudness meter could not be read"
		}
		return m.TruePeakDBTP, true, ""
	}},
	{"crestDb", "Crest factor", "dB", 1, func(m *audioanalysis.Measurements) (float64, bool, string) {
		return m.CrestDB, m.Seconds > 0, "no audio decoded"
	}},
	{"spectralCentroidHz", "Spectral centroid (brightness)", "Hz", 0, func(m *audioanalysis.Measurements) (float64, bool, string) {
		return m.SpectralCentroidHz, m.SpectralCentroidHz > 0, "no spectrum"
	}},
	{"rolloffHz", "85% rolloff", "Hz", 0, func(m *audioanalysis.Measurements) (float64, bool, string) {
		return m.RolloffHz, m.RolloffHz > 0, "no spectrum"
	}},
	{"stereoWidth", "Stereo width (side/mid)", "", 2, func(m *audioanalysis.Measurements) (float64, bool, string) {
		return m.StereoWidth, m.Seconds > 0, "no audio decoded"
	}},
	{"stereoCorrelation", "Stereo correlation", "", 2, func(m *audioanalysis.Measurements) (float64, bool, string) {
		return m.StereoCorrelation, m.Seconds > 0, "no audio decoded"
	}},
}

// readSet reads one set of songs.
func readSet(tracks []profileTrack) SetProfile {
	p := SetProfile{Tracks: len(tracks), Cites: []string{}, Numbers: []NumberStat{}, Bands: []NumberStat{},
		Terms: []TermStat{}, Excludes: []TermStat{}}
	for _, t := range tracks {
		p.Cites = append(p.Cites, t.Key)
		if t.Measured != nil {
			p.Measured++
		}
	}
	for _, spec := range numberSpecs {
		stat := NumberStat{Name: spec.name, Label: spec.label, Unit: spec.unit, Source: sourceAudio,
			Of: len(tracks), Cites: []string{}, Excluded: []string{}}
		values := []float64{}
		reasons := map[string]bool{}
		for _, t := range tracks {
			if t.Measured == nil {
				continue
			}
			v, ok, why := spec.read(t.Measured)
			if !ok {
				stat.Excluded = append(stat.Excluded, t.Key)
				reasons[why] = true
				continue
			}
			values = append(values, v)
			stat.Cites = append(stat.Cites, t.Key)
		}
		if len(stat.Excluded) > 0 {
			stat.Note = "left out as unreliable (" + strings.Join(sortedKeys(reasons), "; ") + ")"
		}
		if len(values) == 0 && len(stat.Excluded) == 0 {
			continue
		}
		fillStat(&stat, values, spec.places)
		p.Numbers = append(p.Numbers, stat)
	}

	// Length is Suno's, for every song, measured or not.
	length := NumberStat{Name: "seconds", Label: "Length", Unit: "s", Source: sourceSuno, Of: len(tracks),
		Cites: []string{}, Excluded: []string{}}
	lengths := []float64{}
	for _, t := range tracks {
		if t.Seconds > 0 {
			lengths = append(lengths, t.Seconds)
			length.Cites = append(length.Cites, t.Key)
		}
	}
	if len(lengths) > 0 {
		fillStat(&length, lengths, 0)
		p.Numbers = append(p.Numbers, length)
	}

	// Spectral balance, band by band.
	bandNames := []string{}
	for _, t := range tracks {
		if t.Measured != nil && len(t.Measured.Bands) > 0 {
			for _, b := range t.Measured.Bands {
				bandNames = append(bandNames, b.Name)
			}
			break
		}
	}
	for _, name := range bandNames {
		stat := NumberStat{Name: "band:" + name, Label: name + " energy", Unit: "%", Source: sourceAudio,
			Of: len(tracks), Cites: []string{}, Excluded: []string{}}
		values := []float64{}
		for _, t := range tracks {
			if t.Measured == nil {
				continue
			}
			for _, b := range t.Measured.Bands {
				if b.Name == name {
					values = append(values, b.Percent)
					stat.Cites = append(stat.Cites, t.Key)
				}
			}
		}
		if len(values) > 0 {
			fillStat(&stat, values, 1)
			p.Bands = append(p.Bands, stat)
		}
	}

	p.Keys = readKeys(tracks)
	p.Terms = sharedTerms(tracks, func(t profileTrack) string { return t.Style })
	p.Excludes = sharedTerms(tracks, func(t profileTrack) string { return t.NegativeStyle })
	p.Lyrics = readLyrics(tracks)
	return p
}

func fillStat(stat *NumberStat, values []float64, places int) {
	stat.N = len(values)
	if len(values) == 0 {
		return
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	stat.Min = roundTo(sorted[0], places)
	stat.Max = roundTo(sorted[len(sorted)-1], places)
	stat.Median = roundTo(median(sorted), places)
}

func median(sorted []float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

func roundTo(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func readKeys(tracks []profileTrack) KeyStat {
	ks := KeyStat{Keys: []KeyCount{}, MajorCites: []string{}, MinorCites: []string{}, Ambiguous: []string{}}
	counts := map[string]*KeyCount{}
	order := []string{}
	for _, t := range tracks {
		m := t.Measured
		if m == nil || m.Key == "" {
			continue
		}
		if m.KeyConfidence < keyReliable {
			ks.Ambiguous = append(ks.Ambiguous, t.Key)
			continue
		}
		if counts[m.Key] == nil {
			counts[m.Key] = &KeyCount{Key: m.Key, Cites: []string{}}
			order = append(order, m.Key)
		}
		counts[m.Key].Count++
		counts[m.Key].Cites = append(counts[m.Key].Cites, t.Key)
		if strings.HasSuffix(m.Key, " major") {
			ks.Major++
			ks.MajorCites = append(ks.MajorCites, t.Key)
		} else if strings.HasSuffix(m.Key, " minor") {
			ks.Minor++
			ks.MinorCites = append(ks.MinorCites, t.Key)
		}
	}
	for _, k := range order {
		ks.Keys = append(ks.Keys, *counts[k])
	}
	sort.SliceStable(ks.Keys, func(i, j int) bool { return ks.Keys[i].Count > ks.Keys[j].Count })
	return ks
}

// promptSplit is what separates phrases in a Suno style prompt.
var promptSplit = regexp.MustCompile(`[,;\n|]+`)

// promptTerms is a prompt's phrases, normalised so "Lo-fi Tape Hiss." and
// "lo-fi tape hiss" are one phrase, each counted once per song.
func promptTerms(prompt string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, raw := range promptSplit.Split(prompt, -1) {
		term := strings.ToLower(strings.TrimSpace(raw))
		term = strings.Trim(term, ".!\"'()[]{}—–- ")
		term = strings.Join(strings.Fields(term), " ")
		if term == "" || len(term) > 80 || seen[term] {
			continue
		}
		seen[term] = true
		out = append(out, term)
	}
	return out
}

// termCounts is every phrase of the field across the set, with its songs.
func termCounts(tracks []profileTrack, field func(profileTrack) string) map[string]*TermStat {
	out := map[string]*TermStat{}
	for _, t := range tracks {
		for _, term := range promptTerms(field(t)) {
			if out[term] == nil {
				out[term] = &TermStat{Term: term, Cites: []string{}}
			}
			out[term].Count++
			out[term].Cites = append(out[term].Cites, t.Key)
		}
	}
	for _, s := range out {
		s.Share = roundTo(float64(s.Count)/float64(max(1, len(tracks))), 2)
	}
	return out
}

// sharedTerms are the phrases most of the set uses: more than half its songs
// (a single song shares everything with itself), and — when the set spans
// album groups — songs in at least two of them. Without that second rule two
// albums of equal size each hand the base their own signature phrase, and
// the album's difference disappears into the artist.
func sharedTerms(tracks []profileTrack, field func(profileTrack) string) []TermStat {
	groupOf := map[string]string{}
	groups := map[string]bool{}
	for _, t := range tracks {
		groupOf[t.Key] = t.Group
		groups[t.Group] = true
	}
	out := []TermStat{}
	for _, s := range termCounts(tracks, field) {
		if len(tracks) > 1 && s.Count*2 <= len(tracks) {
			continue
		}
		if len(groups) > 1 {
			spread := map[string]bool{}
			for _, c := range s.Cites {
				spread[groupOf[c]] = true
			}
			if len(spread) < 2 {
				continue
			}
		}
		out = append(out, *s)
	}
	sortTerms(out)
	return out
}

func sortTerms(terms []TermStat) {
	sort.Slice(terms, func(i, j int) bool {
		if terms[i].Count != terms[j].Count {
			return terms[i].Count > terms[j].Count
		}
		return terms[i].Term < terms[j].Term
	})
}

var (
	sectionTag   = regexp.MustCompile(`\[([^\]\n]{1,40})\]`)
	sectionDigit = regexp.MustCompile(`\s*\d+$`)
)

func isInstrumental(lyrics string) bool {
	l := strings.ToLower(strings.TrimSpace(lyrics))
	return l == "" || l == "[instrumental]" || l == "instrumental"
}

func readLyrics(tracks []profileTrack) LyricStat {
	ls := LyricStat{Instrumental: []string{}, Sections: []TermStat{}}
	words := []float64{}
	sections := map[string]*TermStat{}
	for _, t := range tracks {
		if isInstrumental(t.Lyrics) {
			ls.Instrumental = append(ls.Instrumental, t.Key)
			continue
		}
		ls.WithLyrics++
		sung := sectionTag.ReplaceAllString(t.Lyrics, " ")
		words = append(words, float64(len(strings.Fields(sung))))
		seen := map[string]bool{}
		for _, m := range sectionTag.FindAllStringSubmatch(t.Lyrics, -1) {
			name := strings.ToLower(strings.TrimSpace(sectionDigit.ReplaceAllString(m[1], "")))
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			if sections[name] == nil {
				sections[name] = &TermStat{Term: name, Cites: []string{}}
			}
			sections[name].Count++
			sections[name].Cites = append(sections[name].Cites, t.Key)
		}
	}
	sort.Float64s(words)
	ls.MedianWords = median(words)
	for _, s := range sections {
		s.Share = roundTo(float64(s.Count)/float64(max(1, ls.WithLyrics)), 2)
		ls.Sections = append(ls.Sections, *s)
	}
	sortTerms(ls.Sections)
	return ls
}

// threshold is how far an album's median has to sit from the base's before
// it is a difference rather than noise. Relative where the scale is
// logarithmic (frequency), absolute where the unit already is.
type threshold struct {
	abs, rel float64
}

var differenceThresholds = map[string]threshold{
	"tempoBpm":           {abs: 6, rel: 0.06},
	"integratedLufs":     {abs: 1.5},
	"loudnessRangeLu":    {abs: 2},
	"truePeakDbtp":       {abs: 1.5},
	"crestDb":            {abs: 2},
	"spectralCentroidHz": {rel: 0.15},
	"rolloffHz":          {rel: 0.2},
	"stereoWidth":        {abs: 0.08},
	"stereoCorrelation":  {abs: 0.1},
	"seconds":            {abs: 30},
}

const bandThreshold = 5 // percentage points

func (t threshold) exceeded(album, base float64) bool {
	d := math.Abs(album - base)
	if t.abs > 0 && d < t.abs {
		return false
	}
	if t.rel > 0 && (base == 0 || d/math.Abs(base) < t.rel) {
		return false
	}
	return t.abs > 0 || t.rel > 0
}

// compareAlbum is an album's departures from the base.
func compareAlbum(key, name, albumID string, album, base SetProfile) AlbumProfile {
	ap := AlbumProfile{Key: key, Name: name, AlbumID: albumID, Set: album,
		Differences: []Difference{}, Distinct: []TermStat{}, Dropped: []TermStat{}}
	baseNumbers := map[string]NumberStat{}
	for _, n := range append(append([]NumberStat{}, base.Numbers...), base.Bands...) {
		baseNumbers[n.Name] = n
	}
	for _, n := range append(append([]NumberStat{}, album.Numbers...), album.Bands...) {
		b, ok := baseNumbers[n.Name]
		if !ok || n.N == 0 || b.N == 0 {
			continue
		}
		th, known := differenceThresholds[n.Name]
		if strings.HasPrefix(n.Name, "band:") {
			th, known = threshold{abs: bandThreshold}, true
		}
		if !known || !th.exceeded(n.Median, b.Median) {
			continue
		}
		ap.Differences = append(ap.Differences, Difference{
			Aspect: n.Label, Unit: n.Unit, Source: n.Source, Album: n.Median, Base: b.Median, Cites: n.Cites,
			Text: fmt.Sprintf("%s: median %s here against %s across the artist (%s, from %d of %d songs)",
				n.Label, formatValue(n.Median, n.Unit), formatValue(b.Median, b.Unit),
				signed(n.Median-b.Median, n.Unit), n.N, n.Of),
		})
	}
	// Mode: a shift in the share of major keys of a third or more.
	if aN, bN := album.Keys.Major+album.Keys.Minor, base.Keys.Major+base.Keys.Minor; aN > 0 && bN > 0 {
		aShare := float64(album.Keys.Major) / float64(aN)
		bShare := float64(base.Keys.Major) / float64(bN)
		if math.Abs(aShare-bShare) >= 0.34 {
			mode, cites := "minor", album.Keys.MinorCites
			if aShare > bShare {
				mode, cites = "major", album.Keys.MajorCites
			}
			ap.Differences = append(ap.Differences, Difference{
				Aspect: "Mode", Source: sourceAudio, Album: roundTo(aShare, 2), Base: roundTo(bShare, 2), Cites: cites,
				Text: fmt.Sprintf("Mode: leans %s — %d of %d reliable key readings major here, against %d of %d across the artist",
					mode, album.Keys.Major, aN, base.Keys.Major, bN),
			})
		}
	}
	// Vocals: an album that is mostly instrumental under a sung artist, or
	// the other way round.
	if album.Tracks > 0 && base.Tracks > 0 {
		aInst := float64(len(album.Lyrics.Instrumental)) / float64(album.Tracks)
		bInst := float64(len(base.Lyrics.Instrumental)) / float64(base.Tracks)
		if math.Abs(aInst-bInst) >= 0.34 {
			text := fmt.Sprintf("Vocals: %d of %d songs here have no lyrics, against %d of %d across the artist",
				len(album.Lyrics.Instrumental), album.Tracks, len(base.Lyrics.Instrumental), base.Tracks)
			cites := album.Lyrics.Instrumental
			if aInst < bInst {
				cites = withoutKeys(album.Cites, album.Lyrics.Instrumental)
			}
			ap.Differences = append(ap.Differences, Difference{Aspect: "Vocals", Source: sourcePrompt,
				Album: roundTo(aInst, 2), Base: roundTo(bInst, 2), Cites: cites, Text: text})
		}
	}

	// Prompt phrases: what this album leans on that the artist as a whole
	// does not, and what the artist always says that this album never does.
	baseShared := map[string]bool{}
	for _, t := range base.Terms {
		baseShared[t.Term] = true
	}
	albumTerms := map[string]bool{}
	for _, t := range album.Terms {
		albumTerms[t.Term] = true
		if !baseShared[t.Term] {
			ap.Distinct = append(ap.Distinct, t)
		}
	}
	if album.Tracks > 0 {
		for _, t := range base.Terms {
			used := false
			for _, c := range t.Cites {
				for _, mine := range album.Cites {
					if c == mine {
						used = true
					}
				}
			}
			if !used {
				ap.Dropped = append(ap.Dropped, t)
			}
		}
	}
	return ap
}

func withoutKeys(all, drop []string) []string {
	skip := map[string]bool{}
	for _, k := range drop {
		skip[k] = true
	}
	out := []string{}
	for _, k := range all {
		if !skip[k] {
			out = append(out, k)
		}
	}
	return out
}

func formatValue(v float64, unit string) string {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	switch unit {
	case "":
		return s
	case "%":
		return s + "%"
	default:
		return s + " " + unit
	}
}

func signed(v float64, unit string) string {
	sign := "+"
	if v < 0 {
		sign = "−"
		v = -v
	}
	return sign + formatValue(roundTo(v, 2), unit)
}

// measuredObservations states the set's figures as lines with citations,
// without saying what they mean. The model's interpretation is its own list.
func measuredObservations(p SetProfile) []Observation {
	out := []Observation{}
	for _, n := range p.Numbers {
		if n.N == 0 {
			if len(n.Excluded) > 0 {
				out = append(out, Observation{Kind: "measured", Cites: n.Excluded,
					Text: fmt.Sprintf("%s: no reliable reading — %s %s", n.Label, strings.Join(n.Excluded, ", "), n.Note)})
			}
			continue
		}
		kind := "measured"
		origin := "measured from the audio"
		if n.Source == sourceSuno {
			origin = "Suno's metadata"
		}
		text := fmt.Sprintf("%s: median %s, range %s to %s (%s, %d of %d songs)",
			n.Label, formatValue(n.Median, n.Unit), formatValue(n.Min, n.Unit), formatValue(n.Max, n.Unit),
			origin, n.N, n.Of)
		if n.Min == n.Max {
			text = fmt.Sprintf("%s: %s (%s, %d of %d songs)", n.Label, formatValue(n.Median, n.Unit), origin, n.N, n.Of)
		}
		if n.Note != "" {
			text += "; " + strings.Join(n.Excluded, ", ") + " " + n.Note
		}
		out = append(out, Observation{Kind: kind, Text: text, Cites: n.Cites})
	}
	if len(p.Bands) > 0 {
		parts := []string{}
		cites := []string{}
		for _, b := range p.Bands {
			parts = append(parts, fmt.Sprintf("%s %s", b.Label, formatValue(b.Median, "%")))
			if len(b.Cites) > len(cites) {
				cites = b.Cites
			}
		}
		out = append(out, Observation{Kind: "measured",
			Text: "Spectral balance (median share of energy): " + strings.Join(parts, ", "), Cites: cites})
	}
	if len(p.Keys.Keys) > 0 {
		parts := []string{}
		for _, k := range p.Keys.Keys {
			parts = append(parts, fmt.Sprintf("%s ×%d", k.Key, k.Count))
		}
		text := fmt.Sprintf("Keys (reliable readings only): %s — %d major, %d minor",
			strings.Join(parts, ", "), p.Keys.Major, p.Keys.Minor)
		cites := append(append([]string{}, p.Keys.MajorCites...), p.Keys.MinorCites...)
		if len(p.Keys.Ambiguous) > 0 {
			text += "; " + strings.Join(p.Keys.Ambiguous, ", ") + " too close to call"
		}
		out = append(out, Observation{Kind: "measured", Text: text, Cites: cites})
	} else if len(p.Keys.Ambiguous) > 0 {
		out = append(out, Observation{Kind: "measured",
			Text: "Key: no reading was reliable (" + strings.Join(p.Keys.Ambiguous, ", ") + " too close to call)", Cites: p.Keys.Ambiguous})
	}
	return out
}

// promptObservations states what the preserved prompts and lyrics share.
func promptObservations(p SetProfile) []Observation {
	out := []Observation{}
	for _, t := range p.Terms {
		out = append(out, Observation{Kind: "prompt",
			Text: fmt.Sprintf("Style prompt phrase %q in %d of %d songs", t.Term, t.Count, p.Tracks), Cites: t.Cites})
	}
	for _, t := range p.Excludes {
		out = append(out, Observation{Kind: "prompt",
			Text: fmt.Sprintf("Excluded style %q in %d of %d songs", t.Term, t.Count, p.Tracks), Cites: t.Cites})
	}
	if p.Tracks > 0 {
		if n := len(p.Lyrics.Instrumental); n > 0 {
			out = append(out, Observation{Kind: "prompt",
				Text: fmt.Sprintf("%d of %d songs have no lyrics", n, p.Tracks), Cites: p.Lyrics.Instrumental})
		}
		if p.Lyrics.WithLyrics > 0 {
			sections := []string{}
			for _, s := range p.Lyrics.Sections {
				if s.Share >= 0.5 {
					sections = append(sections, fmt.Sprintf("[%s] ×%d", s.Term, s.Count))
				}
			}
			text := fmt.Sprintf("Lyrics: %d songs with words, median %.0f words", p.Lyrics.WithLyrics, p.Lyrics.MedianWords)
			if len(sections) > 0 {
				text += "; common sections " + strings.Join(sections, ", ")
			}
			out = append(out, Observation{Kind: "prompt", Text: text,
				Cites: withoutKeys(p.Cites, p.Lyrics.Instrumental)})
		}
	}
	return out
}

// promptTempoKey reads a tempo and key a style prompt states outright
// ("104 BPM, Ab major"), so a song can show what it was asked for beside what
// was heard. Absent is 0 and "".
var (
	promptBPM = regexp.MustCompile(`(?i)\b(\d{2,3}(?:\.\d+)?)\s*bpm\b`)
	promptKey = regexp.MustCompile(`(?i)\b([A-G](?:#|b|♯|♭)?)\s*(major|minor|maj|min)\b`)
)

func promptTempoKey(prompt string) (float64, string) {
	bpm := 0.0
	if m := promptBPM.FindStringSubmatch(prompt); m != nil {
		bpm, _ = strconv.ParseFloat(m[1], 64)
	}
	key := ""
	if m := promptKey.FindStringSubmatch(prompt); m != nil {
		mode := strings.ToLower(m[2])
		if mode == "maj" {
			mode = "major"
		} else if mode == "min" {
			mode = "minor"
		}
		note := strings.ToUpper(m[1][:1]) + strings.ReplaceAll(strings.ReplaceAll(m[1][1:], "♯", "#"), "♭", "b")
		key = note + " " + mode
	}
	return bpm, key
}
