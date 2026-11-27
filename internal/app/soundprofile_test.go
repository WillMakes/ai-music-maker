package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"aimusicmaker/internal/audioanalysis"
)

const clipD = "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"

// fakeMeter stands in for ffmpeg: each audio file measures as its entry, and
// every call is counted so a test can see the cache at work.
type fakeMeter struct {
	mu    sync.Mutex
	byDir map[string]audioanalysis.Measurements
	errs  map[string]error
	calls map[string]int
}

func withFakeMeter(t *testing.T) *fakeMeter {
	t.Helper()
	f := &fakeMeter{byDir: map[string]audioanalysis.Measurements{}, errs: map[string]error{}, calls: map[string]int{}}
	prev := measureImportAudio
	measureImportAudio = func(_ context.Context, path string) (audioanalysis.Measurements, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls[path]++
		if err, ok := f.errs[path]; ok {
			return audioanalysis.Measurements{}, err
		}
		m, ok := f.byDir[path]
		if !ok {
			return audioanalysis.Measurements{}, errors.New("unexpected file " + path)
		}
		return m, nil
	}
	t.Cleanup(func() { measureImportAudio = prev })
	return f
}

// withProse replaces the model; nil answers with an error, as no provider would.
func withProse(t *testing.T, answer func(prompt string) (string, error)) *[]string {
	t.Helper()
	prompts := []string{}
	prev := writeProfileProse
	writeProfileProse = func(_ *App, _ context.Context, _ string, prompt string) (string, error) {
		prompts = append(prompts, prompt)
		return answer(prompt)
	}
	t.Cleanup(func() { writeProfileProse = prev })
	return &prompts
}

// giveAudio files a stand-in audio file on an import, as an import with a
// download credit would have, and has the meter answer it with m.
func giveAudio(t *testing.T, app *App, meter *fakeMeter, importID string, m audioanalysis.Measurements) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), importID+".mp3")
	if err := os.WriteFile(path, []byte("not really audio "+importID), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.store.setSunoImportAudio(importID, sunoAudioFiled, "test", path, 20); err != nil {
		t.Fatal(err)
	}
	meter.byDir[path] = m
	return path
}

func measured(bpm, conf float64, key string, keyConf, lufs, centroid, width float64) audioanalysis.Measurements {
	return audioanalysis.Measurements{
		Seconds: 180, SampleRate: 44100, TempoBPM: bpm, TempoConfidence: conf,
		Key: key, KeyConfidence: keyConf, KeyRunnerUp: "C major",
		LoudnessMeasured: true, IntegratedLUFS: lufs, LoudnessRangeLU: 6, TruePeakDBTP: -1,
		PeakDBFS: -0.5, RMSDBFS: -12, CrestDB: 11.5, SpectralCentroidHz: centroid, RolloffHz: centroid * 3,
		StereoWidth: width, StereoCorrelation: 0.8,
		Bands: []audioanalysis.Band{
			{Name: "sub", Percent: 10}, {Name: "low", Percent: 40}, {Name: "low-mid", Percent: 35},
			{Name: "high-mid", Percent: 10}, {Name: "air", Percent: 5},
		},
		Caveats: []string{},
	}
}

func hasCites(got []string, want ...string) bool {
	return reflect.DeepEqual(append([]string{}, got...), want)
}

func findNumber(p SetProfile, name string) (NumberStat, bool) {
	for _, n := range append(append([]NumberStat{}, p.Numbers...), p.Bands...) {
		if n.Name == name {
			return n, true
		}
	}
	return NumberStat{}, false
}

// four songs: two slow minor "night" songs, two fast major brass songs, all
// sharing lofi tape warmth.
func fourSongs(t *testing.T) (*App, *fakeMeter, []string) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "Night One", "lofi, tape warmth, night drive, 100 BPM, A minor", "[Verse]\nlow lights\n[Chorus]\nhold on")
	suno.song(clipB, "Night Two", "Lofi, tape warmth, night drive", "[Verse 1]\nslow roads\n[Chorus]\nhold on")
	suno.song(clipC, "Brass One", "lofi, tape warmth, brass section, bright", "[Instrumental]")
	suno.song(clipD, "Brass Two", "lofi, tape warmth, brass section", "")
	imps := importSongs(t, app, suno, clipA, clipB, clipC, clipD)
	meter := withFakeMeter(t)
	giveAudio(t, app, meter, imps[0], measured(100, 0.8, "A minor", 0.3, -10, 1500, 0.3))
	giveAudio(t, app, meter, imps[1], measured(102, 0.7, "E minor", 0.25, -10.4, 1600, 0.32))
	giveAudio(t, app, meter, imps[2], measured(140, 0.9, "C major", 0.4, -6.5, 2600, 0.5))
	giveAudio(t, app, meter, imps[3], measured(138, 0.6, "G major", 0.3, -6.7, 2500, 0.52))
	return app, meter, imps
}

