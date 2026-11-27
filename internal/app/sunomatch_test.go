package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// browseOne lists the fake library and answers the song with this clip.
func browseOne(t *testing.T, app *App, clipID string) SunoSong {
	t.Helper()
	page, err := app.BrowseSunoLibrary(SunoBrowseQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range page.Songs {
		if s.ClipID == clipID {
			return s
		}
	}
	t.Fatalf("%s is not in the page", clipID)
	return SunoSong{}
}

func setSeconds(song map[string]any, seconds float64) {
	song["metadata"].(map[string]any)["duration"] = seconds
}

// legacyTake files a take with no clip — one imported by hand, or from before
// clips were kept — and gives it a length.
func legacyTake(t *testing.T, app *App, trackID string, seconds int) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "take.mp3")
	if err := os.WriteFile(src, []byte("ID3-legacy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.importTrackFile(trackID, src, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := app.store.db.Exec(`UPDATE track_files SET seconds = ? WHERE track_id = ? AND suno_clip = ''`,
		seconds, trackID); err != nil {
		t.Fatal(err)
	}
}

func tableCount(t *testing.T, app *App, table string) int {
	t.Helper()
	var n int
	if err := app.store.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A song made here with "Create via Suno MCP" and downloaded is a take on its
// track already: the browser says so, by its clip.
func TestSunoBrowseKnowsSongsMadeHereAndDownloaded(t *testing.T) {
	app := newTestApp(t)
	run := newFakeSuno(t)
	withFakeSuno(t, run)
	album, tracks := sunoAlbum(t, app, "Static")
	if _, err := app.StartSunoAlbumRun(album.ID, SunoRunOptions{Download: true}); err != nil {
		t.Fatal(err)
	}
	made := waitForRun(t, app, album.ID).Tracks[0].Clips
	if len(made) != 2 {
		t.Fatalf("clips = %+v", made)
	}

	lib := newImportFake(t)
	withFakeSuno(t, lib)
	// Suno lists them under the title the run sent; the producer has since
	// renamed the track here, which an id match does not care about.
	lib.song(made[0].ID, "Static", "lo-fi tape hiss, 80 BPM", "")
	lib.song(made[1].ID, "Static", "lo-fi tape hiss, 80 BPM", "")
	lib.song(clipC, "Something Else Entirely", "polka", "")
	tracks[0].Name = "Static (album version)"
	if _, err := app.SaveTrack(tracks[0]); err != nil {
		t.Fatal(err)
	}

	for _, c := range made {
		got := browseOne(t, app, c.ID).Library
		if got.State != sunoMatchInLibrary || got.By != sunoByTake || !got.HasAudio ||
			len(got.Tracks) != 1 || got.Tracks[0].TrackID != tracks[0].ID || !got.Tracks[0].HasTake {
			t.Errorf("%s = %+v", c.ID, got)
		}
	}
	if got := browseOne(t, app, clipC).Library; got.State != sunoMatchNew {
		t.Errorf("unrelated song = %+v", got)
	}
}

// A run that never downloaded still made the track's songs. The clips are
// kept as Suno names them, so they are in the library without their audio —
// and importing one later puts the import on that track rather than leaving
// it to be organized into a second copy.
func TestSunoBrowseKnowsSongsMadeHereNeverDownloaded(t *testing.T) {
	app := newTestApp(t)
	run := newFakeSuno(t)
	withFakeSuno(t, run)
	album, tracks := sunoAlbum(t, app, "Night Drive")
	if _, err := app.StartSunoAlbumRun(album.ID, SunoRunOptions{}); err != nil {
		t.Fatal(err)
	}
	made := waitForRun(t, app, album.ID).Tracks[0].Clips
	if len(made) != 2 || run.confirmed != 0 {
		t.Fatalf("clips = %+v confirmed = %d", made, run.confirmed)
	}

	lib := newImportFake(t)
	withFakeSuno(t, lib)
	lib.song(made[0].ID, "Night Drive", "lo-fi tape hiss, 80 BPM", "[Verse]\nstatic on the line")
	got := browseOne(t, app, made[0].ID).Library
	if got.State != sunoMatchInLibrary || got.By != sunoByRun || got.HasAudio ||
		len(got.Tracks) != 1 || got.Tracks[0].TrackID != tracks[0].ID {
		t.Fatalf("made here = %+v", got)
	}

	report, err := app.ImportSunoSongs([]string{made[0].ID}, SunoImportOptions{})
	if err != nil || report.Imported != 1 {
		t.Fatalf("import = %+v %v", report, err)
	}
	imp, _ := app.GetSunoImport(report.Items[0].ImportID)
	if len(imp.Tracks) != 1 || imp.Tracks[0].TrackID != tracks[0].ID {
		t.Errorf("import tracks = %+v", imp.Tracks)
	}
	// Putting it on the album it is on already makes no second track.
	if _, err := app.AssignSunoImport(imp.ID, album.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := app.ListTracks(album.ID); len(list) != 1 || list[0].Prompt != "lo-fi tape hiss, 80 BPM" {
		t.Errorf("album = %+v", list)
	}
	if got := browseOne(t, app, made[0].ID).Library; got.State != sunoMatchInLibrary || got.By != sunoByImport || !got.Imported {
		t.Errorf("after import = %+v", got)
	}
}

// A song made on suno.com and imported before is in the library by its
// import, on the album it was assigned to; importing it again changes nothing.
func TestSunoBrowseKnowsSunoSongsImportedBefore(t *testing.T) {
	app := newTestApp(t)
	lib := newImportFake(t)
	withFakeSuno(t, lib)
	lib.song(clipA, "Sauna Smoke Over the Lake", exactStyle, "[Verse]\nsteam")
	lib.song(clipB, "Long Day Coming", "folk", "")

	report, err := app.ImportSunoSongs([]string{clipA}, SunoImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := browseOne(t, app, clipA); got.ImportID == "" || got.Library.State != sunoMatchInLibrary ||
		got.Library.By != sunoByImport || len(got.Library.Tracks) != 0 || got.Library.HasAudio {
		t.Errorf("imported, unassigned = %+v", got)
	}
	album := importAlbum(t, app, "Lakeside", "Midsummer")
	imp, err := app.AssignSunoImport(report.Items[0].ImportID, album.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := browseOne(t, app, clipA).Library
	if got.State != sunoMatchInLibrary || len(got.Tracks) != 1 || got.Tracks[0].AlbumID != album.ID ||
		got.Tracks[0].ArtistName != "Lakeside" {
		t.Errorf("imported, assigned = %+v", got)
	}

	before := tableCount(t, app, "tracks")
	again, err := app.ImportSunoSongs([]string{clipA}, SunoImportOptions{})
	if err != nil || again.Already != 1 || again.Imported != 0 {
		t.Errorf("again = %+v %v", again, err)
	}
	if tableCount(t, app, "tracks") != before || tableCount(t, app, "suno_imports") != 1 {
		t.Error("importing again wrote something")
	}
	kept, _ := app.GetSunoImport(imp.ID)
	if kept.Style != exactStyle || kept.Lyrics != "[Verse]\nsteam" {
		t.Error("Suno's metadata changed")
	}
	if got := browseOne(t, app, clipB).Library; got.State != sunoMatchNew {
		t.Errorf("never imported = %+v", got)
	}
}

// Takes from before clips were kept: the title must be a track's and
// something else must agree; otherwise the producer is asked.
func TestSunoBrowseMatchesOlderRecordsConservatively(t *testing.T) {
	app := newTestApp(t)
	lib := newImportFake(t)
	withFakeSuno(t, lib)
	_, tracks := sunoAlbum(t, app, "Static", "Afterimage", "Blue Hour")
	legacyTake(t, app, tracks[0].ID, 360)
	other := importAlbum(t, app, "Second Artist", "Other Album")
	twin, err := app.SaveTrack(Track{AlbumID: other.ID, Name: "Afterimage", Prompt: "lo-fi tape hiss, 80 BPM"})
	if err != nil {
		t.Fatal(err)
	}
	blue2, err := app.SaveTrack(Track{AlbumID: other.ID, Name: "Blue Hour", Prompt: "darkwave, 120 BPM"})
	if err != nil {
		t.Fatal(err)
	}
	renamed, err := app.SaveTrack(Track{AlbumID: other.ID, Name: "Renamed Here", Prompt: "one of a kind prompt"})
	if err != nil {
		t.Fatal(err)
	}

	const (
		titleStyle = "00000001-0000-4000-8000-0000000000a1"
		titleTake  = "00000001-0000-4000-8000-0000000000a2"
		titleOnly  = "00000001-0000-4000-8000-0000000000a3"
		twoTracks  = "00000001-0000-4000-8000-0000000000a4"
		oneOfTwo   = "00000001-0000-4000-8000-0000000000a5"
		sameStyle  = "00000001-0000-4000-8000-0000000000a6"
		shared     = "00000001-0000-4000-8000-0000000000a7"
		nothing    = "00000001-0000-4000-8000-0000000000a8"
	)
	// Case, punctuation and a stray space are folded; the words are not.
	setSeconds(lib.song(titleStyle, "static!", "Lo-fi  tape hiss, 80 BPM ", ""), 359.8)
	setSeconds(lib.song(titleTake, "Static", "a different prompt", ""), 360.4)
	setSeconds(lib.song(titleOnly, "Static", "a different prompt", ""), 200)
	lib.song(twoTracks, "Afterimage", "lo-fi tape hiss, 80 BPM", "")
	lib.song(oneOfTwo, "Blue Hour", "darkwave, 120 BPM", "")
	lib.song(sameStyle, "A Suno Title", "one of a kind prompt", "")
	lib.song(shared, "Unrelated", "lo-fi tape hiss, 80 BPM", "")
	lib.song(nothing, "Never Made Here", "polka", "")

	check := func(clipID, state, by string, trackIDs ...string) SunoLibraryMatch {
		t.Helper()
		got := browseOne(t, app, clipID).Library
		list := got.Tracks
		if state == sunoMatchReview {
			list = got.Candidates
		}
		ids := []string{}
		for _, tr := range list {
			ids = append(ids, tr.TrackID)
		}
		if got.State != state || got.By != by || len(ids) != len(trackIDs) {
			t.Errorf("%s = %s/%s %v, want %s/%s %v (%s)", clipID, got.State, got.By, ids, state, by, trackIDs, got.Note)
			return got
		}
		// Which tracks, in any order: two albums made in the same second
		// have no order between them.
		for _, want := range trackIDs {
			if !slices.Contains(ids, want) {
				t.Errorf("%s tracks = %v, want %v", clipID, ids, trackIDs)
			}
		}
		return got
	}
	if got := check(titleStyle, sunoMatchInLibrary, sunoByTitleStyle, tracks[0].ID); !got.HasAudio {
		t.Error("title, style and a take of its length: the audio is here")
	}
	if got := check(titleTake, sunoMatchInLibrary, sunoByTitleTake, tracks[0].ID); !got.HasAudio {
		t.Error("title and a take of its length: the audio is here")
	}
	check(titleOnly, sunoMatchReview, "", tracks[0].ID)
	check(twoTracks, sunoMatchReview, "", tracks[1].ID, twin.ID)
	check(oneOfTwo, sunoMatchInLibrary, sunoByTitleStyle, blue2.ID)
	check(sameStyle, sunoMatchReview, "", renamed.ID)
	check(shared, sunoMatchNew, "")
	check(nothing, sunoMatchNew, "")
}

// The producer's answers settle a review, are kept, and asking twice is the
// same as once. A run's own record is not overturned by a rejection.
func TestSunoSongMatchAnswersAreKept(t *testing.T) {
	app := newTestApp(t)
	run := newFakeSuno(t)
	withFakeSuno(t, run)
	album, tracks := sunoAlbum(t, app, "Afterimage", "Cold Boot")
	if _, err := app.StartSunoAlbumRun(album.ID, SunoRunOptions{TrackIDs: []string{tracks[1].ID}}); err != nil {
		t.Fatal(err)
	}
	madeHere := waitForRun(t, app, album.ID).Tracks[0].Clips[0].ID
	other := importAlbum(t, app, "Second Artist", "Other Album")
	twin, _ := app.SaveTrack(Track{AlbumID: other.ID, Name: "Afterimage", Prompt: "lo-fi tape hiss, 80 BPM"})

	lib := newImportFake(t)
	withFakeSuno(t, lib)
	lib.song(clipA, "Afterimage", "lo-fi tape hiss, 80 BPM", "")
	lib.song(madeHere, "Cold Boot", "lo-fi tape hiss, 80 BPM", "")
	if got := browseOne(t, app, clipA).Library; got.State != sunoMatchReview || len(got.Candidates) != 2 {
		t.Fatalf("before = %+v", got)
	}
	// Browsing reads; it writes nothing.
	if tableCount(t, app, "suno_track_clips") != 2 || tableCount(t, app, "suno_imports") != 0 {
		t.Error("browsing wrote")
	}

	for i := 0; i < 2; i++ {
		if err := app.ResolveSunoSongMatch(clipA, twin.ID, "link"); err != nil {
			t.Fatal(err)
		}
	}
	got := browseOne(t, app, clipA).Library
	if got.State != sunoMatchInLibrary || got.By != sunoByLinked || len(got.Tracks) != 1 || got.Tracks[0].TrackID != twin.ID {
		t.Errorf("linked = %+v", got)
	}
	if err := app.ResolveSunoSongMatch(clipA, twin.ID, "clear"); err != nil {
		t.Fatal(err)
	}
	// "Not this one" for one of two leaves the other, matched now on its own
	// by title and style.
	if err := app.ResolveSunoSongMatch(clipA, twin.ID, "reject"); err != nil {
		t.Fatal(err)
	}
	if got := browseOne(t, app, clipA).Library; got.State != sunoMatchInLibrary || got.By != sunoByTitleStyle || got.Tracks[0].TrackID != tracks[0].ID {
		t.Errorf("one rejected = %+v", got)
	}
	if err := app.ResolveSunoSongMatch(clipA, tracks[0].ID, "reject"); err != nil {
		t.Fatal(err)
	}
	if got := browseOne(t, app, clipA).Library; got.State != sunoMatchNew {
		t.Errorf("both rejected = %+v", got)
	}

	// The run made this one for Cold Boot; saying otherwise does not unmake it.
	if err := app.ResolveSunoSongMatch(madeHere, tracks[1].ID, "reject"); err != nil {
		t.Fatal(err)
	}
	if got := browseOne(t, app, madeHere).Library; got.State != sunoMatchInLibrary || got.By != sunoByRun {
		t.Errorf("run's record = %+v", got)
	}
	if err := app.ResolveSunoSongMatch(clipA, tracks[0].ID, "maybe"); err == nil {
		t.Error("an unknown decision was accepted")
	}
	if err := app.ResolveSunoSongMatch("not-a-clip", tracks[0].ID, "link"); err == nil {
		t.Error("a bad clip id was accepted")
	}

	// None of it touched the tracks.
	for _, tr := range []Track{tracks[0], twin} {
		now, _ := app.GetTrack(tr.ID)
		if now.Name != tr.Name || now.Prompt != tr.Prompt || now.Lyrics != tr.Lyrics || len(now.Files) != 0 {
			t.Errorf("track changed: %+v", now)
		}
	}
}
