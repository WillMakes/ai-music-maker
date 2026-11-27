package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"aimusicmaker/internal/audioanalysis"
)

// ---------------------------------------------------------------------------
// Sound profiles from imported Suno songs
//
// The last step of bringing a Suno back catalogue in: having imported the
// songs (sunoimport.go) and put them on artists and albums (sunoorganize.go),
// the producer wants the artist's base technical style and each album's own
// style written from what those songs actually are.
//
// Three kinds of evidence, kept apart all the way to the screen:
//
//   - measured: the song's own audio, decoded and measured by the same
//     internal/audioanalysis the inspiration ranges use — tempo, key and
//     mode, EBU R128 loudness, crest, spectral balance, stereo image. Cached
//     per import in suno_import_measurements, never in the import itself.
//   - prompt: what the preserved Suno style prompt, excluded styles and
//     lyrics say, counted phrase by phrase (soundprofileagg.go).
//   - interpretation: what a model makes of the two, written as style text
//     with every decision citing the songs [S1], [S2]… it rests on. Without a
//     model the text is written from the first two alone and says so.
//
// A profile is a draft until the producer applies it. Building one never
// writes to an import, a track, an artist or an album; editing changes only
// the draft, never what was generated; rerunning makes a new version beside
// the old one. Applying is the one write, and it remembers the styles it
// replaced.
// ---------------------------------------------------------------------------

// scopeSoundProfiles is reported when a profile or a measurement changes.
const scopeSoundProfiles = "sound_profiles"

// How an import's audio measurement stands.
const (
	measureMeasured    = "measured"     // measured; Measurements is set
	measureNoAudio     = "no_audio"     // the import has no audio here
	measureMissingFile = "missing_file" // a path is recorded but the file is gone
	measureNoTool      = "no_tool"      // ffmpeg is not installed
	measureFailed      = "failed"       // ffmpeg could not decode it
)

// The seams a test replaces: ffmpeg and the model.
var (
	measureImportAudio = audioanalysis.Measure
	writeProfileProse  = func(a *App, ctx context.Context, system, prompt string) (string, error) {
		return a.askAI(ctx, system, []chatMsg{{Role: "user", Text: prompt}})
	}
)

// profileMeasureParallel is how many songs are decoded at once.
const profileMeasureParallel = 3

// ImportMeasurement is what one imported song's audio measured — or why it
// could not be.
type ImportMeasurement struct {
	ImportID     string                      `json:"importId"`
	State        string                      `json:"state"`
	Note         string                      `json:"note"`
	AudioPath    string                      `json:"audioPath"`
	AudioBytes   int64                       `json:"audioBytes"`
	Measurements *audioanalysis.Measurements `json:"measurements"`
	// Summary is the measurements on one line, for a list.
	Summary string `json:"summary"`
	At      string `json:"at"`
	// Cached is true when this was read from an earlier measurement of the
	// same file rather than measured now.
	Cached bool `json:"cached"`
}

// SoundProfileGroup is one album in a profile: an existing album (AlbumID),
// or a name for one that applying will make.
type SoundProfileGroup struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	AlbumID string `json:"albumId"`
}

// SoundProfileSong is one chosen song and the album group it belongs to ("" is
// none: it informs the artist base only).
type SoundProfileSong struct {
	ImportID string `json:"importId"`
	Group    string `json:"group"`
}

// SoundProfileRequest is what to build.
type SoundProfileRequest struct {
	Name string `json:"name"`
	// ArtistID is an existing artist the profile is for; ArtistName a new one
	// applying will make (or the existing one of that name).
	ArtistID   string              `json:"artistId"`
	ArtistName string              `json:"artistName"`
	Songs      []SoundProfileSong  `json:"songs"`
	Groups     []SoundProfileGroup `json:"groups"`
	// Refinement is the producer's direction for this run ("lean on the
	// vocal treatment"), handed to the model with the previous version.
	Refinement string `json:"refinement"`
	// ParentID reruns that profile: a new version, the old one kept. Fields
	// left empty here take the parent's.
	ParentID string `json:"parentId"`
	// UseModel asks the model for the style text; without it, or when no
	// model answers, the text is written from the evidence alone.
	UseModel bool `json:"useModel"`
	// Remeasure measures every song's audio again instead of reusing what an
	// earlier run measured from the same file.
	Remeasure bool `json:"remeasure"`
}

// ProfileSong is one song as the profile saw it when it was built.
type ProfileSong struct {
	Key      string `json:"key"`
	ImportID string `json:"importId"`
	Title    string `json:"title"`
	Group    string `json:"group"`
	// Suno's style prompt and excluded styles as they were at build time.
	// A copy for the citation, read-only: the import is the original.
	Style         string            `json:"style"`
	NegativeStyle string            `json:"negativeStyle"`
	LyricsExcerpt string            `json:"lyricsExcerpt"`
	Instrumental  bool              `json:"instrumental"`
	Seconds       float64           `json:"seconds"`
	SongURL       string            `json:"songUrl"`
	Measurement   ImportMeasurement `json:"measurement"`
	// What the prompt asked for, when it says it outright.
	PromptBPM    float64       `json:"promptBpm"`
	PromptKey    string        `json:"promptKey"`
	Observations []Observation `json:"observations"`
}

// AlbumEvidence is an album group's reading with its evidence as lines.
type AlbumEvidence struct {
	AlbumProfile
	Evidence []Observation `json:"evidence"`
}

// AlbumWriting is the style text for one album group.
type AlbumWriting struct {
	Key   string        `json:"key"`
	Style string        `json:"style"`
	Notes []Observation `json:"notes"`
}

// ProfileWriting is the generated text. It is never edited: the producer's
// changes are the Draft's.
type ProfileWriting struct {
	// Source is "model" or "evidence" (written from the evidence alone).
	Source string `json:"source"`
	// Service names the model's provider when Source is "model".
	Service string `json:"service"`
	// Fallback says why the model was not used, when it was asked for.
	Fallback  string         `json:"fallback"`
	BaseStyle string         `json:"baseStyle"`
	BaseNotes []Observation  `json:"baseNotes"`
	Albums    []AlbumWriting `json:"albums"`
}