func twoAlbums(imps []string) SoundProfileRequest {
	return SoundProfileRequest{
		ArtistName: "Lake House",
		Groups:     []SoundProfileGroup{{Key: "night", Name: "Night Drives"}, {Key: "brass", Name: "Brass Hours"}},
		Songs: []SoundProfileSong{
			{ImportID: imps[0], Group: "night"}, {ImportID: imps[1], Group: "night"},
			{ImportID: imps[2], Group: "brass"}, {ImportID: imps[3], Group: "brass"},
		},
	}
}

func TestProfileAggregatesTheBaseAndEachAlbumsDifferences(t *testing.T) {
	app, _, imps := fourSongs(t)
	p, err := app.BuildSoundProfile(twoAlbums(imps))
	if err != nil {
		t.Fatal(err)
	}
	if p.Base.Tracks != 4 || p.Base.Measured != 4 || p.Status != "draft" || p.Version != 1 {
		t.Fatalf("base = %+v, status %s v%d", p.Base, p.Status, p.Version)
	}
	tempo, ok := findNumber(p.Base, "tempoBpm")
	if !ok || tempo.Median != 120 || tempo.Min != 100 || tempo.Max != 140 || tempo.Source != sourceAudio ||
		!hasCites(tempo.Cites, "S1", "S2", "S3", "S4") {
		t.Fatalf("base tempo = %+v", tempo)
	}
	length, _ := findNumber(p.Base, "seconds")
	if length.Source != sourceSuno || length.Median != 360 {
		t.Errorf("length should be Suno's metadata, got %+v", length)
	}
	// Shared phrases are the ones every song (or at least half) uses,
	// normalised across case.
	terms := map[string]TermStat{}
	for _, term := range p.Base.Terms {
		terms[term.Term] = term
	}
	if terms["lofi"].Count != 4 || terms["tape warmth"].Count != 4 {
		t.Errorf("base terms = %+v", p.Base.Terms)
	}
	if p.Base.Keys.Major != 2 || p.Base.Keys.Minor != 2 {
		t.Errorf("keys = %+v", p.Base.Keys)
	}
	if len(p.Base.Lyrics.Instrumental) != 2 || p.Base.Lyrics.WithLyrics != 2 {
		t.Errorf("lyrics = %+v", p.Base.Lyrics)
	}

	if len(p.Albums) != 2 {
		t.Fatalf("albums = %+v", p.Albums)
	}
	brass := p.Albums[1]
	if brass.Key != "brass" || brass.Set.Tracks != 2 {
		t.Fatalf("brass = %+v", brass)
	}
	aspects := map[string]Difference{}
	for _, d := range brass.Differences {
		aspects[d.Aspect] = d
	}
	if d := aspects["Tempo"]; d.Album != 139 || d.Base != 120 || !hasCites(d.Cites, "S3", "S4") {
		t.Errorf("brass tempo difference = %+v", d)
	}
	if d := aspects["Mode"]; !strings.Contains(d.Text, "major") || !hasCites(d.Cites, "S3", "S4") {
		t.Errorf("brass mode difference = %+v", d)
	}
	if d := aspects["Integrated loudness"]; d.Album != -6.6 || d.Base != -8.4 {
		t.Errorf("brass loudness difference = %+v", d)
	}
	if _, ok := aspects["Stereo correlation"]; ok {
		t.Error("an identical figure was reported as a difference")
	}
	distinct := []string{}
	for _, term := range brass.Distinct {
		distinct = append(distinct, term.Term)
	}
	if !reflect.DeepEqual(distinct, []string{"brass section"}) {
		t.Errorf("brass distinct phrases = %v", distinct)
	}
	// Half the songs is not most of them, and a phrase only one album uses is
	// that album's: neither album's signature leaks into the base.
	if _, ok := terms["brass section"]; ok {
		t.Error("the brass album's phrase leaked into the artist base")
	}
	if len(p.Albums[0].Distinct) != 1 || p.Albums[0].Distinct[0].Term != "night drive" || len(brass.Dropped) != 0 {
		t.Errorf("night distinct = %+v, brass dropped = %+v", p.Albums[0].Distinct, brass.Dropped)
	}
	// Every evidence line cites songs, and only the album's own.
	for _, o := range p.Albums[1].Evidence {
		for _, c := range o.Cites {
			if c != "S3" && c != "S4" {
				t.Errorf("brass evidence %q cites %s", o.Text, c)
			}
		}
		if o.Kind == "interpretation" {
			t.Errorf("evidence carries a model line: %+v", o)
		}
	}
	// The prompt's own tempo and key sit beside what was heard.
	if s := p.Songs[0]; s.PromptBPM != 100 || s.PromptKey != "A minor" || len(s.Observations) != 2 {
		t.Errorf("song S1 = %+v", s)
	}
	// Without a model the text is the evidence's, and says so.
	if p.Writing.Source != "evidence" || p.Writing.Fallback != "" ||
		!strings.Contains(p.Writing.BaseStyle, "lofi, tape warmth") ||
		!strings.Contains(p.Writing.BaseStyle, "Measured:") ||
		!strings.Contains(p.Writing.Albums[1].Style, "brass section") {
		t.Errorf("writing = %+v", p.Writing)
	}
	if p.Draft.BaseStyle != p.Writing.BaseStyle || len(p.Draft.Albums) != 2 {
		t.Errorf("draft does not start as the writing: %+v", p.Draft)
	}
}

