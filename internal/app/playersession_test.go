package app

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"aimusicmaker/internal/playback"
)

// sessionLibrary is one album of songs with a take each, in running order.
func sessionLibrary(t *testing.T, a *App, names ...string) []Track {
	t.Helper()
	artist, err := a.SaveArtist(Artist{Name: "Cassette Motel", Inspirations: []Inspiration{}})
	if err != nil {
		t.Fatal(err)
	}
	album, err := a.SaveAlbum(Album{ArtistID: artist.ID, Name: "Night Drive"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	out := []Track{}
	for _, name := range names {
		track, err := a.SaveTrack(Track{AlbumID: album.ID, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name+".mp3")
		if err := os.WriteFile(path, []byte("bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		withFile, err := a.ImportTrackFile(track.ID, path, "")
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, withFile)
	}
	return out
}

func entryOf(track Track) PlayerSessionEntry {
	return PlayerSessionEntry{TrackID: track.ID, FileID: track.Files[0].ID}
}

// restart is the next launch: the same database, nothing else carried over.
func restart(a *App) *App { return &App{store: a.store} }

func queueNames(s PlayerSession) []string {
	out := []string{}
	for _, e := range s.Queue {
		out = append(out, e.Name)
	}
	return out
}

// TestPlayerSessionComesBackAfterARestart: the queue in its order, the song
// that was current, how far into it, and shuffle and repeat.
func TestPlayerSessionComesBackAfterARestart(t *testing.T) {
	a := newTestApp(t)
	tracks := sessionLibrary(t, a, "Neon Rain", "Threshold", "Dawn")
	// Queued out of running order, as Add to queue leaves it.
	err := a.ReportPlayerSession(PlayerSessionReport{
		Queue:           []PlayerSessionEntry{entryOf(tracks[2]), entryOf(tracks[0]), entryOf(tracks[1])},
		Index:           1,
		PositionSeconds: 42.5,
		Repeat:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.savePlayerSessionAtShutdown()

	got := restart(a).PlayerSession()
	if !sameNames(queueNames(got), "Dawn", "Neon Rain", "Threshold") {
		t.Fatalf("queue order lost: %v", queueNames(got))
	}
	if got.Index != 1 || got.PositionSeconds != 42.5 || !got.Repeat || got.Shuffle || got.Dropped != 0 {
		t.Fatalf("place lost: %+v", got)
	}
	// Rebuilt from the library, so it plays: the take, its stream, its names.
	first := got.Queue[1]
	if first.FileID != tracks[0].Files[0].ID || first.AudioURL == "" || first.ArtistName != "Cassette Motel" {
		t.Fatalf("entry not rebuilt: %+v", first)
	}
}

// TestPlayerSessionKeepsARepeatedSongOnce: a song queued twice comes back
// twice — no more, no fewer — with the second one still current.
func TestPlayerSessionKeepsARepeatedSongOnce(t *testing.T) {
	a := newTestApp(t)
	tracks := sessionLibrary(t, a, "Neon Rain", "Dawn")
	queue := []PlayerSessionEntry{entryOf(tracks[0]), entryOf(tracks[0]), entryOf(tracks[1])}
	if err := a.ReportPlayerSession(PlayerSessionReport{Queue: queue, Index: 1, PositionSeconds: 5}); err != nil {
		t.Fatal(err)
	}
	// A second report of the same queue — the window reports on every change —
	// replaces the first rather than adding to it.
	if err := a.ReportPlayerSession(PlayerSessionReport{Queue: queue, Index: 1, PositionSeconds: 6}); err != nil {
		t.Fatal(err)
	}
	got := restart(a).PlayerSession()
	if !sameNames(queueNames(got), "Neon Rain", "Neon Rain", "Dawn") || got.Index != 1 || got.PositionSeconds != 6 {
		t.Fatalf("got %v at %d, %v", queueNames(got), got.Index, got.PositionSeconds)
	}
}

// TestPlayerSessionShutdownTakesTheSpeakersPosition: the window reports on
// change, not every second, so the last report can be minutes behind; the
// speaker knows where the song is at the moment the app closes.
func TestPlayerSessionShutdownTakesTheSpeakersPosition(t *testing.T) {
	a := newTestApp(t)
	tracks := sessionLibrary(t, a, "Neon Rain", "Dawn")
	previous := speakerNow
	t.Cleanup(func() { speakerNow = previous })
	speakerNow = func(*App) (playback.State, bool) {
		return playback.State{Loaded: true, Playing: true, Position: 77.25, Duration: 240}, true
	}

	queue := []PlayerSessionEntry{entryOf(tracks[0]), entryOf(tracks[1])}
	if err := a.ReportPlayerSession(PlayerSessionReport{Queue: queue, Index: 1, PositionSeconds: 10}); err != nil {
		t.Fatal(err)
	}
	a.session.speakerLoaded(tracks[1].Files[0].ID)
	a.savePlayerSessionAtShutdown()
	if got := restart(a).PlayerSession(); got.Index != 1 || got.PositionSeconds != 77.25 || got.DurationSeconds != 240 {
		t.Fatalf("want Dawn at 77.25 of 240, got %d at %v of %v", got.Index, got.PositionSeconds, got.DurationSeconds)
	}

	// A report still on its way from the closing window comes after the last
	// word and does not overwrite it.
	if err := a.ReportPlayerSession(PlayerSessionReport{Queue: queue[:1], PositionSeconds: 1}); err != nil {
		t.Fatal(err)
	}
	if got := restart(a).PlayerSession(); len(got.Queue) != 2 || got.PositionSeconds != 77.25 {
		t.Fatalf("a late report overwrote the session: %+v", got)
	}
}

// TestPlayerSessionShutdownIgnoresASpeakerOnAnotherSong: a speaker still
// holding the song before (the window has moved on, the load is on its way)
// is not this song's position.
func TestPlayerSessionShutdownIgnoresASpeakerOnAnotherSong(t *testing.T) {
	a := newTestApp(t)
	tracks := sessionLibrary(t, a, "Neon Rain", "Dawn")
	previous := speakerNow
	t.Cleanup(func() { speakerNow = previous })
	speakerNow = func(*App) (playback.State, bool) {
		return playback.State{Loaded: true, Position: 200}, true
	}
	a.session.speakerLoaded(tracks[0].Files[0].ID)
	queue := []PlayerSessionEntry{entryOf(tracks[0]), entryOf(tracks[1])}
	if err := a.ReportPlayerSession(PlayerSessionReport{Queue: queue, Index: 1, PositionSeconds: 3}); err != nil {
		t.Fatal(err)
	}
	a.savePlayerSessionAtShutdown()
	if got := restart(a).PlayerSession(); got.PositionSeconds != 3 {
		t.Fatalf("position = %v, want the reported 3", got.PositionSeconds)
	}
}

// TestPlayerSessionEmpty: nothing ever saved, a cleared queue, and a window
// that closed before it reported anything.
func TestPlayerSessionEmpty(t *testing.T) {
	a := newTestApp(t)
	got := a.PlayerSession()
	if got.Queue == nil || len(got.Queue) != 0 || got.Index != 0 || got.PositionSeconds != 0 {
		t.Fatalf("fresh app: %+v", got)
	}

	tracks := sessionLibrary(t, a, "Neon Rain")
	if err := a.ReportPlayerSession(PlayerSessionReport{Queue: []PlayerSessionEntry{entryOf(tracks[0])}, PositionSeconds: 9}); err != nil {
		t.Fatal(err)
	}
	// Cleared: the next launch starts empty, not with the queue just cleared.
	if err := a.ReportPlayerSession(PlayerSessionReport{Queue: []PlayerSessionEntry{}}); err != nil {
		t.Fatal(err)
	}
	a.savePlayerSessionAtShutdown()
	if got := restart(a).PlayerSession(); len(got.Queue) != 0 {
		t.Fatalf("a cleared queue came back: %+v", got)
	}

	// Saved, then a launch that closes before the window reports: the saved
	// session is still there for the launch after.
	b := restart(a)
	if err := b.ReportPlayerSession(PlayerSessionReport{Queue: []PlayerSessionEntry{entryOf(tracks[0])}, PositionSeconds: 9}); err != nil {
		t.Fatal(err)
	}
	quiet := restart(a)
	quiet.savePlayerSessionAtShutdown()
	if got := restart(a).PlayerSession(); len(got.Queue) != 1 || got.PositionSeconds != 9 {
		t.Fatalf("a launch that reported nothing lost the session: %+v", got)
	}
}

// TestPlayerSessionDropsWhatIsGone: songs deleted since, and songs with no
// file left, are left out; the place moves to the song that would have played
// next, from its start.
func TestPlayerSessionDropsWhatIsGone(t *testing.T) {
	a := newTestApp(t)
	tracks := sessionLibrary(t, a, "One", "Two", "Three", "Four")
	queue := []PlayerSessionEntry{entryOf(tracks[0]), entryOf(tracks[1]), entryOf(tracks[2]), entryOf(tracks[3])}
	// A song no longer in the library at all, mid-queue.
	queue = append(queue[:1], append([]PlayerSessionEntry{{TrackID: "track_gone", FileID: "file_gone"}}, queue[1:]...)...)
	if err := a.ReportPlayerSession(PlayerSessionReport{Queue: queue, Index: 2, PositionSeconds: 30}); err != nil {
		t.Fatal(err)
	}
	// The current song ("Two") is deleted, and "Three" has lost its file.
	if err := a.DeleteTrack(tracks[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(tracks[2].Files[0].Path); err != nil {
		t.Fatal(err)
	}

	got := restart(a).PlayerSession()
	if !sameNames(queueNames(got), "One", "Four") || got.Dropped != 3 {
		t.Fatalf("got %v, dropped %d", queueNames(got), got.Dropped)
	}
	if got.Index != 1 || got.PositionSeconds != 0 {
		t.Fatalf("want Four from the top, got %d at %v", got.Index, got.PositionSeconds)
	}

	// The last songs gone too: the last one left, not an index off the end.
	if err := a.DeleteTrack(tracks[3].ID); err != nil {
		t.Fatal(err)
	}
	got = restart(a).PlayerSession()
	if !sameNames(queueNames(got), "One") || got.Index != 0 || got.PositionSeconds != 0 {
		t.Fatalf("got %v at %d, %v", queueNames(got), got.Index, got.PositionSeconds)
	}

	// Nothing left at all: an empty session.
	if err := a.DeleteTrack(tracks[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := restart(a).PlayerSession(); len(got.Queue) != 0 || got.Index != 0 || got.PositionSeconds != 0 {
		t.Fatalf("got %+v", got)
	}
}

// TestPlayerSessionOtherTakeStartsFromTheTop: the saved take is gone but the
// song has another; it plays that one, and the old position — a place in a
// different recording — is not carried over.
func TestPlayerSessionOtherTakeStartsFromTheTop(t *testing.T) {
	a := newTestApp(t)
	tracks := sessionLibrary(t, a, "It Knows")
	other := filepath.Join(t.TempDir(), "second.mp3")
	if err := os.WriteFile(other, []byte("bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	withBoth, err := a.ImportTrackFile(tracks[0].ID, other, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ReportPlayerSession(PlayerSessionReport{Queue: []PlayerSessionEntry{entryOf(tracks[0])}, PositionSeconds: 50}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(tracks[0].Files[0].Path); err != nil {
		t.Fatal(err)
	}
	got := restart(a).PlayerSession()
	if len(got.Queue) != 1 || got.Queue[0].FileID != withBoth.Files[1].ID || got.PositionSeconds != 0 {
		t.Fatalf("got %+v", got)
	}
}

// TestPlayerSessionUnreadableRowIsNothingSaved: a damaged or older-shaped row
// is an empty player, not a failed launch.
func TestPlayerSessionUnreadableRowIsNothingSaved(t *testing.T) {
	a := newTestApp(t)
	for _, raw := range []string{"{not json", `{"v":99,"queue":[{"trackId":"x"}]}`} {
		if err := a.store.setSetting(playerSessionSetting, raw); err != nil {
			t.Fatal(err)
		}
		if got := a.PlayerSession(); got.Queue == nil || len(got.Queue) != 0 {
			t.Fatalf("%q: %+v", raw, got)
		}
	}
}

// TestCleanReport: what the window sends is made safe before it is kept.
func TestCleanReport(t *testing.T) {
	e := func(id string) PlayerSessionEntry { return PlayerSessionEntry{TrackID: id, FileID: "f" + id} }
	cases := []struct {
		name      string
		in        PlayerSessionReport
		wantLen   int
		wantIndex int
		wantPos   float64
	}{
		{"bad position", PlayerSessionReport{Queue: []PlayerSessionEntry{e("a")}, PositionSeconds: math.NaN()}, 1, 0, 0},
		{"negative position", PlayerSessionReport{Queue: []PlayerSessionEntry{e("a")}, PositionSeconds: -4}, 1, 0, 0},
		{"index past the end", PlayerSessionReport{Queue: []PlayerSessionEntry{e("a"), e("b")}, Index: 7, PositionSeconds: 3}, 2, 1, 0},
		{"blank entry before current", PlayerSessionReport{Queue: []PlayerSessionEntry{{}, e("a"), e("b")}, Index: 2, PositionSeconds: 3}, 2, 1, 3},
		{"blank current", PlayerSessionReport{Queue: []PlayerSessionEntry{e("a"), {}, e("b")}, Index: 1, PositionSeconds: 3}, 2, 0, 0},
	}
	for _, c := range cases {
		got := cleanReport(c.in)
		if got == nil || len(got.Queue) != c.wantLen || got.Index != c.wantIndex || got.PositionSeconds != c.wantPos {
			t.Errorf("%s: got %+v", c.name, got)
		}
	}
	if cleanReport(PlayerSessionReport{Queue: []PlayerSessionEntry{{}}}) != nil {
		t.Error("a queue of nothing was kept")
	}
}