// ProfileAlbumDraft is the producer's edited style for one album group.
type ProfileAlbumDraft struct {
	Key   string `json:"key"`
	Style string `json:"style"`
}

// ProfileDraft is the text as the producer has edited it — what applying
// writes. It starts as a copy of the Writing.
type ProfileDraft struct {
	BaseStyle string              `json:"baseStyle"`
	Albums    []ProfileAlbumDraft `json:"albums"`
	EditedAt  string              `json:"editedAt"`
}

// AppliedAlbum is one album a profile wrote to.
type AppliedAlbum struct {
	Key           string `json:"key"`
	AlbumID       string `json:"albumId"`
	AlbumName     string `json:"albumName"`
	NewAlbum      bool   `json:"newAlbum"`
	PreviousStyle string `json:"previousStyle"`
}

// ProfileApplied is the record of applying: where it went, and what it
// replaced, so a regretted apply can be put back by hand.
type ProfileApplied struct {
	At                string         `json:"at"`
	ArtistID          string         `json:"artistId"`
	ArtistName        string         `json:"artistName"`
	NewArtist         bool           `json:"newArtist"`
	PreviousBaseStyle string         `json:"previousBaseStyle"`
	Albums            []AppliedAlbum `json:"albums"`
}

// SoundProfile is one version of a profile.
type SoundProfile struct {
	ID string `json:"id"`
	// RootID is the first version's id; every rerun shares it.
	RootID     string              `json:"rootId"`
	ParentID   string              `json:"parentId"`
	Version    int                 `json:"version"`
	Name       string              `json:"name"`
	ArtistID   string              `json:"artistId"`
	ArtistName string              `json:"artistName"`
	Groups     []SoundProfileGroup `json:"groups"`
	Songs      []ProfileSong       `json:"songs"`
	Refinement string              `json:"refinement"`
	UseModel   bool                `json:"useModel"`
	// Base is the artist base: every chosen song read together.
	Base         SetProfile      `json:"base"`
	BaseEvidence []Observation   `json:"baseEvidence"`
	Albums       []AlbumEvidence `json:"albums"`
	// Fallbacks are what could not be heard or written, and why.
	Fallbacks []string        `json:"fallbacks"`
	Writing   ProfileWriting  `json:"writing"`
	Draft     ProfileDraft    `json:"draft"`
	Status    string          `json:"status"` // "draft" or "applied"
	Applied   *ProfileApplied `json:"applied"`
	CreatedAt string          `json:"createdAt"`
	UpdatedAt string          `json:"updatedAt"`
}

