package app

import (
	"strings"
	"testing"
)

// collectionFixture is playlistFixture's artist with a second, later album of
// two tracks (one with no take yet), and a second artist with an empty album.
func collectionFixture(t *testing.T, app *App) (first, second Album, empty Album, tracks []Track) {
	t.Helper()
	first, tracks = playlistFixture(t, app)
	var err error
	second, err = app.SaveAlbum(Album{ArtistID: first.ArtistID, Name: "Morning After"})
	if err != nil {
		t.Fatalf("album: %v", err)
	}
	for _, name := range []string{"Static", "Unmade"} {
		track, err := app.SaveTrack(Track{AlbumID: second.ID, Name: name})
		if err != nil {
			t.Fatalf("track: %v", err)
		}
		tracks = append(tracks, track)
	}
	other, err := app.SaveArtist(Artist{Name: "Quiet Room", Inspirations: []Inspiration{}})
	if err != nil {
		t.Fatalf("artist: %v", err)
	}
	empty, err = app.SaveAlbum(Album{ArtistID: other.ID, Name: "Nothing Yet"})
	if err != nil {
		t.Fatalf("album: %v", err)
	}
	return first, second, empty, tracks
}

func sameNames(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// An album added to an existing playlist goes on the end in running order,
// after what was there; adding it again adds nothing and says so.
func TestAddAlbumToExistingPlaylist(t *testing.T) {
	app := newTestApp(t)
	album, _, _, tracks := collectionFixture(t, app)

	pl, err := app.SavePlaylist(SavedPlaylist{Name: "Mix"})
	if err != nil {
		t.Fatal(err)
	}
	// One of the album's songs and one from elsewhere are already in it.
	if _, err := app.AddToPlaylist(pl.ID, tracks[3].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.AddToPlaylist(pl.ID, tracks[1].ID); err != nil {
		t.Fatal(err)
	}

	got, err := app.AddCollectionToPlaylist(pl.ID, "album", album.ID)
	if err != nil {
		t.Fatalf("add album: %v", err)
	}
	if got.Added != 2 || got.AlreadyThere != 1 || got.Subject != "Night Drive" {
		t.Errorf("result = added %d, already %d, subject %q; want 2, 1, Night Drive",
			got.Added, got.AlreadyThere, got.Subject)
	}
	if names := entryNames(got.Playlist); !sameNames(names, "Static", "Overpass", "Neon Rain", "Dawn") {
		t.Fatalf("entries = %v; want the existing two kept in place, then the rest in running order", names)
	}

	// The same press again is a no-op, reported as one.
	again, err := app.AddCollectionToPlaylist(pl.ID, "album", album.ID)
	if err != nil {
		t.Fatalf("add again: %v", err)
	}
	if again.Added != 0 || again.AlreadyThere != 3 || len(again.Playlist.Entries) != 4 {
		t.Errorf("repeat = added %d, already %d, %d entries; want 0, 3, 4",
			again.Added, again.AlreadyThere, len(again.Playlist.Entries))
	}

	// A single-track add of one now there still changes nothing.
	single, err := app.AddToPlaylist(pl.ID, tracks[0].ID)
	if err != nil || len(single.Entries) != 4 {
		t.Errorf("single add after album: %v, %v", entryNames(single), err)
	}
	// The playlist plays in its own order.
	queue, err := app.Playlist("playlist", pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Static has no take, so it is in the playlist but skipped by the player.
	if len(queue) != 3 || queue[0].Name != "Overpass" {
		t.Errorf("queue = %+v", queue)
	}
}

// An artist goes in as its whole discography, albums oldest first, every track
// including one still waiting on its take.
func TestAddArtistToExistingPlaylist(t *testing.T) {
	app := newTestApp(t)
	album, _, _, _ := collectionFixture(t, app)
	pl, err := app.SavePlaylist(SavedPlaylist{Name: "Everything"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := app.AddCollectionToPlaylist(pl.ID, "artist", album.ArtistID)
	if err != nil {
		t.Fatalf("add artist: %v", err)
	}
	if got.Added != 5 || got.AlreadyThere != 0 || got.Subject != "Cassette Motel" {
		t.Errorf("result = %+v", got)
	}
	if names := entryNames(got.Playlist); !sameNames(names, "Neon Rain", "Overpass", "Dawn", "Static", "Unmade") {
		t.Fatalf("entries = %v", names)
	}
	for _, e := range got.Playlist.Entries {
		if e.ArtistName != "Cassette Motel" {
			t.Errorf("entry %s is from %s", e.TrackName, e.ArtistName)
		}
	}
	if got.Playlist.Entries[4].Playable {
		t.Error("a track with no take reads as playable")
	}
	list, _ := app.ListPlaylists()
	if len(list) != 1 || list[0].TrackCount != 5 {
		t.Errorf("list = %+v", list)
	}
	// The artist again: nothing doubles.
	again, err := app.AddCollectionToPlaylist(pl.ID, "artist", album.ArtistID)
	if err != nil || again.Added != 0 || again.AlreadyThere != 5 || len(again.Playlist.Entries) != 5 {
		t.Errorf("repeat = %+v, %v", again, err)
	}
}

// A new playlist made from an album or an artist holds its tracks, trimmed
// name and all, and the library's own records are untouched.
func TestNewPlaylistFromCollection(t *testing.T) {
	app := newTestApp(t)
	album, second, _, _ := collectionFixture(t, app)

	made, err := app.NewPlaylistFromCollection("  Night only  ", "album", album.ID)
	if err != nil {
		t.Fatalf("new from album: %v", err)
	}
	if made.Playlist.ID == "" || made.Playlist.Name != "Night only" || made.Added != 3 || made.AlreadyThere != 0 {
		t.Errorf("made = %+v", made)
	}
	if names := entryNames(made.Playlist); !sameNames(names, "Neon Rain", "Overpass", "Dawn") {
		t.Errorf("entries = %v", names)
	}

	byArtist, err := app.NewPlaylistFromCollection("All of it", "artist", album.ArtistID)
	if err != nil {
		t.Fatalf("new from artist: %v", err)
	}
	if byArtist.Added != 5 || len(byArtist.Playlist.Entries) != 5 {
		t.Errorf("by artist = %+v", byArtist)
	}

	// The records the tracks came from still hold them.
	for _, a := range []Album{album, second} {
		tracks, err := app.ListTracks(a.ID)
		if err != nil || len(tracks) == 0 {
			t.Errorf("album %s lost its tracks: %v, %v", a.Name, tracks, err)
		}
	}
	list, _ := app.ListPlaylists()
	if len(list) != 2 {
		t.Errorf("list = %+v", list)
	}
}

// Nothing to add, or nothing there to add to, is an error that says so — and
// leaves no playlist behind, and an existing playlist unchanged.
func TestCollectionAddsEmptyAndUnavailable(t *testing.T) {
	app := newTestApp(t)
	album, _, empty, tracks := collectionFixture(t, app)
	pl, err := app.SavePlaylist(SavedPlaylist{Name: "Kept"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.AddToPlaylist(pl.ID, tracks[0].ID); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name, kind, id, want string
	}{
		{"empty album", "album", empty.ID, "Nothing Yet has no tracks"},
		{"artist with only an empty album", "artist", empty.ArtistID, "Quiet Room has no tracks"},
		{"missing album", "album", "alb_gone", "no longer in the library"},
		{"missing artist", "artist", "art_gone", "no longer in the library"},
		{"wrong kind", "track", tracks[0].ID, "only an album or an artist"},
	}
	for _, c := range cases {
		if _, err := app.AddCollectionToPlaylist(pl.ID, c.kind, c.id); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s into existing: err = %v, want %q", c.name, err, c.want)
		}
		if _, err := app.NewPlaylistFromCollection("Should not exist", c.kind, c.id); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s into new: err = %v, want %q", c.name, err, c.want)
		}
	}

	if _, err := app.AddCollectionToPlaylist("pl_gone", "album", album.ID); err == nil {
		t.Error("an album was added to a playlist that does not exist")
	}
	if _, err := app.NewPlaylistFromCollection("   ", "album", album.ID); err == nil {
		t.Error("a playlist with no name was made")
	}

	list, err := app.ListPlaylists()
	if err != nil || len(list) != 1 || list[0].Name != "Kept" || list[0].TrackCount != 1 {
		t.Errorf("after the failures: %+v, %v; want only Kept, still one track", list, err)
	}

	// An artist whose only album was deleted is gone from the library.
	if err := app.DeleteAlbum(empty.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.AddCollectionToPlaylist(pl.ID, "album", empty.ID); err == nil {
		t.Error("a deleted album was added")
	}
}

// The store's bulk add takes a track named twice once.
func TestAddTracksToPlaylistDedupesItsOwnInput(t *testing.T) {
	app := newTestApp(t)
	_, tracks := playlistFixture(t, app)
	pl, err := app.SavePlaylist(SavedPlaylist{Name: "Twice"})
	if err != nil {
		t.Fatal(err)
	}
	added, err := app.store.addTracksToPlaylist(pl.ID, []string{tracks[0].ID, tracks[0].ID, tracks[1].ID})
	if err != nil || added != 2 {
		t.Fatalf("added = %d, %v; want 2", added, err)
	}
	got, _ := app.GetPlaylist(pl.ID)
	if names := entryNames(got); !sameNames(names, "Neon Rain", "Overpass") {
		t.Errorf("entries = %v", names)
	}
}
