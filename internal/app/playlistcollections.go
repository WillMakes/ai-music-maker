package app

import (
	"fmt"
	"strings"
)

// ---------------------------------------------------------------------------
// Whole albums and artists into a playlist
//
// The same action a track has (#107), from an album's page and an artist's:
// pick a playlist or name a new one, and every song of the record — or of the
// discography — goes on the end in the order it plays in (playback.go): an
// album by running order, an artist's albums oldest first.
//
// Every track counts, as it does for one track's button: a song still waiting
// on its take is part of the record, and the playlist page already shows which
// entries can play. A song already in the playlist stays where it is and is
// counted rather than doubled — a second press of "add this album" is what
// somebody does when they cannot remember whether they did it last week.
//
// An album with no tracks, or an artist with none, is an error rather than an
// empty success, and a new playlist is only made once there is something to
// put in it: a playlist called "Late drive" with nothing in it is not what
// anybody pressing the button wanted.
// ---------------------------------------------------------------------------

// PlaylistAddResult is what a whole-record add did: the playlist as it now
// stands, how many tracks went in and how many were there already.
type PlaylistAddResult struct {
	Playlist SavedPlaylist `json:"playlist"`
	// Added is how many tracks were put on the end.
	Added int `json:"added"`
	// AlreadyThere is how many of the record's tracks the playlist held
	// before, which were left where they were.
	AlreadyThere int `json:"alreadyThere"`
	// Subject names what was added ("Night Drive", "Cassette Motel"), for the
	// message the window shows.
	Subject string `json:"subject"`
}

// AddCollectionToPlaylist puts every track of an album or an artist at the end
// of an existing playlist. kind is "album" or "artist".
func (a *App) AddCollectionToPlaylist(playlistID, kind, id string) (PlaylistAddResult, error) {
	if a.store == nil {
		return PlaylistAddResult{}, errNoStore
	}
	if _, err := a.store.playlist(playlistID); err != nil {
		return PlaylistAddResult{}, err
	}
	subject, trackIDs, err := a.collectionTracks(kind, id)
	if err != nil {
		return PlaylistAddResult{}, err
	}
	added, err := a.store.addTracksToPlaylist(playlistID, trackIDs)
	if err != nil {
		return PlaylistAddResult{}, err
	}
	if added > 0 {
		a.store.changed(scopePlaylists)
	}
	playlist, err := a.playlistWithEntries(playlistID)
	if err != nil {
		return PlaylistAddResult{}, err
	}
	return PlaylistAddResult{
		Playlist:     playlist,
		Added:        added,
		AlreadyThere: len(trackIDs) - added,
		Subject:      subject,
	}, nil
}

// NewPlaylistFromCollection makes a playlist with every track of an album or an
// artist in it. The tracks are read first, so nothing is made for a record with
// no songs, and the playlist and its entries are written in one transaction.
func (a *App) NewPlaylistFromCollection(name, kind, id string) (PlaylistAddResult, error) {
	if a.store == nil {
		return PlaylistAddResult{}, errNoStore
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return PlaylistAddResult{}, fmt.Errorf("a playlist needs a name")
	}
	subject, trackIDs, err := a.collectionTracks(kind, id)
	if err != nil {
		return PlaylistAddResult{}, err
	}
	playlistID, err := a.store.createPlaylistWithTracks(name, trackIDs)
	if err != nil {
		return PlaylistAddResult{}, err
	}
	a.store.changed(scopePlaylists)
	playlist, err := a.playlistWithEntries(playlistID)
	if err != nil {
		return PlaylistAddResult{}, err
	}
	return PlaylistAddResult{Playlist: playlist, Added: len(trackIDs), Subject: subject}, nil
}

// collectionTracks names an album's or an artist's tracks in playing order,
// and what to call the subject. Either one missing, or holding no tracks, is
// an error saying so.
func (a *App) collectionTracks(kind, id string) (string, []string, error) {
	var albums []Album
	var subject string
	switch kind {
	case "album":
		album, err := a.store.album(id)
		if err != nil {
			return "", nil, fmt.Errorf("that album is no longer in the library")
		}
		albums, subject = []Album{album}, album.Name
	case "artist":
		artist, err := a.store.artist(id)
		if err != nil {
			return "", nil, fmt.Errorf("that artist is no longer in the library")
		}
		subject = artist.Name
		if albums, err = a.store.listAlbums(artist.ID); err != nil {
			return "", nil, err
		}
	default:
		return "", nil, fmt.Errorf("only an album or an artist can be added this way, not %q", kind)
	}
	ids := []string{}
	for _, album := range albums {
		tracks, err := a.store.listTracks(album.ID)
		if err != nil {
			return "", nil, err
		}
		for _, track := range tracks {
			ids = append(ids, track.ID)
		}
	}
	if len(ids) == 0 {
		return "", nil, fmt.Errorf("%s has no tracks to add yet", subject)
	}
	return subject, ids, nil
}

// addTracksToPlaylist appends the tracks not already in the playlist, in the
// order given, in one transaction, and reports how many went in. A track named
// twice in trackIDs goes in once.
func (s *Store) addTracksToPlaylist(playlistID string, trackIDs []string) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	present := map[string]bool{}
	rows, err := tx.Query(`SELECT track_id FROM playlist_tracks WHERE playlist_id = ?`, playlistID)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		present[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	var position int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(position), 0) FROM playlist_tracks WHERE playlist_id = ?`,
		playlistID).Scan(&position); err != nil {
		return 0, err
	}
	now := nowStamp()
	added := 0
	for _, trackID := range trackIDs {
		if present[trackID] {
			continue
		}
		position++
		if _, err := tx.Exec(
			`INSERT INTO playlist_tracks (id, playlist_id, track_id, position, at) VALUES (?, ?, ?, ?, ?)`,
			newID("ple"), playlistID, trackID, position, now); err != nil {
			return 0, err
		}
		present[trackID] = true
		added++
	}
	if added == 0 {
		return 0, nil
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`, now, playlistID); err != nil {
		return 0, err
	}
	return added, tx.Commit()
}

// createPlaylistWithTracks inserts a playlist and its entries together, so a
// failure part way leaves no half-filled playlist behind.
func (s *Store) createPlaylistWithTracks(name string, trackIDs []string) (string, error) {
	if s == nil || s.db == nil {
		return "", errNoStore
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	id, now := newID("pl"), nowStamp()
	if _, err := tx.Exec(
		`INSERT INTO playlists (id, name, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		id, name, now, now); err != nil {
		return "", err
	}
	seen := map[string]bool{}
	position := 0
	for _, trackID := range trackIDs {
		if seen[trackID] {
			continue
		}
		seen[trackID] = true
		position++
		if _, err := tx.Exec(
			`INSERT INTO playlist_tracks (id, playlist_id, track_id, position, at) VALUES (?, ?, ?, ?, ?)`,
			newID("ple"), id, trackID, position, now); err != nil {
			return "", err
		}
	}
	return id, tx.Commit()
}
