package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"aimusicmaker/internal/mcpclient"
)

// liveImportTools is the tools the import calls, exactly as Suno's server
// (5fa774a) listed them on 2026-11-26 — testdata/suno-import-tools.json was
// written from that tools/list, not typed in.
func liveImportTools(t *testing.T) []mcpclient.Tool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "suno-import-tools.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Tools []mcpclient.Tool `json:"tools"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture.Tools
}

type importCall struct {
	name string
	args map[string]any
}

// importFake answers the library tools in the shapes the live server answered
// them on 2026-11-26: items without metadata.lyrics, audio-retrieve with
// them, a not_found refusal for an id that is not the account's, and
// audio-download wanting a credit. Every call is checked against the tool's
// listed schema, which Suno enforces (additionalProperties: false).
type importFake struct {
	mu        sync.Mutex
	tools     []mcpclient.Tool
	songs     map[string]map[string]any
	failures  map[string]error
	free      map[string]bool
	order     []string
	calls     []importCall
	confirmed int
	// listAnswer, when set, is what the song listings answer instead.
	listAnswer map[string]any
	files      *httptest.Server
	covers     *httptest.Server
}

func newImportFake(t *testing.T) *importFake {
	f := &importFake{tools: liveImportTools(t), songs: map[string]map[string]any{},
		failures: map[string]error{}, free: map[string]bool{}}
	f.files = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		fmt.Fprint(w, "ID3-not-really-an-mp3-"+r.URL.Path)
	}))
	f.covers = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		fmt.Fprint(w, "\xff\xd8not-really-a-jpeg"+r.URL.Path)
	}))
	t.Cleanup(f.files.Close)
	t.Cleanup(f.covers.Close)
	return f
}

// song adds a finished song to the fake library, shaped as audio-retrieve
// answered for a real one, with lyrics.
func (f *importFake) song(id, title, style, lyrics string) map[string]any {
	s := map[string]any{
		"id": id, "title": title, "status": "complete", "error": nil,
		"created_at":            "2026-11-25T00:35:56Z",
		"song_url":              "https://suno.com/song/" + id,
		"cover_image_url":       f.covers.URL + "/image_" + id + ".jpeg",
		"cover_image_large_url": f.covers.URL + "/image_large_" + id + ".jpeg",
		"handle":                "runmcp", "visibility": "private",
		"metadata": map[string]any{"description": nil, "duration": 359.8, "lyrics": lyrics,
			"model": "v6", "style": style, "type": "generate"},
	}
	f.songs[id] = s
	f.order = append(f.order, id)
	return s
}

func (f *importFake) ListTools(context.Context) ([]mcpclient.Tool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, importCall{name: "tools/list"})
	return f.tools, nil
}