func TestProfileFallsBackWithoutAudioToolsOrAModel(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "No Credit", "ambient, pads", "")
	suno.song(clipB, "Gone File", "ambient, pads", "")
	suno.song(clipC, "No FFmpeg", "ambient, pads", "")
	suno.song(clipD, "Wobbly", "ambient, drone", "")
	imps := importSongs(t, app, suno, clipA, clipB, clipC, clipD)
	meter := withFakeMeter(t)
	// No credit: Suno's own reason. A filed path that has since gone.
	_ = app.store.setSunoImportAudio(imps[0], sunoAudioNeedsCredit, "needs a credit", "", 0)
	_ = app.store.setSunoImportAudio(imps[1], sunoAudioFiled, "", filepath.Join(t.TempDir(), "moved.mp3"), 9)
	noTool := giveAudio(t, app, meter, imps[2], audioanalysis.Measurements{})
	meter.errs[noTool] = audioanalysis.ErrNoFFmpeg
	// Measured, but with no steady pulse and an ambiguous key.
	giveAudio(t, app, meter, imps[3], measured(90, 0.1, "D minor", 0.02, -14, 900, 0.2))

	failing := withProse(t, func(string) (string, error) { return "", errors.New("no AI provider is connected") })
	p, err := app.BuildSoundProfile(SoundProfileRequest{ArtistName: "Fog", UseModel: true, Songs: []SoundProfileSong{
		{ImportID: imps[0]}, {ImportID: imps[1]}, {ImportID: imps[2]}, {ImportID: imps[3]},
	}})
	if err != nil {
		t.Fatal(err)
	}
	states := []string{}
	for _, s := range p.Songs {
		states = append(states, s.Measurement.State)
		if s.Measurement.State != measureMeasured && s.Measurement.Measurements != nil {
			t.Errorf("%s has figures without a measurement", s.Key)
		}
	}
	if !reflect.DeepEqual(states, []string{measureNoAudio, measureMissingFile, measureNoTool, measureMeasured}) {
		t.Fatalf("states = %v", states)
	}
	if !strings.Contains(p.Songs[0].Measurement.Note, "download credit") ||
		!strings.Contains(p.Songs[1].Measurement.Note, "not there any more") ||
		!strings.Contains(p.Songs[2].Measurement.Note, "ffmpeg is not installed") {
		t.Errorf("notes = %q / %q / %q", p.Songs[0].Measurement.Note, p.Songs[1].Measurement.Note, p.Songs[2].Measurement.Note)
	}
	if len(p.Fallbacks) != 3 {
		t.Errorf("fallbacks = %v", p.Fallbacks)
	}
	// Only the measured song counts, and its unreliable tempo and key are
	// shown as left out, not averaged in.
	if p.Base.Measured != 1 {
		t.Errorf("measured = %d", p.Base.Measured)
	}
	tempo, _ := findNumber(p.Base, "tempoBpm")
	if tempo.N != 0 || !hasCites(tempo.Excluded, "S4") || !strings.Contains(tempo.Note, "no steady pulse") {
		t.Errorf("tempo = %+v", tempo)
	}
	if len(p.Base.Keys.Keys) != 0 || !hasCites(p.Base.Keys.Ambiguous, "S4") {
		t.Errorf("keys = %+v", p.Base.Keys)
	}
	if lufs, _ := findNumber(p.Base, "integratedLufs"); lufs.N != 1 || !hasCites(lufs.Cites, "S4") {
		t.Errorf("loudness = %+v", lufs)
	}
	// The model was asked, failed, and the text says it came from the evidence.
	if len(*failing) != 1 || p.Writing.Source != "evidence" || !strings.Contains(p.Writing.Fallback, "no AI provider") {
		t.Errorf("writing = %+v", p.Writing)
	}
	if strings.Contains(p.Writing.BaseStyle, "BPM") {
		t.Errorf("an unreliable tempo reached the style: %q", p.Writing.BaseStyle)
	}
	if !strings.Contains(p.Writing.BaseStyle, "ambient") {
		t.Errorf("base style = %q", p.Writing.BaseStyle)
	}

	// Nothing measurable at all: the profile still builds, from prompts.
	none, err := app.BuildSoundProfile(SoundProfileRequest{Songs: []SoundProfileSong{{ImportID: imps[0]}, {ImportID: imps[1]}}})
	if err != nil {
		t.Fatal(err)
	}
	if none.Base.Measured != 0 || !strings.Contains(strings.Join(none.Fallbacks, "\n"), "none is a measurement") {
		t.Errorf("fallbacks = %v", none.Fallbacks)
	}
	for _, n := range none.Base.Numbers {
		if n.Source == sourceAudio {
			t.Errorf("an audio figure with no audio: %+v", n)
		}
	}
}

