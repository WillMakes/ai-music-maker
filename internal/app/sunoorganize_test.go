package app

import (
	"context"
	"strings"
	"testing"
)

// importSongs imports the fake's songs and answers their import ids, in order.
func importSongs(t *testing.T, app *App, suno *importFake, ids ...string) []string {
	t.Helper()
	report, err := app.ImportSunoSongs(ids, SunoImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(report.Items))
	for i, it := range report.Items {
		if it.ImportID == "" {
			t.Fatalf("%s: %+v", it.ClipID, it)
		}
		out[i] = it.ImportID
	}
	return out
}

func ptr(s string) *string { return &s }

func TestOrganizeMakesANewArtistAndAlbumWithTheCover(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "Sauna Smoke", exactStyle, "words A")
	suno.song(clipB, "Long Day", "lofi", "words B")
	imps := importSongs(t, app, suno, clipA, clipB)

	report, err := app.OrganizeSunoImports(SunoOrganizePlan{
		Destinations: []SunoDestination{{Key: "d1", ArtistName: "Lake House", AlbumName: "Back Catalogue", CoverImportID: imps[0]}},
		Assignments:  []SunoAssignment{{ImportID: imps[0], Destination: "d1"}, {ImportID: imps[1], Destination: "d1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Added != 2 || report.Failed != 0 || len(report.Albums) != 1 {
		t.Fatalf("report = %+v", report)
	}
	got := report.Albums[0]
	if !got.NewArtist || !got.NewAlbum || got.ArtistName != "Lake House" || got.AlbumName != "Back Catalogue" || got.Added != 2 {
		t.Fatalf("album = %+v", got)
	}
	album, _ := app.GetAlbum(got.AlbumID)
	if album.ArtworkFile == "" {
		t.Error("the new album did not take the Suno cover")
	}
	imp, _ := app.GetSunoImport(imps[0])
	if album.ArtworkFile == imp.CoverFile {
		t.Error("the album shares the import's cover file; replacing the album's cover would delete the import's")
	}
	tracks, _ := app.ListTracks(got.AlbumID)
	if len(tracks) != 2 || tracks[0].Prompt != exactStyle || tracks[0].SunoImportID != imps[0] {
		t.Fatalf("tracks = %+v", tracks)
	}
}

func TestOrganizeSplitsSongsAcrossExistingAndNewAlbums(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "One", "a", "")
	suno.song(clipB, "Two", "b", "")
	suno.song(clipC, "Three", "c", "")
	imps := importSongs(t, app, suno, clipA, clipB, clipC)
	existing := importAlbum(t, app, "Cassette Motel", "Season 3")

	report, err := app.OrganizeSunoImports(SunoOrganizePlan{
		Destinations: []SunoDestination{
			{Key: "old", AlbumID: existing.ID},
			// A new album under the existing artist.
			{Key: "new", ArtistID: existing.ArtistID, AlbumName: "Season 4"},
			// Described but sent nothing: never made.
			{Key: "unused", ArtistName: "Nobody", AlbumName: "Nothing"},
		},
		Assignments: []SunoAssignment{
			{ImportID: imps[0], Destination: "old"},
			{ImportID: imps[1], Destination: "new"},
			{ImportID: imps[2]},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Added != 2 || report.Left != 1 || len(report.Albums) != 2 {
		t.Fatalf("report = %+v", report)
	}
	if report.Albums[1].NewArtist || !report.Albums[1].NewAlbum || report.Albums[1].ArtistID != existing.ArtistID {
		t.Errorf("new album = %+v", report.Albums[1])
	}
	if report.Items[2].Outcome != organizeLeft {
		t.Errorf("unassigned = %+v", report.Items[2])
	}
	artists, _ := app.ListArtists()
	for _, ar := range artists {
		if ar.Name == "Nobody" {
			t.Error("a destination no song was sent to was made")
		}
	}
	if left, _ := app.GetSunoImport(imps[2]); len(left.Tracks) != 0 {
		t.Errorf("unassigned song got tracks: %+v", left.Tracks)
	}
}

func TestOrganizeEditsTheTrackNotTheImport(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "Sauna Smok", exactStyle, "teh words")
	imps := importSongs(t, app, suno, clipA)
	album := importAlbum(t, app, "Lakeside", "Midsummer")

	report, err := app.OrganizeSunoImports(SunoOrganizePlan{
		Destinations: []SunoDestination{{Key: "d", AlbumID: album.ID}},
		Assignments: []SunoAssignment{{ImportID: imps[0], Destination: "d", Edits: SunoTrackEdits{
			Title: ptr("Sauna Smoke"), Lyrics: ptr("the words"),
			// Sent unchanged: not counted as a correction.
			Prompt: ptr(exactStyle),
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	track, err := app.GetTrack(report.Items[0].TrackID)
	if err != nil {
		t.Fatal(err)
	}
	if track.Name != "Sauna Smoke" || track.Lyrics != "the words" || track.Prompt != exactStyle {
		t.Errorf("track = %+v", track)
	}
	if !strings.Contains(track.Notes, "Corrected on import: title, lyrics.") {
		t.Errorf("notes = %q", track.Notes)
	}
	imp, _ := app.GetSunoImport(imps[0])
	if imp.Title != "Sauna Smok" || imp.Lyrics != "teh words" || imp.Style != exactStyle {
		t.Errorf("edits reached the import: %+v", imp)
	}
	if report.Items[0].Title != "Sauna Smoke" {
		t.Errorf("item title = %q", report.Items[0].Title)
	}
}

func TestOrganizeKeepsTheSourceGroupingOnce(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "One", "a", "")
	suno.song(clipB, "Two", "b", "")
	imps := importSongs(t, app, suno, clipA, clipB)
	album := importAlbum(t, app, "Lakeside", "Midsummer")

	plan := SunoOrganizePlan{
		Destinations: []SunoDestination{{Key: "d", AlbumID: album.ID}},
		Assignments:  []SunoAssignment{{ImportID: imps[0], Destination: "d"}, {ImportID: imps[1]}},
		KeepInSource: true,
	}
	report, err := app.OrganizeSunoImports(plan)
	if err != nil {
		t.Fatal(err)
	}
	// Both in the holding album; the second, sent nowhere else, counts as added there.
	if report.Added != 2 || report.Left != 0 || !report.Items[0].InSource || !report.Items[1].InSource {
		t.Fatalf("report = %+v", report)
	}
	if report.Items[1].AlbumName != sunoSourceAlbum || report.Items[1].ArtistName != sunoSourceArtist {
		t.Errorf("kept song = %+v", report.Items[1])
	}
	var src SunoOrganizedAlbum
	for _, al := range report.Albums {
		if al.Source {
			src = al
		}
	}
	if !src.NewArtist || src.Added != 2 {
		t.Fatalf("source = %+v", src)
	}
	if one, _ := app.GetSunoImport(imps[0]); len(one.Tracks) != 2 {
		t.Errorf("first song should be on its album and the source: %+v", one.Tracks)
	}

	// The same plan again: the same artist and album, nothing new.
	again, err := app.OrganizeSunoImports(plan)
	if err != nil {
		t.Fatal(err)
	}
	if again.Added != 0 || again.Already != 2 {
		t.Fatalf("again = %+v", again)
	}
	artists, _ := app.ListArtists()
	count := 0
	for _, ar := range artists {
		if ar.Name == sunoSourceArtist {
			count++
			if ar.Summary == "" {
				t.Error("the holding artist does not say what it is")
			}
		}
	}
	if count != 1 {
		t.Errorf("%d holding artists, want 1", count)
	}
	if tracks, _ := app.ListTracks(src.AlbumID); len(tracks) != 2 {
		t.Errorf("holding album has %d tracks, want 2", len(tracks))
	}
}

func TestOrganizeReusesANameAlreadyTakenAndSkipsDuplicates(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "One", "a", "")
	imps := importSongs(t, app, suno, clipA)
	existing := importAlbum(t, app, "Lake House", "Back Catalogue")

	report, err := app.OrganizeSunoImports(SunoOrganizePlan{
		Destinations: []SunoDestination{{Key: "d", ArtistName: "lake house ", AlbumName: "BACK CATALOGUE"}},
		// The same import twice in one plan goes once.
		Assignments: []SunoAssignment{{ImportID: imps[0], Destination: "d"}, {ImportID: imps[0], Destination: "d"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 || report.Added != 1 {
		t.Fatalf("report = %+v", report)
	}
	if got := report.Albums[0]; got.NewArtist || got.NewAlbum || got.AlbumID != existing.ID {
		t.Errorf("should reuse the existing artist and album: %+v", got)
	}
}

func TestOrganizeReportsEachSongAndChecksThePlanFirst(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "One", "a", "")
	imps := importSongs(t, app, suno, clipA)
	album := importAlbum(t, app, "Lakeside", "Midsummer")

	// One unknown import: reported, and the good one still goes in.
	report, err := app.OrganizeSunoImports(SunoOrganizePlan{
		Destinations: []SunoDestination{{Key: "d", AlbumID: album.ID}},
		Assignments:  []SunoAssignment{{ImportID: "sunoimp_gone", Destination: "d"}, {ImportID: imps[0], Destination: "d"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Failed != 1 || report.Added != 1 || report.Items[0].Outcome != organizeFailed || report.Items[0].Message == "" {
		t.Fatalf("report = %+v", report)
	}

	// Plans that cannot start write nothing.
	before, _ := app.ListArtists()
	for name, plan := range map[string]SunoOrganizePlan{
		"no songs":            {},
		"unknown destination": {Assignments: []SunoAssignment{{ImportID: imps[0], Destination: "x"}}},
		"album gone": {Destinations: []SunoDestination{{Key: "d", AlbumID: "album_gone"}},
			Assignments: []SunoAssignment{{ImportID: imps[0], Destination: "d"}}},
		"unnamed album": {Destinations: []SunoDestination{{Key: "d", ArtistName: "New Artist"}},
			Assignments: []SunoAssignment{{ImportID: imps[0], Destination: "d"}}},
		"no artist": {Destinations: []SunoDestination{{Key: "d", AlbumName: "New Album"}},
			Assignments: []SunoAssignment{{ImportID: imps[0], Destination: "d"}}},
		// The second destination is bad, so the first is not made either.
		"second bad": {Destinations: []SunoDestination{{Key: "a", ArtistName: "Fresh", AlbumName: "Fresh"}, {Key: "b", AlbumID: "gone"}},
			Assignments: []SunoAssignment{{ImportID: imps[0], Destination: "a"}}},
	} {
		if _, err := app.OrganizeSunoImports(plan); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if after, _ := app.ListArtists(); len(after) != len(before) {
		t.Errorf("a refused plan made artists: %d → %d", len(before), len(after))
	}
}

func TestSunoImportStoppedReportsTheRestAsStopped(t *testing.T) {
	app := newTestApp(t)
	suno := newImportFake(t)
	withFakeSuno(t, suno)
	suno.song(clipA, "One", "a", "")
	suno.song(clipB, "Two", "b", "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	report, err := app.importSuno(ctx, suno, []string{clipA, clipB}, SunoImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.Stopped != 2 || report.Failed != 0 || report.Items[0].Outcome != sunoStopped {
		t.Fatalf("report = %+v", report)
	}
	if imports, _ := app.ListSunoImports(); len(imports) != 0 {
		t.Errorf("a stopped import wrote %d songs", len(imports))
	}
	// With nothing running, Stop stops nothing.
	if n := app.CancelSunoImport(); n != 0 {
		t.Errorf("stopped %d", n)
	}
}