func (f *importFake) CallTool(_ context.Context, name string, args any) (mcpclient.ToolResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	in, _ := args.(map[string]any)
	f.calls = append(f.calls, importCall{name: name, args: in})
	var declared map[string]bool
	listed := false
	for _, tool := range f.tools {
		if tool.Name == name {
			declared, listed = declaredInputs(tool.InputSchema), true
		}
	}
	if !listed {
		return mcpclient.ToolResult{}, fmt.Errorf("unknown tool %s", name)
	}
	for arg := range in {
		if declared != nil && !declared[arg] {
			return mcpclient.ToolResult{}, &mcpclient.ToolError{Tool: name,
				Text: fmt.Sprintf("unknown argument %q: %s takes only its declared arguments", arg, name)}
		}
	}
	id, _ := in["id"].(string)
	switch name {
	case "account-usage":
		return result(map[string]any{"suno_account": map[string]any{
			"credits_remaining": 2180, "download_credits_remaining": 7 - f.confirmed,
			"plan": map[string]any{"name": "Pro Plan"}}}), nil
	case "audio-retrieve":
		if err := f.failures[id]; err != nil {
			return mcpclient.ToolResult{}, err
		}
		song, ok := f.songs[id]
		if !ok {
			// The live server's own refusal for an id it does not know.
			return mcpclient.ToolResult{}, &mcpclient.ToolError{Tool: name,
				Text: `{"error":"audio not found","code":"not_found"}`}
		}
		return result(song), nil
	case "audio-download":
		if in["confirm"] != true && !f.free[id] {
			return result(map[string]any{"status": "requires_credit", "format": "mp3", "credits_remaining": 7 - f.confirmed,
				"message": "Downloading this song uses one of the user's suno.com download credits. Ask them first, then call again with confirm: true."}), nil
		}
		if in["confirm"] == true {
			f.confirmed++
		}
		return result(map[string]any{"status": "ready", "url": f.files.URL + "/" + id + ".mp3"}), nil
	case "library-list", "library-search", "playlists-list-clips":
		if f.listAnswer != nil {
			return result(f.listAnswer), nil
		}
		items := []map[string]any{}
		for _, sid := range f.order {
			item := map[string]any{}
			for k, v := range f.songs[sid] {
				item[k] = v
			}
			// Listings leave the lyrics out, as they do through MCP.
			meta := map[string]any{}
			for k, v := range f.songs[sid]["metadata"].(map[string]any) {
				if k != "lyrics" {
					meta[k] = v
				}
			}
			item["metadata"] = meta
			items = append(items, item)
		}
		next := ""
		if in["cursor"] == nil {
			next = "page-2"
		}
		return result(map[string]any{"items": items, "next_cursor": next}), nil
	// The live shapes: each list under its own name, workspaces paged by a
	// page-number cursor, playlists in one answer with no cursor.
	case "workspaces-list":
		if in["cursor"] == "2" {
			return result(map[string]any{"workspaces": []map[string]any{
				{"id": "ws-2", "name": "chillwave", "clip_count": 60, "description": ""}}}), nil
		}
		return result(map[string]any{"next_cursor": "2", "workspaces": []map[string]any{
			{"id": "ws-1", "name": "Primlocked", "clip_count": 25, "description": ""}}}), nil
	case "playlists-list":
		return result(map[string]any{"playlists": []map[string]any{
			{"id": "pl-1", "name": "Deep Vibes Vol 1.", "clip_count": 10, "visibility": "public",
				"playlist_url": "https://suno.com/playlist/pl-1"}}}), nil
	}
	return mcpclient.ToolResult{}, fmt.Errorf("unexpected tool %s", name)
}

func (f *importFake) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c.name == name {
			n++
		}
	}
	return n
}

func (f *importFake) last(name string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i].name == name {
			return f.calls[i].args
		}
	}
	return nil
}

func importAlbum(t *testing.T, app *App, artistName, albumName string) Album {
	t.Helper()
	artist, err := app.SaveArtist(Artist{Name: artistName, Inspirations: []Inspiration{}})
	if err != nil {
		t.Fatal(err)
	}
	album, err := app.SaveAlbum(Album{ArtistID: artist.ID, Name: albumName})
	if err != nil {
		t.Fatal(err)
	}
	return album
}

const (
	clipA = "90f22df3-f1b6-4f34-af9f-380117414b70"
	clipB = "bc0f1fe3-2c6d-43fa-a4a1-ceb9b923cde2"
	clipC = "ec64c4f2-a3b8-4f00-98a5-7656bbfc896f"
)

// A style prompt the way Suno keeps one: long, punctuated, non-ASCII, and
// at its 1000-character limit — anything trimmed or re-encoded would show.
var exactStyle = clip(strings.Repeat(`deep minimal house, 104 BPM, Ab major — "sauna stones" hiss, café tape warmth; `, 20), 1000)