func TestProfileReusesMeasurementsUntilTheFileChangesOrForce(t *testing.T) {
	app, meter, imps := fourSongs(t)
	req := twoAlbums(imps)
	if _, err := app.BuildSoundProfile(req); err != nil {
		t.Fatal(err)
	}
	if _, err := app.BuildSoundProfile(req); err != nil {
		t.Fatal(err)
	}
	for path, n := range meter.calls {
		if n != 1 {
			t.Errorf("%s measured %d times, want once", filepath.Base(path), n)
		}
	}
	m, err := app.MeasureSunoImport(imps[0], false)
	if err != nil || !m.Cached || m.Measurements == nil || m.Measurements.TempoBPM != 100 {
		t.Fatalf("cached = %+v, %v", m, err)
	}
	m, err = app.MeasureSunoImport(imps[0], true)
	if err != nil || m.Cached {
		t.Fatalf("forced = %+v, %v", m, err)
	}
	stored, _ := app.GetSunoImportMeasurements(imps)
	if len(stored) != 4 {
		t.Errorf("stored = %d", len(stored))
	}
}

func TestProfileModelTextCitesOnlyChosenSongsAndKeepsSourcesIntact(t *testing.T) {
	app, _, imps := fourSongs(t)
	before := map[string]SunoImport{}
	for _, id := range imps {
		imp, _ := app.GetSunoImport(id)
		before[id] = imp
	}
	// The songs are on an album already, as after the organize step.
	album := importAlbum(t, app, "Lake House", "Night Drives")
	if _, err := app.AssignSunoImport(imps[0], album.ID); err != nil {
		t.Fatal(err)
	}
	trackBefore, _ := app.ListTracks(album.ID)

	prompts := withProse(t, func(string) (string, error) {
		return "```json\n" + `{"baseStyle": "lofi tape warmth, 100–140 BPM", "baseRationale": [{"text": "Tape warmth in every prompt", "cites": ["S1", "[S2]", "S9"]}],
		 "albums": [{"key": "brass", "style": "brass section, brighter top", "rationale": [{"text": "Brighter, measured", "cites": ["S3"]}]}]}` + "\n```", nil
	})
	req := twoAlbums(imps)
	req.UseModel = true
	req.ArtistName = ""
	req.ArtistID = album.ArtistID
	req.Groups[0].AlbumID = album.ID
	p, err := app.BuildSoundProfile(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(*prompts) != 1 || !strings.Contains((*prompts)[0], "[S3] Brass One") ||
		!strings.Contains((*prompts)[0], "Measured from the audio: 140.0 BPM") {
		t.Fatalf("prompt = %v", *prompts)
	}
	if p.Writing.Source != "model" || p.Writing.BaseStyle != "lofi tape warmth, 100–140 BPM" {
		t.Fatalf("writing = %+v", p.Writing)
	}
	if n := p.Writing.BaseNotes[0]; n.Kind != "interpretation" || !hasCites(n.Cites, "S1", "S2") {
		t.Errorf("an unknown citation survived, or the kind is wrong: %+v", n)
	}
	// The album the model left out is written from the evidence, not missing.
	if len(p.Writing.Albums) != 2 || p.Writing.Albums[0].Key != "night" || p.Writing.Albums[0].Style == "" ||
		p.Writing.Albums[1].Style != "brass section, brighter top" {
		t.Errorf("albums = %+v", p.Writing.Albums)
	}

	// Editing changes the draft only.
	edited, err := app.SaveSoundProfileDraft(p.ID, "Lake House v1", ProfileDraft{
		BaseStyle: "lofi tape warmth, edited by hand",
		Albums:    []ProfileAlbumDraft{{Key: "night", Style: "night drive, slow"}, {Key: "brass", Style: "brass, bright"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if edited.Writing.BaseStyle != p.Writing.BaseStyle || edited.Draft.BaseStyle != "lofi tape warmth, edited by hand" || edited.Name != "Lake House v1" {
		t.Fatalf("edit = %+v / %+v", edited.Writing, edited.Draft)
	}
	if _, err := app.SaveSoundProfileDraft(p.ID, "", ProfileDraft{Albums: []ProfileAlbumDraft{{Key: "nope"}}}); err == nil {
		t.Error("a draft for an album the profile does not have was accepted")
	}

	// A rerun is a new version that sees the edited one and the direction,
	// and leaves it as it was.
	rerun, err := app.BuildSoundProfile(SoundProfileRequest{ParentID: p.ID, Refinement: "lean on the tape", UseModel: true})
	if err != nil {
		t.Fatal(err)
	}
	if rerun.Version != 2 || rerun.RootID != p.ID || rerun.ParentID != p.ID || len(rerun.Songs) != 4 ||
		rerun.ArtistID != album.ArtistID || rerun.Name != "Lake House v1" {
		t.Fatalf("rerun = v%d root %s parent %s songs %d artist %s name %q", rerun.Version, rerun.RootID,
			rerun.ParentID, len(rerun.Songs), rerun.ArtistID, rerun.Name)
	}
	if last := (*prompts)[len(*prompts)-1]; !strings.Contains(last, "edited by hand") || !strings.Contains(last, "lean on the tape") {
		t.Errorf("the rerun prompt lacks the edited version or the direction: %s", last)
	}
	old, _ := app.GetSoundProfile(p.ID)
	if old.Draft.BaseStyle != "lofi tape warmth, edited by hand" || old.Version != 1 {
		t.Errorf("the rerun changed the version it came from: %+v", old.Draft)
	}
	list, _ := app.ListSoundProfiles()
	if len(list) != 2 {
		t.Errorf("list = %+v", list)
	}

	// Applying writes the draft to the artist and albums, remembers what it
	// replaced, and makes the album that did not exist.
	artist, _ := app.GetArtist(album.ArtistID)
	artist.BaseStyle = "the old base"
	if _, err := app.SaveArtist(artist); err != nil {
		t.Fatal(err)
	}
	applied, err := app.ApplySoundProfile(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if applied.Status != "applied" || applied.Applied.PreviousBaseStyle != "the old base" || len(applied.Applied.Albums) != 2 {
		t.Fatalf("applied = %+v", applied.Applied)
	}
	artist, _ = app.GetArtist(album.ArtistID)
	if artist.BaseStyle != "lofi tape warmth, edited by hand" {
		t.Errorf("artist base = %q", artist.BaseStyle)
	}
	night, _ := app.GetAlbum(album.ID)
	if night.TechnicalStyle != "night drive, slow" {
		t.Errorf("night style = %q", night.TechnicalStyle)
	}
	brass := applied.Applied.Albums[1]
	if !brass.NewAlbum || brass.AlbumName != "Brass Hours" {
		t.Errorf("brass = %+v", brass)
	}
	if got, _ := app.GetAlbum(brass.AlbumID); got.ArtistID != album.ArtistID || got.TechnicalStyle != "brass, bright" {
		t.Errorf("brass album = %+v", got)
	}

	// And through all of it, Suno's originals and the track made from one are
	// exactly as they were.
	for _, id := range imps {
		after, _ := app.GetSunoImport(id)
		b := before[id]
		if after.Title != b.Title || after.Style != b.Style || after.NegativeStyle != b.NegativeStyle ||
			after.Lyrics != b.Lyrics || after.Raw != b.Raw || after.Seconds != b.Seconds {
			t.Errorf("import %s changed", id)
		}
	}
	trackAfter, _ := app.ListTracks(album.ID)
	if len(trackAfter) != len(trackBefore) || trackAfter[0].Prompt != trackBefore[0].Prompt ||
		trackAfter[0].Lyrics != trackBefore[0].Lyrics || trackAfter[0].Name != trackBefore[0].Name {
		t.Errorf("the track made from the import changed")
	}
}

func TestProfileApplyRefusesAnotherArtistsAlbumBeforeWriting(t *testing.T) {
	app, _, imps := fourSongs(t)
	other := importAlbum(t, app, "Someone Else", "Their Record")
	req := twoAlbums(imps)
	req.Groups[1].AlbumID = other.ID
	p, err := app.BuildSoundProfile(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.ApplySoundProfile(p.ID); err == nil || !strings.Contains(err.Error(), "belongs to Someone Else") {
		t.Fatalf("err = %v", err)
	}
	if _, ok := app.artistNamed("Lake House"); ok {
		t.Error("a refused apply made the artist anyway")
	}
	if got, _ := app.GetAlbum(other.ID); got.TechnicalStyle != "" {
		t.Errorf("a refused apply wrote %q", got.TechnicalStyle)
	}
}

func TestProfileRefusesBadRequests(t *testing.T) {
	app, _, imps := fourSongs(t)
	for name, req := range map[string]SoundProfileRequest{
		"no songs":      {},
		"unknown group": {Songs: []SoundProfileSong{{ImportID: imps[0], Group: "ghost"}}},
		"unnamed group": {Groups: []SoundProfileGroup{{Key: "g"}}, Songs: []SoundProfileSong{{ImportID: imps[0], Group: "g"}}},
		"unknown song":  {Songs: []SoundProfileSong{{ImportID: "sunoimp_nope"}}},
		"unknown album": {Groups: []SoundProfileGroup{{Key: "g", AlbumID: "alb_nope"}}, Songs: []SoundProfileSong{{ImportID: imps[0], Group: "g"}}},
	} {
		if _, err := app.BuildSoundProfile(req); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if list, _ := app.ListSoundProfiles(); len(list) != 0 {
		t.Errorf("a refused build stored %d profiles", len(list))
	}
}

func TestPromptTermsAndStatedTempoKey(t *testing.T) {
	got := promptTerms(`Lo-fi Tape Hiss., lo-fi tape hiss; "Warm" bass | 104 BPM
night`)
	// Case, spacing and end punctuation fold together; a quote inside a
	// phrase is kept, only its ends are trimmed.
	if !reflect.DeepEqual(got, []string{"lo-fi tape hiss", "warm\" bass", "104 bpm", "night"}) {
		t.Errorf("terms = %q", got)
	}
	if bpm, key := promptTempoKey(exactStyle); bpm != 104 || key != "Ab major" {
		t.Errorf("stated = %v %q", bpm, key)
	}
	if bpm, key := promptTempoKey("ambient drone"); bpm != 0 || key != "" {
		t.Errorf("stated = %v %q", bpm, key)
	}
	// Three of five songs is most of them, but when all three are one album's
	// the phrase is that album's, not the artist's.
	five := []profileTrack{
		{Key: "S1", Group: "a", Style: "brass, tape"}, {Key: "S2", Group: "a", Style: "brass, tape"},
		{Key: "S3", Group: "a", Style: "brass"}, {Key: "S4", Group: "b", Style: "tape, synth"},
		{Key: "S5", Group: "b", Style: "synth"},
	}
	base := readSet(five)
	if len(base.Terms) != 1 || base.Terms[0].Term != "tape" {
		t.Errorf("base terms = %+v, want only tape (in both albums)", base.Terms)
	}
	albumA := compareAlbum("a", "A", "", readSet(five[:3]), base)
	if len(albumA.Distinct) != 1 || albumA.Distinct[0].Term != "brass" || !hasCites(albumA.Distinct[0].Cites, "S1", "S2", "S3") {
		t.Errorf("album a distinct = %+v", albumA.Distinct)
	}
	// A single song shares everything with itself.
	one := readSet([]profileTrack{{Key: "S1", Style: "a, b"}})
	if len(one.Terms) != 2 {
		t.Errorf("single-song terms = %+v", one.Terms)
	}
}