// SoundProfileSummary is one version in the list.
type SoundProfileSummary struct {
	ID         string `json:"id"`
	RootID     string `json:"rootId"`
	Version    int    `json:"version"`
	Name       string `json:"name"`
	ArtistID   string `json:"artistId"`
	ArtistName string `json:"artistName"`
	Songs      int    `json:"songs"`
	Measured   int    `json:"measured"`
	Albums     int    `json:"albums"`
	Source     string `json:"source"`
	Status     string `json:"status"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

// ---------------------------------------------------------------------------
// Listening
// ---------------------------------------------------------------------------

// MeasureSunoImport measures one imported song's audio, or says why it
// cannot. A song measured before from the same file is answered from that
// measurement unless force is set. Never an error for a missing file or a
// missing ffmpeg: those are answers, and the profile is built without them.
func (a *App) MeasureSunoImport(importID string, force bool) (ImportMeasurement, error) {
	if a.store == nil {
		return ImportMeasurement{}, errNoStore
	}
	imp, err := a.store.sunoImport(importID)
	if err != nil {
		return ImportMeasurement{}, err
	}
	m := a.measureImport(a.interviewContext(), imp, force)
	a.store.changed(scopeSoundProfiles)
	return m, nil
}

// GetSunoImportMeasurements reads the stored measurements of these imports
// without measuring anything, so the window can show what is already known.
func (a *App) GetSunoImportMeasurements(importIDs []string) ([]ImportMeasurement, error) {
	out := []ImportMeasurement{}
	if a.store == nil {
		return out, errNoStore
	}
	for _, id := range importIDs {
		if m, ok, err := a.store.importMeasurement(id); err != nil {
			return out, err
		} else if ok {
			m.Cached = true
			out = append(out, m)
		}
	}
	return out, nil
}

// importAudio is the file to measure for an import: its own, else the take
// filed from its clip on any track made from it.
func (a *App) importAudio(imp SunoImport) (string, int64, string, string) {
	recorded := ""
	if imp.AudioPath != "" {
		if info, err := os.Stat(imp.AudioPath); err == nil && !info.IsDir() {
			return imp.AudioPath, info.Size(), "", ""
		}
		recorded = imp.AudioPath
	}
	for _, t := range imp.Tracks {
		if f, ok := a.trackFileForClip(t.TrackID, imp.ClipID); ok {
			if info, err := os.Stat(f.Path); err == nil && !info.IsDir() {
				return f.Path, info.Size(), "", ""
			}
			if recorded == "" {
				recorded = f.Path
			}
		}
	}
	if recorded != "" {
		return "", 0, measureMissingFile, "The audio was filed at " + recorded +
			" but is not there any more, so nothing was measured."
	}
	switch imp.AudioState {
	case sunoAudioNeedsCredit:
		return "", 0, measureNoAudio, "Suno wants a download credit for this song's audio, so it was " +
			"imported without it and nothing was measured. Its prompt and lyrics still count."
	case sunoAudioFailed:
		note := "Fetching the audio failed"
		if imp.AudioNote != "" {
			note += ": " + imp.AudioNote
		}
		return "", 0, measureNoAudio, note + ". Nothing was measured; its prompt and lyrics still count."
	default:
		return "", 0, measureNoAudio, "Imported without its audio, so nothing was measured. " +
			"Its prompt and lyrics still count."
	}
}

func (a *App) measureImport(ctx context.Context, imp SunoImport, force bool) ImportMeasurement {
	out := ImportMeasurement{ImportID: imp.ID, At: nowStamp()}
	path, size, state, note := a.importAudio(imp)
	if path == "" {
		out.State, out.Note = state, note
		return out
	}
	out.AudioPath, out.AudioBytes = path, size
	if !force {
		if prev, ok, err := a.store.importMeasurement(imp.ID); err == nil && ok &&
			prev.State == measureMeasured && prev.AudioPath == path && prev.AudioBytes == size {
			prev.Cached = true
			return prev
		}
	}
	m, err := measureImportAudio(ctx, path)
	switch {
	case errors.Is(err, audioanalysis.ErrNoFFmpeg):
		out.State = measureNoTool
		out.Note = "ffmpeg is not installed, so the audio could not be measured. Install ffmpeg and " +
			"measure again; the prompt and lyrics still count."
	case err != nil:
		out.State = measureFailed
		out.Note = "The audio could not be measured: " + err.Error()
	default:
		out.State = measureMeasured
		out.Measurements = &m
		out.Summary = measurementLine(&m)
		if len(m.Caveats) > 0 {
			out.Note = "Caveats: " + strings.Join(m.Caveats, "; ") + "."
		}
		_ = a.store.saveImportMeasurement(out)
	}
	return out
}

// ---------------------------------------------------------------------------
// Building
// ---------------------------------------------------------------------------

// BuildSoundProfile measures the chosen songs (reusing earlier measurements),
// reads them as an artist base and album differences, writes the style text,
// and stores the result as a new draft. Nothing outside the profile is
// written: not the imports, not their tracks, not the artist or albums.
func (a *App) BuildSoundProfile(req SoundProfileRequest) (SoundProfile, error) {
	if a.store == nil {
		return SoundProfile{}, errNoStore
	}
	var parent *SoundProfile
	if req.ParentID != "" {
		p, err := a.store.soundProfile(req.ParentID)
		if err != nil {
			return SoundProfile{}, err
		}
		parent = &p
		req = inheritRequest(req, p)
	}
	req.Name = strings.TrimSpace(req.Name)
	req.ArtistName = strings.TrimSpace(req.ArtistName)
	if len(req.Songs) == 0 {
		return SoundProfile{}, fmt.Errorf("choose at least one imported song to build a profile from")
	}
	groups := map[string]SoundProfileGroup{}
	for i, g := range req.Groups {
		g.Key = strings.TrimSpace(g.Key)
		g.Name = strings.TrimSpace(g.Name)
		if g.Key == "" {
			return SoundProfile{}, fmt.Errorf("album %d has no key", i+1)
		}
		if _, dup := groups[g.Key]; dup {
			return SoundProfile{}, fmt.Errorf("two albums share the key %q", g.Key)
		}
		if g.AlbumID != "" {
			album, err := a.store.album(g.AlbumID)
			if err != nil {
				return SoundProfile{}, fmt.Errorf("album %q: %w", g.Key, err)
			}
			if g.Name == "" {
				g.Name = album.Name
			}
		}
		if g.Name == "" {
			return SoundProfile{}, fmt.Errorf("album %q needs a name or an existing album", g.Key)
		}
		req.Groups[i] = g
		groups[g.Key] = g
	}
	if req.ArtistID != "" {
		artist, err := a.store.artist(req.ArtistID)
		if err != nil {
			return SoundProfile{}, err
		}
		req.ArtistName = artist.Name
	}

	// Read every song first: a missing one fails the build before anything
	// is measured, and the same song twice is counted once.
	imports := []SunoImport{}
	songGroups := []string{}
	seen := map[string]bool{}
	for _, s := range req.Songs {
		if seen[s.ImportID] {
			continue
		}
		seen[s.ImportID] = true
		if s.Group != "" {
			if _, ok := groups[s.Group]; !ok {
				return SoundProfile{}, fmt.Errorf("a song is in album %q, which the profile does not have", s.Group)
			}
		}
		imp, err := a.store.sunoImport(s.ImportID)
		if err != nil {
			return SoundProfile{}, err
		}
		imports = append(imports, imp)
		songGroups = append(songGroups, s.Group)
	}

	ctx := a.interviewContext()
	measured := make([]ImportMeasurement, len(imports))
	var wg sync.WaitGroup
	slots := make(chan struct{}, profileMeasureParallel)
	for i := range imports {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			measured[i] = a.measureImport(ctx, imports[i], req.Remeasure)
		}(i)
	}
	wg.Wait()

	tracks := make([]profileTrack, len(imports))
	p := SoundProfile{
		ID: newID("sprof"), Name: req.Name, ArtistID: req.ArtistID, ArtistName: req.ArtistName,
		Groups: req.Groups, Refinement: strings.TrimSpace(req.Refinement), UseModel: req.UseModel,
		Songs: []ProfileSong{}, Albums: []AlbumEvidence{}, Fallbacks: []string{}, Status: "draft",
		Version: 1, CreatedAt: nowStamp(),
	}
	if p.Groups == nil {
		p.Groups = []SoundProfileGroup{}
	}
	p.RootID = p.ID
	if parent != nil {
		p.RootID, p.ParentID = parent.RootID, parent.ID
		p.Version = a.store.nextProfileVersion(parent.RootID)
	}
	for i, imp := range imports {
		key := fmt.Sprintf("S%d", i+1)
		m := measured[i]
		tracks[i] = profileTrack{Key: key, ImportID: imp.ID, Title: imp.Title, Group: songGroups[i],
			Style: imp.Style, NegativeStyle: imp.NegativeStyle, Lyrics: imp.Lyrics, Seconds: imp.Seconds,
			Measured: m.Measurements}
		if m.Measurements == nil {
			tracks[i].NoAudio = m.Note
			p.Fallbacks = append(p.Fallbacks, fmt.Sprintf("[%s] %s: %s", key, orWord(imp.Title, "Untitled"), m.Note))
		}
		bpm, songKey := promptTempoKey(imp.Style)
		p.Songs = append(p.Songs, ProfileSong{
			Key: key, ImportID: imp.ID, Title: imp.Title, Group: songGroups[i],
			Style: imp.Style, NegativeStyle: imp.NegativeStyle, LyricsExcerpt: excerpt(imp.Lyrics, 600),
			Instrumental: isInstrumental(imp.Lyrics), Seconds: imp.Seconds, SongURL: imp.SongURL,
			Measurement: m, PromptBPM: bpm, PromptKey: songKey,
			Observations: songObservations(key, bpm, songKey, m.Measurements),
		})
	}
	if p.Name == "" {
		p.Name = orWord(p.ArtistName, "Imported Suno songs") + " — sound profile"
	}

	p.Base = readSet(tracks)
	p.BaseEvidence = append(measuredObservations(p.Base), promptObservations(p.Base)...)
	for _, g := range req.Groups {
		mine := []profileTrack{}
		for _, t := range tracks {
			if t.Group == g.Key {
				mine = append(mine, t)
			}
		}
		if len(mine) == 0 {
			continue
		}
		ap := compareAlbum(g.Key, g.Name, g.AlbumID, readSet(mine), p.Base)
		p.Albums = append(p.Albums, AlbumEvidence{AlbumProfile: ap, Evidence: albumObservations(ap, p.Base)})
	}
	if p.Base.Measured == 0 {
		p.Fallbacks = append(p.Fallbacks, "No song's audio could be measured, so every figure here is from "+
			"Suno's prompts, lyrics and metadata, and none is a measurement.")
	}

	p.Writing = a.writeProfile(ctx, p, parent)
	p.Draft = draftFrom(p.Writing)
	p.UpdatedAt = p.CreatedAt
	if err := a.store.saveSoundProfile(p); err != nil {
		return SoundProfile{}, err
	}
	a.store.changed(scopeSoundProfiles)
	return p, nil
}

// inheritRequest fills a rerun's empty fields from the version it reruns.
func inheritRequest(req SoundProfileRequest, parent SoundProfile) SoundProfileRequest {
	if len(req.Songs) == 0 {
		for _, s := range parent.Songs {
			req.Songs = append(req.Songs, SoundProfileSong{ImportID: s.ImportID, Group: s.Group})
		}
		if req.Groups == nil {
			req.Groups = append([]SoundProfileGroup{}, parent.Groups...)
		}
	}
	if req.Groups == nil {
		req.Groups = append([]SoundProfileGroup{}, parent.Groups...)
	}
	if req.Name == "" {
		req.Name = parent.Name
	}
	if req.ArtistID == "" && req.ArtistName == "" {
		req.ArtistID, req.ArtistName = parent.ArtistID, parent.ArtistName
		if parent.Applied != nil && req.ArtistID == "" {
			req.ArtistID = parent.Applied.ArtistID
		}
	}
	return req
}

// songObservations sets what a song's prompt asked for beside what was heard.
func songObservations(key string, promptBPM float64, promptKey string, m *audioanalysis.Measurements) []Observation {
	out := []Observation{}
	if m == nil {
		return out
	}
	if promptBPM > 0 && m.TempoBPM > 0 {
		text := fmt.Sprintf("The prompt asks for %s BPM; the audio measures %.1f", formatValue(promptBPM, ""), m.TempoBPM)
		if m.TempoAlternate > 0 {
			text += fmt.Sprintf(" (or %.1f, the other octave)", m.TempoAlternate)
		}
		if m.TempoConfidence < tempoReliable {
			text += ", with no steady pulse"
		}
		out = append(out, Observation{Kind: "measured", Text: text, Cites: []string{key}})
	}
	if promptKey != "" && m.Key != "" {
		text := fmt.Sprintf("The prompt asks for %s; the audio reads as %s", promptKey, m.Key)
		if m.KeyConfidence < keyReliable {
			text += " (ambiguous with " + m.KeyRunnerUp + ")"
		}
		out = append(out, Observation{Kind: "measured", Text: text, Cites: []string{key}})
	}
	return out
}

func albumObservations(ap AlbumProfile, base SetProfile) []Observation {
	out := []Observation{}
	for _, d := range ap.Differences {
		kind := "measured"
		if d.Source == sourcePrompt {
			kind = "prompt"
		}
		out = append(out, Observation{Kind: kind, Text: d.Text, Cites: d.Cites})
	}
	for _, t := range ap.Distinct {
		out = append(out, Observation{Kind: "prompt", Cites: t.Cites,
			Text: fmt.Sprintf("Style prompt phrase %q in %d of %d songs here, not shared across the artist", t.Term, t.Count, ap.Set.Tracks)})
	}
	for _, t := range ap.Dropped {
		out = append(out, Observation{Kind: "prompt", Cites: t.Cites,
			Text: fmt.Sprintf("The artist's %q (%d of %d songs) is in none of this album's songs", t.Term, t.Count, base.Tracks)})
	}
	return out
}

func draftFrom(w ProfileWriting) ProfileDraft {
	d := ProfileDraft{BaseStyle: w.BaseStyle, Albums: []ProfileAlbumDraft{}}
	for _, al := range w.Albums {
		d.Albums = append(d.Albums, ProfileAlbumDraft{Key: al.Key, Style: al.Style})
	}
	return d
}

// ---------------------------------------------------------------------------
// Writing
// ---------------------------------------------------------------------------

const profileSystem = `You are a record producer writing technical style profiles
for AI music generation (Suno). The songs below were made in Suno by this
producer. Each has a citation key like S1, its exact style prompt, its excluded
styles, a lyric excerpt and — where its audio could be measured — measurements
taken from the audio. You are also given the figures for the whole selection
(the artist base) and for each album group, with the differences the app
computed between each album and the base.

Answer with one JSON object and nothing else, in exactly this shape:

{"baseStyle": "the artist's base technical style", "baseRationale": [{"text": "one decision and why", "cites": ["S1", "S3"]}], "albums": [{"key": "the album's key", "style": "the album's own style", "rationale": [{"text": "...", "cites": ["S2"]}]}]}

baseStyle is the dense, comma-led breakdown every album under the artist
inherits, six to twelve lines: genre markers, instrumentation, production
character, tempo range, harmony and mode, vocal treatment, mix and loudness
character, and what to avoid. Only what the songs share.

Each album's style is only how that album departs from the base, two to six
lines in the same comma-led language. Do not repeat the base. When nothing
meaningful differs, say so in one line.

Every rationale line cites the songs it rests on, by key, and only keys you
were given. Measurements are facts: do not contradict them and do not invent
numbers you were not given. Where a trait is inferred from prompt words rather
than measured, write it as the prompt's, not as heard. No preamble, nothing
outside the JSON object.`

func (a *App) writeProfile(ctx context.Context, p SoundProfile, parent *SoundProfile) ProfileWriting {
	fallback := ""
	if p.UseModel {
		answer, err := writeProfileProse(a, ctx, profileSystem, profilePrompt(p, parent))
		if err == nil {
			if w, perr := parseProfileWriting(answer, p); perr == nil {
				w.Source = "model"
				if r := a.GetAIReadiness(); r.Ready {
					w.Service = r.Name
				}
				return w
			} else {
				fallback = "The model's answer could not be read (" + perr.Error() + "), so this was written from the evidence alone."
			}
		} else {
			fallback = "The model could not be asked (" + err.Error() + "), so this was written from the evidence alone."
		}
	}
	w := evidenceWriting(p)
	w.Fallback = fallback
	return w
}

func profilePrompt(p SoundProfile, parent *SoundProfile) string {
	var b strings.Builder
	groupName := map[string]string{}
	for _, g := range p.Groups {
		groupName[g.Key] = g.Name
	}
	if p.ArtistName != "" {
		fmt.Fprintf(&b, "The artist: %s\n\n", p.ArtistName)
	}
	b.WriteString("The songs:\n")
	for _, s := range p.Songs {
		fmt.Fprintf(&b, "\n[%s] %s", s.Key, orWord(s.Title, "Untitled"))
		if s.Group != "" {
			fmt.Fprintf(&b, " — album %q (key %s)", groupName[s.Group], s.Group)
		} else {
			b.WriteString(" — no album, informs the base only")
		}
		fmt.Fprintf(&b, "\nStyle prompt: %s\n", orWord(s.Style, "(none)"))
		if s.NegativeStyle != "" {
			fmt.Fprintf(&b, "Excluded styles: %s\n", s.NegativeStyle)
		}
		if s.Instrumental {
			b.WriteString("Lyrics: none (instrumental)\n")
		} else {
			fmt.Fprintf(&b, "Lyrics (excerpt): %s\n", excerpt(s.LyricsExcerpt, 300))
		}
		if s.Measurement.Measurements != nil {
			fmt.Fprintf(&b, "Measured from the audio: %s\n", measurementLine(s.Measurement.Measurements))
		} else {
			fmt.Fprintf(&b, "Not measured: %s\n", s.Measurement.Note)
		}
	}
	base, _ := json.Marshal(p.Base)
	fmt.Fprintf(&b, "\nThe artist base, every song together (JSON; source \"audio\" is measured, \"suno\" is Suno's metadata):\n%s\n", base)
	for _, al := range p.Albums {
		diff, _ := json.Marshal(struct {
			Differences []Difference `json:"differences"`
			Distinct    []TermStat   `json:"distinctPromptPhrases"`
			Dropped     []TermStat   `json:"droppedBasePhrases"`
		}{al.Differences, al.Distinct, al.Dropped})
		fmt.Fprintf(&b, "\nAlbum %q, key %s, songs %s — how it differs from the base (JSON):\n%s\n",
			al.Name, al.Key, strings.Join(al.Set.Cites, ", "), diff)
	}
	if len(p.Albums) == 0 {
		b.WriteString("\nThere are no album groups: answer \"albums\": [].\n")
	}
	if parent != nil {
		fmt.Fprintf(&b, "\nThe previous version, as the producer left it:\nBase style:\n%s\n", parent.Draft.BaseStyle)
		for _, d := range parent.Draft.Albums {
			fmt.Fprintf(&b, "Album %s:\n%s\n", d.Key, d.Style)
		}
	}
	if p.Refinement != "" {
		fmt.Fprintf(&b, "\nThe producer's direction for this version: %s\n", p.Refinement)
	}
	return b.String()
}

func parseProfileWriting(answer string, p SoundProfile) (ProfileWriting, error) {
	var raw struct {
		BaseStyle     string `json:"baseStyle"`
		BaseRationale []struct {
			Text  string   `json:"text"`
			Cites []string `json:"cites"`
		} `json:"baseRationale"`
		Albums []struct {
			Key       string `json:"key"`
			Style     string `json:"style"`
			Rationale []struct {
				Text  string   `json:"text"`
				Cites []string `json:"cites"`
			} `json:"rationale"`
		} `json:"albums"`
	}
	if err := json.Unmarshal([]byte(unfence(answer)), &raw); err != nil {
		return ProfileWriting{}, errors.New("it was not JSON")
	}
	if strings.TrimSpace(raw.BaseStyle) == "" {
		return ProfileWriting{}, errors.New("it had no base style")
	}
	known := map[string]bool{}
	for _, s := range p.Songs {
		known[s.Key] = true
	}
	cites := func(in []string) []string {
		out := []string{}
		for _, c := range in {
			c = strings.Trim(strings.TrimSpace(c), "[]")
			if known[c] {
				out = append(out, c)
			}
		}
		return out
	}
	w := ProfileWriting{BaseStyle: strings.TrimSpace(raw.BaseStyle), BaseNotes: []Observation{}, Albums: []AlbumWriting{}}
	for _, r := range raw.BaseRationale {
		if t := strings.TrimSpace(r.Text); t != "" {
			w.BaseNotes = append(w.BaseNotes, Observation{Kind: "interpretation", Text: t, Cites: cites(r.Cites)})
		}
	}
	fromModel := map[string]AlbumWriting{}
	for _, al := range raw.Albums {
		aw := AlbumWriting{Key: al.Key, Style: strings.TrimSpace(al.Style), Notes: []Observation{}}
		for _, r := range al.Rationale {
			if t := strings.TrimSpace(r.Text); t != "" {
				aw.Notes = append(aw.Notes, Observation{Kind: "interpretation", Text: t, Cites: cites(r.Cites)})
			}
		}
		fromModel[al.Key] = aw
	}
	// One entry per album group, in the profile's order: one the model left
	// out is written from the evidence rather than missing.
	evidence := evidenceWriting(p)
	for i, al := range p.Albums {
		if aw, ok := fromModel[al.Key]; ok && aw.Style != "" {
			w.Albums = append(w.Albums, aw)
		} else {
			w.Albums = append(w.Albums, evidence.Albums[i])
		}
	}
	return w, nil
}

// evidenceWriting is the style text written from the evidence alone — the
// prompts' shared phrases and the measured figures, without a model. Plainer
// than a model's, and every word of it traceable.
func evidenceWriting(p SoundProfile) ProfileWriting {
	w := ProfileWriting{Source: "evidence", BaseNotes: []Observation{}, Albums: []AlbumWriting{}}
	w.BaseStyle = setStyleLines(p.Base, nil)
	for _, al := range p.Albums {
		w.Albums = append(w.Albums, AlbumWriting{Key: al.Key, Style: albumStyleLines(al.AlbumProfile), Notes: []Observation{}})
	}
	return w
}

func numberByName(p SetProfile, name string) (NumberStat, bool) {
	for _, n := range append(append([]NumberStat{}, p.Numbers...), p.Bands...) {
		if n.Name == name && n.N > 0 {
			return n, true
		}
	}
	return NumberStat{}, false
}

func setStyleLines(p SetProfile, _ []string) string {
	lines := []string{}
	terms := []string{}
	for i, t := range p.Terms {
		if i == 14 {
			break
		}
		terms = append(terms, t.Term)
	}
	if len(terms) > 0 {
		lines = append(lines, strings.Join(terms, ", "))
	}
	measured := []string{}
	if n, ok := numberByName(p, "tempoBpm"); ok {
		if n.Min != n.Max {
			measured = append(measured, fmt.Sprintf("%.0f–%.0f BPM, centred near %.0f", n.Min, n.Max, n.Median))
		} else {
			measured = append(measured, fmt.Sprintf("around %.0f BPM", n.Median))
		}
	}
	if total := p.Keys.Major + p.Keys.Minor; total > 0 {
		switch {
		case p.Keys.Minor*3 >= total*2:
			measured = append(measured, "minor keys")
		case p.Keys.Major*3 >= total*2:
			measured = append(measured, "major keys")
		default:
			measured = append(measured, "major and minor keys")
		}
	}
	if n, ok := numberByName(p, "integratedLufs"); ok {
		measured = append(measured, fmt.Sprintf("mastered near %.0f LUFS integrated", n.Median))
	}
	if n, ok := numberByName(p, "loudnessRangeLu"); ok {
		measured = append(measured, fmt.Sprintf("loudness range about %.0f LU", n.Median))
	}
	if n, ok := numberByName(p, "spectralCentroidHz"); ok {
		measured = append(measured, fmt.Sprintf("spectral centroid around %.0f Hz", n.Median))
	}
	if n, ok := numberByName(p, "stereoWidth"); ok {
		measured = append(measured, fmt.Sprintf("stereo width %.2f side/mid", n.Median))
	}
	if len(measured) > 0 {
		lines = append(lines, "Measured: "+strings.Join(measured, ", "))
	}
	if p.Tracks > 0 {
		switch {
		case len(p.Lyrics.Instrumental) == p.Tracks:
			lines = append(lines, "instrumental")
		case p.Lyrics.WithLyrics > 0:
			sections := []string{}
			for _, s := range p.Lyrics.Sections {
				if s.Share >= 0.5 && len(sections) < 5 {
					sections = append(sections, s.Term)
				}
			}
			line := "vocal songs"
			if len(sections) > 0 {
				line += ", " + strings.Join(sections, " / ") + " structure"
			}
			lines = append(lines, line)
		}
	}
	if len(p.Excludes) > 0 {
		ex := []string{}
		for _, t := range p.Excludes {
			ex = append(ex, t.Term)
		}
		lines = append(lines, "Avoid: "+strings.Join(ex, ", "))
	}
	if len(lines) == 0 {
		return "The chosen songs share no style-prompt phrase and none could be measured, so there is nothing to write a base from yet."
	}
	return strings.Join(lines, "\n")
}

func albumStyleLines(ap AlbumProfile) string {
	lines := []string{}
	if len(ap.Distinct) > 0 {
		terms := []string{}
		for i, t := range ap.Distinct {
			if i == 10 {
				break
			}
			terms = append(terms, t.Term)
		}
		lines = append(lines, strings.Join(terms, ", "))
	}
	diffs := []string{}
	for _, d := range ap.Differences {
		diffs = append(diffs, fmt.Sprintf("%s %s (artist %s)", strings.ToLower(d.Aspect),
			formatShort(d.Album, d), formatShort(d.Base, d)))
	}
	if len(diffs) > 0 {
		lines = append(lines, "Differs from the base: "+strings.Join(diffs, ", "))
	}
	if len(ap.Dropped) > 0 {
		terms := []string{}
		for _, t := range ap.Dropped {
			terms = append(terms, t.Term)
		}
		lines = append(lines, "Without the artist's usual "+strings.Join(terms, ", "))
	}
	if len(lines) == 0 {
		return "No measurable or prompt difference from the artist base."
	}
	return strings.Join(lines, "\n")
}

// formatShort is one side of a difference for the style text: the share of
// songs for mode and vocals, which are fractions, and the value in its unit
// for the rest.
func formatShort(v float64, d Difference) string {
	switch d.Aspect {
	case "Mode":
		return fmt.Sprintf("%.0f%% major", v*100)
	case "Vocals":
		return fmt.Sprintf("%.0f%% instrumental", v*100)
	}
	return formatValue(roundTo(v, 2), d.Unit)
}

// ---------------------------------------------------------------------------
// Reviewing, editing and applying
// ---------------------------------------------------------------------------

// ListSoundProfiles lists every version of every profile, newest first.
func (a *App) ListSoundProfiles() ([]SoundProfileSummary, error) {
	out := []SoundProfileSummary{}
	if a.store == nil {
		return out, nil
	}
	all, err := a.store.listSoundProfiles()
	if err != nil {
		return out, err
	}
	for _, p := range all {
		out = append(out, SoundProfileSummary{ID: p.ID, RootID: p.RootID, Version: p.Version, Name: p.Name,
			ArtistID: p.ArtistID, ArtistName: p.ArtistName, Songs: len(p.Songs), Measured: p.Base.Measured,
			Albums: len(p.Albums), Source: p.Writing.Source, Status: p.Status,
			CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt})
	}
	return out, nil
}

// GetSoundProfile reads one version whole.
func (a *App) GetSoundProfile(id string) (SoundProfile, error) {
	if a.store == nil {
		return SoundProfile{}, errNoStore
	}
	return a.store.soundProfile(id)
}

// SaveSoundProfileDraft stores the producer's edits to a profile's text and
// its name. The generated text is kept as it was, beside the edits.
func (a *App) SaveSoundProfileDraft(id, name string, draft ProfileDraft) (SoundProfile, error) {
	if a.store == nil {
		return SoundProfile{}, errNoStore
	}
	p, err := a.store.soundProfile(id)
	if err != nil {
		return SoundProfile{}, err
	}
	keys := map[string]bool{}
	for _, al := range p.Albums {
		keys[al.Key] = true
	}
	clean := ProfileDraft{BaseStyle: draft.BaseStyle, Albums: []ProfileAlbumDraft{}, EditedAt: nowStamp()}
	for _, d := range draft.Albums {
		if !keys[d.Key] {
			return SoundProfile{}, fmt.Errorf("the profile has no album %q", d.Key)
		}
		clean.Albums = append(clean.Albums, d)
	}
	p.Draft = clean
	if n := strings.TrimSpace(name); n != "" {
		p.Name = n
	}
	p.UpdatedAt = nowStamp()
	if err := a.store.saveSoundProfile(p); err != nil {
		return SoundProfile{}, err
	}
	a.store.changed(scopeSoundProfiles)
	return p, nil
}

// ApplySoundProfile writes a profile's draft text to the artist's base style
// and each album's technical style — making the artist, and any album named
// but not yet made, when it has to. It remembers every style it replaced.
// The imports and their tracks are not touched.
func (a *App) ApplySoundProfile(id string) (SoundProfile, error) {
	if a.store == nil {
		return SoundProfile{}, errNoStore
	}
	p, err := a.store.soundProfile(id)
	if err != nil {
		return SoundProfile{}, err
	}
	if strings.TrimSpace(p.Draft.BaseStyle) == "" {
		return SoundProfile{}, fmt.Errorf("the base style is empty — write one before applying")
	}

	// Settle where everything goes before writing anything.
	var artist Artist
	newArtist := false
	switch {
	case p.ArtistID != "":
		if artist, err = a.store.artist(p.ArtistID); err != nil {
			return SoundProfile{}, err
		}
	case strings.TrimSpace(p.ArtistName) != "":
		if found, ok := a.artistNamed(p.ArtistName); ok {
			artist = found
		} else {
			newArtist = true
		}
	default:
		return SoundProfile{}, fmt.Errorf("choose the artist this profile is for before applying")
	}
	drafts := map[string]string{}
	for _, d := range p.Draft.Albums {
		drafts[d.Key] = d.Style
	}
	type albumPlan struct {
		group SoundProfileGroup
		album *Album
		style string
	}
	plans := []albumPlan{}
	for _, al := range p.Albums {
		style := strings.TrimSpace(drafts[al.Key])
		if style == "" {
			continue
		}
		g := SoundProfileGroup{Key: al.Key, Name: al.Name, AlbumID: al.AlbumID}
		plan := albumPlan{group: g, style: style}
		if g.AlbumID != "" {
			album, err := a.store.album(g.AlbumID)
			if err != nil {
				return SoundProfile{}, fmt.Errorf("album %q: %w", g.Name, err)
			}
			if newArtist || album.ArtistID != artist.ID {
				return SoundProfile{}, fmt.Errorf("%q belongs to %s, not to %s — choose that artist, or "+
					"take the album out of the profile", album.Name, orWord(album.ArtistName, "another artist"),
					orWord(artist.Name, p.ArtistName))
			}
			plan.album = &album
		}
		plans = append(plans, plan)
	}

	applied := ProfileApplied{At: nowStamp(), NewArtist: newArtist, Albums: []AppliedAlbum{}}
	if newArtist {
		artist, err = a.SaveArtist(Artist{Name: p.ArtistName, BaseStyle: p.Draft.BaseStyle,
			Summary: "Sound profile written from imported Suno songs."})
		if err != nil {
			return SoundProfile{}, err
		}
	} else {
		applied.PreviousBaseStyle = artist.BaseStyle
		artist.BaseStyle = p.Draft.BaseStyle
		// SaveArtist replaces the inspirations with the record's; they are
		// on the record as read, so they stay.
		if artist, err = a.SaveArtist(artist); err != nil {
			return SoundProfile{}, err
		}
	}
	applied.ArtistID, applied.ArtistName = artist.ID, artist.Name

	for _, plan := range plans {
		entry := AppliedAlbum{Key: plan.group.Key}
		var album Album
		if plan.album != nil {
			album = *plan.album
			entry.PreviousStyle = album.TechnicalStyle
		} else if existing, ok := a.albumNamed(artist.ID, plan.group.Name); ok {
			album = existing
			entry.PreviousStyle = album.TechnicalStyle
		} else {
			album = Album{ArtistID: artist.ID, Name: plan.group.Name}
			entry.NewAlbum = true
		}
		album.TechnicalStyle = plan.style
		saved, err := a.SaveAlbum(album)
		if err != nil {
			// The artist is written; say exactly what is and is not, and keep
			// the record of what was replaced so far.
			p.Applied = &applied
			_ = a.store.saveSoundProfile(p)
			return SoundProfile{}, fmt.Errorf("the artist's base style was applied, but album %q could not be: %w", plan.group.Name, err)
		}
		entry.AlbumID, entry.AlbumName = saved.ID, saved.Name
		applied.Albums = append(applied.Albums, entry)
	}

	p.Applied = &applied
	p.Status = "applied"
	p.ArtistID, p.ArtistName = artist.ID, artist.Name
	for i := range p.Groups {
		for _, e := range applied.Albums {
			if e.Key == p.Groups[i].Key {
				p.Groups[i].AlbumID = e.AlbumID
			}
		}
	}
	for i := range p.Albums {
		for _, e := range applied.Albums {
			if e.Key == p.Albums[i].Key {
				p.Albums[i].AlbumID = e.AlbumID
			}
		}
	}
	p.UpdatedAt = nowStamp()
	if err := a.store.saveSoundProfile(p); err != nil {
		return SoundProfile{}, err
	}
	a.store.changed(scopeSoundProfiles)
	a.store.changed(scopeAlbums)
	return p, nil
}

// DeleteSoundProfile removes one version. The others, and everything it was
// built from or applied to, stay.
func (a *App) DeleteSoundProfile(id string) error {
	if a.store == nil {
		return errNoStore
	}
	if _, err := a.store.db.Exec(`DELETE FROM sound_profiles WHERE id = ?`, id); err != nil {
		return err
	}
	a.store.changed(scopeSoundProfiles)
	return nil
}

func (a *App) artistNamed(name string) (Artist, bool) {
	artists, err := a.store.listArtists()
	if err != nil {
		return Artist{}, false
	}
	for _, ar := range artists {
		if strings.EqualFold(strings.TrimSpace(ar.Name), strings.TrimSpace(name)) {
			full, err := a.store.artist(ar.ID)
			return full, err == nil
		}
	}
	return Artist{}, false
}

func (a *App) albumNamed(artistID, name string) (Album, bool) {
	albums, err := a.ListAlbums(artistID)
	if err != nil {
		return Album{}, false
	}
	for _, al := range albums {
		if strings.EqualFold(strings.TrimSpace(al.Name), strings.TrimSpace(name)) {
			return al, true
		}
	}
	return Album{}, false
}

// ---------------------------------------------------------------------------
// Storage
// ---------------------------------------------------------------------------

func (s *Store) importMeasurement(importID string) (ImportMeasurement, bool, error) {
	var m ImportMeasurement
	var raw string
	err := s.db.QueryRow(`SELECT import_id, state, note, audio_path, audio_bytes, measurements, at
		FROM suno_import_measurements WHERE import_id = ?`, importID).
		Scan(&m.ImportID, &m.State, &m.Note, &m.AudioPath, &m.AudioBytes, &raw, &m.At)
	if err == sql.ErrNoRows {
		return ImportMeasurement{}, false, nil
	}
	if err != nil {
		return ImportMeasurement{}, false, err
	}
	if raw != "" {
		var got audioanalysis.Measurements
		if json.Unmarshal([]byte(raw), &got) == nil {
			m.Measurements = &got
			m.Summary = measurementLine(&got)
		}
	}
	return m, true, nil
}

func (s *Store) saveImportMeasurement(m ImportMeasurement) error {
	raw := ""
	if m.Measurements != nil {
		b, _ := json.Marshal(m.Measurements)
		raw = string(b)
	}
	_, err := s.db.Exec(`INSERT INTO suno_import_measurements
		(import_id, state, note, audio_path, audio_bytes, measurements, at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(import_id) DO UPDATE SET state = excluded.state, note = excluded.note,
			audio_path = excluded.audio_path, audio_bytes = excluded.audio_bytes,
			measurements = excluded.measurements, at = excluded.at`,
		m.ImportID, m.State, m.Note, m.AudioPath, m.AudioBytes, raw, m.At)
	return err
}

func (s *Store) saveSoundProfile(p SoundProfile) error {
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO sound_profiles
		(id, root_id, parent_id, version, name, status, body, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, status = excluded.status,
			body = excluded.body, updated_at = excluded.updated_at`,
		p.ID, p.RootID, p.ParentID, p.Version, p.Name, p.Status, string(body), p.CreatedAt, p.UpdatedAt)
	return err
}

func (s *Store) soundProfile(id string) (SoundProfile, error) {
	var body string
	err := s.db.QueryRow(`SELECT body FROM sound_profiles WHERE id = ?`, id).Scan(&body)
	if err == sql.ErrNoRows {
		return SoundProfile{}, fmt.Errorf("no sound profile %s", id)
	}
	if err != nil {
		return SoundProfile{}, err
	}
	var p SoundProfile
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		return SoundProfile{}, fmt.Errorf("sound profile %s could not be read: %w", id, err)
	}
	return p, nil
}

func (s *Store) listSoundProfiles() ([]SoundProfile, error) {
	out := []SoundProfile{}
	rows, err := s.db.Query(`SELECT body FROM sound_profiles ORDER BY created_at DESC, version DESC`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return out, err
		}
		var p SoundProfile
		if json.Unmarshal([]byte(body), &p) == nil {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, rows.Err()
}

func (s *Store) nextProfileVersion(rootID string) int {
	var n int
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM sound_profiles WHERE root_id = ?`, rootID).Scan(&n)
	return n + 1
}