func TestSunoImportKeepsSunoMetadataExactlyThroughAssignment(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	lyrics := "[Verse]\n  steam on the water,  \n\n[Chorus]\nÅ, nattsol — stay\n"
	song := suno.song(clipA, "Sauna Smoke Over the Lake", exactStyle, lyrics)
	song["cover_audio_id"] = clipB
	song["metadata"].(map[string]any)["negative_style"] = "no trap hats"

	report, err := app.ImportSunoSongs([]string{strings.ToUpper(clipA)}, SunoImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.Imported != 1 || report.Items[0].Outcome != sunoImported || report.Items[0].AudioState != sunoAudioNone {
		t.Fatalf("report = %+v", report)
	}
	imp, err := app.GetSunoImport(report.Items[0].ImportID)
	if err != nil {
		t.Fatal(err)
	}
	if imp.Source != "suno" || imp.ClipID != clipA || imp.Title != "Sauna Smoke Over the Lake" ||
		imp.Style != exactStyle || imp.Lyrics != lyrics || imp.NegativeStyle != "no trap hats" ||
		imp.Model != "v6" || imp.Kind != "generate" || imp.Seconds != 359.8 ||
		imp.SourceCreatedAt != "2026-11-25T00:35:56Z" || imp.SongURL != "https://suno.com/song/"+clipA ||
		imp.Handle != "runmcp" || imp.Visibility != "private" {
		t.Fatalf("import lost something: %+v", imp)
	}
	if len(imp.MadeFrom) != 1 || imp.MadeFrom[0] != "cover:"+clipB {
		t.Errorf("madeFrom = %v", imp.MadeFrom)
	}
	// Suno's whole answer, byte for byte.
	want, _ := json.Marshal(song)
	if imp.Raw != string(want) {
		t.Errorf("raw = %s\nwant %s", imp.Raw, want)
	}
	if imp.CoverFile == "" || imp.ArtworkURL == "" || !strings.Contains(imp.CoverURL, "image_large_") {
		t.Errorf("cover not kept: file=%q url=%q", imp.CoverFile, imp.CoverURL)
	}
	if dir, _ := artworkDir(); dir != "" {
		if _, err := os.Stat(filepath.Join(dir, imp.CoverFile)); err != nil {
			t.Errorf("cover file: %v", err)
		}
	}

	// Onto two albums of two artists, as two tracks with Suno's words exactly.
	one := importAlbum(t, app, "Lakeside", "Midsummer")
	two := importAlbum(t, app, "Sauna Club", "Steam")
	if _, err := app.AssignSunoImport(imp.ID, one.ID); err != nil {
		t.Fatal(err)
	}
	imp, err = app.AssignSunoImport(imp.ID, two.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(imp.Tracks) != 2 {
		t.Fatalf("tracks = %+v", imp.Tracks)
	}
	for _, it := range imp.Tracks {
		track, err := app.GetTrack(it.TrackID)
		if err != nil {
			t.Fatal(err)
		}
		if track.Name != imp.Title || track.Prompt != exactStyle || track.Lyrics != lyrics ||
			track.TargetSeconds != 360 || track.SunoImportID != imp.ID {
			t.Errorf("track = %+v", track)
		}
		if !strings.Contains(track.Notes, "Imported from Suno") || !strings.Contains(track.Notes, clipA) {
			t.Errorf("notes lack provenance: %q", track.Notes)
		}
	}
	// Again onto the first: nothing new.
	if again, err := app.AssignSunoImport(imp.ID, one.ID); err != nil || len(again.Tracks) != 2 {
		t.Fatalf("reassign = %d tracks, %v", len(again.Tracks), err)
	}
	if tracks, _ := app.ListTracks(one.ID); len(tracks) != 1 {
		t.Errorf("album has %d tracks, want 1", len(tracks))
	}

	// The producer rewrites a track; the import's original stays as Suno had it.
	track, _ := app.GetTrack(imp.Tracks[0].TrackID)
	track.Prompt, track.Lyrics, track.Name = "rewritten", "new words", "Renamed"
	if _, err := app.SaveTrack(track); err != nil {
		t.Fatal(err)
	}
	after, _ := app.GetSunoImport(imp.ID)
	if after.Style != exactStyle || after.Lyrics != lyrics || after.Title != "Sauna Smoke Over the Lake" {
		t.Errorf("editing a track changed the import: %+v", after)
	}
	if after.Tracks[0].TrackName != "Renamed" {
		t.Errorf("assignment should follow the track: %+v", after.Tracks[0])
	}
}

func TestSunoImportTwiceIsANoOp(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "One", "style one", "")

	first, err := app.ImportSunoSongs([]string{clipA, clipA, " " + clipA + " "}, SunoImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 1 || first.Imported != 1 {
		t.Fatalf("one id given three times = %+v", first)
	}
	second, err := app.ImportSunoSongs([]string{clipA}, SunoImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if second.Already != 1 || second.Items[0].Outcome != sunoAlready || second.Items[0].ImportID != first.Items[0].ImportID {
		t.Fatalf("second = %+v", second)
	}
	if n := suno.count("audio-retrieve"); n != 1 {
		t.Errorf("audio-retrieve called %d times, want once: a repeat reads nothing", n)
	}
	imports, _ := app.ListSunoImports()
	if len(imports) != 1 {
		t.Fatalf("%d imports, want 1", len(imports))
	}
	// Even straight at the store, the clip is unique.
	dup := imports[0]
	dup.ID = newID("sunoimp")
	if inserted, err := app.store.insertSunoImport(dup); err != nil || inserted {
		t.Errorf("second row for one clip: inserted=%v err=%v", inserted, err)
	}

	// Into an album on import, twice: still one track there.
	album := importAlbum(t, app, "Lakeside", "Midsummer")
	for i := 0; i < 2; i++ {
		if _, err := app.ImportSunoSongs([]string{clipA}, SunoImportOptions{AlbumID: album.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if tracks, _ := app.ListTracks(album.ID); len(tracks) != 1 {
		t.Errorf("album has %d tracks after two imports into it, want 1", len(tracks))
	}
}

func TestSunoImportReportsEachSongOnItsOwn(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "Good", "style", "words")
	suno.song(clipB, "Still Going", "style", "")["status"] = "streaming"
	failed := suno.song(clipC, "Broken", "style", "")
	failed["status"], failed["error"] = "error", map[string]any{"message": "content policy"}
	refused := "11111111-2222-4333-8444-555555555555"
	suno.failures[refused] = &mcpclient.ToolError{Tool: "audio-retrieve", Text: "500 upstream exploded"}
	missing := "00000000-0000-4000-8000-000000000000"

	report, err := app.ImportSunoSongs([]string{missing, clipA, "not-an-id", clipB, clipC, refused}, SunoImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range report.Items {
		got[it.ClipID] = it.Outcome
		if it.Outcome != sunoImported && it.Message == "" {
			t.Errorf("%s: %s without a reason", it.ClipID, it.Outcome)
		}
	}
	want := map[string]string{missing: sunoUnavailable, clipA: sunoImported, "not-an-id": sunoImportFail,
		clipB: sunoUnavailable, clipC: sunoUnavailable, refused: sunoImportFail}
	for id, outcome := range want {
		if got[id] != outcome {
			t.Errorf("%s = %q, want %q", id, got[id], outcome)
		}
	}
	// In the order given, so the page can line them up with the selection.
	if report.Items[1].ClipID != clipA || report.Items[2].ClipID != "not-an-id" {
		t.Errorf("order = %+v", report.Items)
	}
	if report.Imported != 1 || report.Unavailable != 3 || report.Failed != 2 {
		t.Errorf("counts = %+v", report)
	}
	if !strings.Contains(report.Items[4].Message, "content policy") {
		t.Errorf("Suno's reason lost: %q", report.Items[4].Message)
	}
	imports, _ := app.ListSunoImports()
	if len(imports) != 1 || imports[0].ClipID != clipA {
		t.Errorf("imports = %+v, want only the good one", imports)
	}

	// The failures can be tried again later; the one imported is not repeated.
	suno.songs[clipB]["status"] = "complete"
	again, _ := app.ImportSunoSongs([]string{clipA, clipB}, SunoImportOptions{})
	if again.Already != 1 || again.Imported != 1 {
		t.Errorf("retry = %+v", again)
	}
}

func TestSunoImportSpendsOnlyApprovedDownloadCredits(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "First", "style", "")
	suno.song(clipB, "Second", "style", "")

	// Audio asked for, no credits approved: asked, and nothing confirmed.
	report, err := app.ImportSunoSongs([]string{clipA, clipB}, SunoImportOptions{Audio: true})
	if err != nil {
		t.Fatal(err)
	}
	if suno.confirmed != 0 || report.CreditsSpent != 0 {
		t.Fatalf("spent %d credits without approval", suno.confirmed)
	}
	for _, it := range report.Items {
		if it.Outcome != sunoImported || it.AudioState != sunoAudioNeedsCredit || !strings.Contains(it.Message, "download credit") {
			t.Errorf("item = %+v", it)
		}
	}
	if !report.Before.Reported || !report.After.Reported {
		t.Errorf("balance not read either side: %+v / %+v", report.Before, report.After)
	}
	if _, err := app.ImportSunoSongs([]string{clipA}, SunoImportOptions{Audio: true, SpendDownloadCredits: true}); err == nil {
		t.Error("approval with no count was accepted")
	}

	// One credit approved for two songs: one is downloaded, the other waits.
	report, err = app.ImportSunoSongs([]string{clipA, clipB}, SunoImportOptions{Audio: true, SpendDownloadCredits: true, MaxDownloadCredits: 1})
	if err != nil {
		t.Fatal(err)
	}
	if suno.confirmed != 1 || report.CreditsSpent != 1 || report.AudioAdded != 1 || report.Already != 1 {
		t.Fatalf("one approved credit: confirmed=%d report=%+v", suno.confirmed, report)
	}
	var withAudio SunoImport
	imports, _ := app.ListSunoImports()
	for _, imp := range imports {
		if imp.AudioState == sunoAudioFiled {
			withAudio = imp
		} else if imp.AudioState != sunoAudioNeedsCredit {
			t.Errorf("%s audio = %s", imp.Title, imp.AudioState)
		}
	}
	root, _ := app.musicRoot()
	if withAudio.AudioPath == "" || !strings.HasPrefix(withAudio.AudioPath, filepath.Join(root, sunoImportFolder)) {
		t.Fatalf("audio at %q, want under %s", withAudio.AudioPath, filepath.Join(root, sunoImportFolder))
	}

	// Asking again for the one that has its audio spends nothing more.
	if _, err := app.ImportSunoSongs([]string{withAudio.ClipID}, SunoImportOptions{Audio: true, SpendDownloadCredits: true, MaxDownloadCredits: 5}); err != nil {
		t.Fatal(err)
	}
	if suno.confirmed != 1 {
		t.Errorf("re-import downloaded again: %d credits", suno.confirmed)
	}

	// Assigned, its audio is the track's take, filed by clip.
	album := importAlbum(t, app, "Lakeside", "Midsummer")
	imp, err := app.AssignSunoImport(withAudio.ID, album.ID)
	if err != nil {
		t.Fatal(err)
	}
	track, _ := app.GetTrack(imp.Tracks[0].TrackID)
	if len(track.Files) != 1 || track.Files[0].SunoClip != withAudio.ClipID || !track.Files[0].Chosen {
		t.Errorf("track files = %+v", track.Files)
	}
}

func TestSunoImportTakesAFreeDownloadForNothing(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "Already Downloaded", "style", "")
	suno.free[clipA] = true

	report, err := app.ImportSunoSongs([]string{clipA}, SunoImportOptions{Audio: true})
	if err != nil {
		t.Fatal(err)
	}
	it := report.Items[0]
	if it.AudioState != sunoAudioFiled || it.CreditSpent || suno.confirmed != 0 {
		t.Errorf("item = %+v confirmed=%d", it, suno.confirmed)
	}
	if args := suno.last("audio-download"); args["confirm"] != nil || args["format"] != "mp3" {
		t.Errorf("audio-download args = %v", args)
	}
}

func TestSunoImportReusesATakeAlreadyFiled(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "Static", "style", "")
	// The song was made by an album run here and filed under its clip.
	album, tracks := sunoAlbum(t, app, "Static")
	src := filepath.Join(t.TempDir(), "take.mp3")
	if err := os.WriteFile(src, []byte("ID3-take"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.importTrackFile(tracks[0].ID, src, "", clipA); err != nil {
		t.Fatal(err)
	}

	report, err := app.ImportSunoSongs([]string{clipA}, SunoImportOptions{Audio: true, SpendDownloadCredits: true, MaxDownloadCredits: 3})
	if err != nil {
		t.Fatal(err)
	}
	if suno.count("audio-download") != 0 || suno.confirmed != 0 {
		t.Errorf("downloaded a song already here")
	}
	imp, _ := app.GetSunoImport(report.Items[0].ImportID)
	if imp.AudioState != sunoAudioFiled || len(imp.Tracks) != 1 || imp.Tracks[0].AlbumID != album.ID {
		t.Errorf("import = %+v", imp)
	}
	// Assigning it to the album it is on already makes no copy.
	if _, err := app.AssignSunoImport(imp.ID, album.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := app.ListTracks(album.ID); len(got) != 1 || len(got[0].Files) != 1 {
		t.Errorf("album = %+v", got)
	}
}

func TestSunoRecordingFillsInAnImportsAudio(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "Sauna Smoke", "style", "")
	report, _ := app.ImportSunoSongs([]string{clipA}, SunoImportOptions{Audio: true})
	album := importAlbum(t, app, "Lakeside", "Midsummer")
	imp, err := app.AssignSunoImport(report.Items[0].ImportID, album.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Renamed here, so a title match would miss it; the clip finds it.
	track, _ := app.GetTrack(imp.Tracks[0].TrackID)
	track.Name = "Sauna Smoke (album edit)"
	if _, err := app.SaveTrack(track); err != nil {
		t.Fatal(err)
	}
	out, err := app.captureSunoPlay(SunoPlay{ClipID: clipA, Title: "Sauna Smoke"}, func(dest string) error {
		return os.WriteFile(dest, []byte("RIFF\x00\x00\x00\x00WAVEfmt "), 0o644)
	})
	if err != nil || out.Outcome != "filed" || out.TrackID != track.ID {
		t.Fatalf("capture = %+v, %v", out, err)
	}
	after, _ := app.GetSunoImport(imp.ID)
	if after.AudioState != sunoAudioFiled || after.AudioPath == "" {
		t.Errorf("import audio = %s %q", after.AudioState, after.AudioPath)
	}
}

func TestSunoBrowseSendsOnlyWhatTheLiveSchemaDeclares(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "One", "style a", "secret words")
	suno.song(clipB, "Two", "style b", "")
	if _, err := app.ImportSunoSongs([]string{clipB}, SunoImportOptions{}); err != nil {
		t.Fatal(err)
	}

	page, err := app.BrowseSunoLibrary(SunoBrowseQuery{Visibility: "private", Liked: true, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	if page.Tool != "library-list" || page.NextCursor != "page-2" || len(page.Songs) != 2 {
		t.Fatalf("page = %+v", page)
	}
	if args := suno.last("library-list"); args["limit"] != 50 || args["visibility"] != "private" || args["liked"] != true {
		t.Errorf("library-list args = %v", args)
	}
	if page.Songs[0].ImportID != "" || page.Songs[1].ImportID == "" {
		t.Errorf("imported marks = %q %q", page.Songs[0].ImportID, page.Songs[1].ImportID)
	}
	if page.Songs[0].Style != "style a" || page.Songs[0].Seconds != 359.8 {
		t.Errorf("song = %+v", page.Songs[0])
	}

	if page, err = app.BrowseSunoLibrary(SunoBrowseQuery{Text: "sauna", WorkspaceID: "ws-1", Cursor: "page-2"}); err != nil || page.Tool != "library-search" {
		t.Fatalf("search = %+v %v", page, err)
	}
	if args := suno.last("library-search"); args["query"] != "sauna" || args["workspace_id"] != "ws-1" || args["cursor"] != "page-2" {
		t.Errorf("library-search args = %v", args)
	}
	// A playlist takes only its id and paging.
	if page, err = app.BrowseSunoLibrary(SunoBrowseQuery{PlaylistID: "pl-1", Text: "ignored", Visibility: "public"}); err != nil || page.Tool != "playlists-list-clips" {
		t.Fatalf("playlist = %+v %v", page, err)
	}
	args := suno.last("playlists-list-clips")
	keys := []string{}
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != "id,limit" {
		t.Errorf("playlists-list-clips args = %v", args)
	}

	collections, err := app.ListSunoCollections()
	if err != nil || len(collections.Workspaces) != 2 || collections.Workspaces[0].Name != "Primlocked" ||
		collections.Workspaces[1].ID != "ws-2" ||
		len(collections.Playlists) != 1 || collections.Playlists[0].Count != 10 {
		t.Errorf("collections = %+v %v", collections, err)
	}
}

func TestSunoBrowseFollowsASchemaThatChanged(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "One", "style", "")

	// Suno drops `liked` from library-list: the browse goes on without it
	// rather than being refused for an unknown argument.
	for i, tool := range suno.tools {
		if tool.Name == "library-list" {
			var schema map[string]any
			_ = json.Unmarshal(tool.InputSchema, &schema)
			delete(schema["properties"].(map[string]any), "liked")
			suno.tools[i].InputSchema, _ = json.Marshal(schema)
		}
	}
	if _, err := app.BrowseSunoLibrary(SunoBrowseQuery{Liked: true}); err != nil {
		t.Fatalf("browse with a dropped argument: %v", err)
	}
	if _, sent := suno.last("library-list")["liked"]; sent {
		t.Error("sent an argument the live schema no longer declares")
	}

	// Suno stops offering audio-retrieve: the import says so before reading
	// anything, rather than failing every song the same way.
	kept := suno.tools[:0]
	for _, tool := range suno.tools {
		if tool.Name != "audio-retrieve" {
			kept = append(kept, tool)
		}
	}
	suno.tools = kept
	// The stored list is fresh, so make it stale for the read to happen.
	_, _ = app.updateMCPServer(sunoServerID, func(r *mcpServerRecord) { r.ToolsAt = "2000-01-01T00:00:00Z" })
	_, err := app.ImportSunoSongs([]string{clipA}, SunoImportOptions{})
	if err == nil || !strings.Contains(err.Error(), "audio-retrieve") {
		t.Errorf("err = %v, want it to name the missing tool", err)
	}
}

func TestSunoAlbumRunLeavesImportedTracksAlone(t *testing.T) {
	app := newTestApp(t)
	imports := newImportFake(t)
	withFakeSuno(t, imports)
	imports.song(clipA, "From Suno", "style", "")
	report, _ := app.ImportSunoSongs([]string{clipA}, SunoImportOptions{})
	album, _ := sunoAlbum(t, app, "Written Here")
	if _, err := app.AssignSunoImport(report.Items[0].ImportID, album.ID); err != nil {
		t.Fatal(err)
	}

	suno := newFakeSuno(t)
	withFakeSuno(t, suno)
	if _, err := app.StartSunoAlbumRun(album.ID, SunoRunOptions{}); err != nil {
		t.Fatal(err)
	}
	waitForRun(t, app, album.ID)
	if len(suno.created) != 1 || suno.created[0]["title"] != "Written Here" {
		t.Errorf("made %v, want only the track written here", suno.created)
	}
}

// The producer saw two songs where Suno had hundreds: nothing in Suno's
// answer may be lost to a shape this app does not read, and a song Suno has
// not finished is marked, not offered.
func TestSunoBrowseNeverReadsAnUnknownAnswerAsAnEmptyLibrary(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.listAnswer = map[string]any{"songs": []map[string]any{{"id": clipA}}, "next_cursor": ""}
	if page, err := app.BrowseSunoLibrary(SunoBrowseQuery{}); err == nil {
		t.Fatalf("an answer with no song list read as %+v", page)
	}
	// A real empty library is still an empty page.
	suno.listAnswer = map[string]any{"items": []map[string]any{}}
	page, err := app.BrowseSunoLibrary(SunoBrowseQuery{})
	if err != nil || len(page.Songs) != 0 || page.NextCursor != "" {
		t.Fatalf("empty library = %+v, %v", page, err)
	}
}

func TestSunoBrowseMarksSongsWithNoAudioYetUnavailable(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "Done", "style a", "")
	suno.song(clipB, "Still Going", "style b", "")["status"] = "streaming"
	broken := suno.song(clipC, "Broken", "style c", "")
	broken["status"], broken["error"] = "error", map[string]any{"message": "moderation"}

	page, err := app.BrowseSunoLibrary(SunoBrowseQuery{})
	if err != nil || len(page.Songs) != 3 {
		t.Fatalf("page = %+v, %v", page, err)
	}
	got := map[string]SunoLibraryMatch{}
	for _, s := range page.Songs {
		got[s.ClipID] = s.Library
	}
	if got[clipA].State != sunoMatchNew {
		t.Errorf("finished song = %+v", got[clipA])
	}
	if got[clipB].State != sunoMatchUnavailable || !strings.Contains(got[clipB].Note, "streaming") {
		t.Errorf("unfinished song = %+v", got[clipB])
	}
	if got[clipC].State != sunoMatchUnavailable || !strings.Contains(got[clipC].Note, "could not make") {
		t.Errorf("failed song = %+v", got[clipC])
	}
}
