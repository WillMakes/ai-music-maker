package app

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// ---------------------------------------------------------------------------
// Which Suno songs are already here
//
// The Suno browser used to mark a song as imported only when suno_imports had
// its clip — so every song made here with "Create via Suno MCP", or recorded
// off Suno's player onto its track, was offered for import as if it were new,
// and importing it would have made a second copy of a song the library has.
//
// A song is matched to the library by what is certain first, and only then by
// what is likely:
//
//  1. Its clip id, from any of the places this app writes one: an import
//     (suno_imports), a take filed from it (track_files.suno_clip, written by
//     the album run's download and by the extension's recording), or a clip
//     the album run made for a track (suno_track_clips 'run', written as Suno
//     answers audio-create, so a song made here and never downloaded counts),
//     or the producer's own "this is that track" ('linked').
//  2. For songs from before any of those ids were kept, the title has to be a
//     track's name (normalizeTitle) and something else has to agree: the
//     style prompt exactly as the run sends it, or a take without a clip whose
//     length is the song's to the second. One such track is a match; two is
//     not guessed at.
//  3. A title with nothing else agreeing, several tracks that agree, or a
//     style prompt that is exactly one track's under another name, is left for
//     the producer to review — a song kept out of the library by a wrong match
//     is worse than one they are asked about.
//
// Matching only reads. The producer's answers to a review are rows in
// suno_track_clips ('linked', 'rejected'), and nothing here ever writes to a
// track, a take, or an import.
// ---------------------------------------------------------------------------

// Where a song in the Suno browser stands against the library.
const (
	sunoMatchInLibrary = "in_library" // already here; not offered for import
	sunoMatchNew       = "new"        // nothing here is this song
	sunoMatchReview    = "review"     // something here might be; the producer decides
	// Set by the browser, not the match: Suno has no finished audio for it.
	sunoMatchUnavailable = "unavailable"
)

// How an in-library song was matched, strongest first.
const (
	sunoByTake       = "take"        // a take was filed from this clip
	sunoByImport     = "import"      // imported before
	sunoByRun        = "run"         // made for a track by "Create via Suno MCP"
	sunoByLinked     = "linked"      // the producer said which track it is
	sunoByTitleStyle = "title_style" // older record: its name and exact style prompt
	sunoByTitleTake  = "title_take"  // older record: its name and a take of its length
)

// Rows of suno_track_clips.
const (
	sunoClipFromRun  = "run"
	sunoClipLinked   = "linked"
	sunoClipRejected = "rejected"
)

// sunoTakeTolerance is how far apart, in seconds, a take and a song can be and
// still be the same file. A take's length is stored whole (track_files.seconds)
// and Suno's to the tenth, so the rounding alone is up to a second.
const sunoTakeTolerance = 1.5

// SunoMatchTrack is a track a song is on, or may be.
type SunoMatchTrack struct {
	TrackID    string `json:"trackId"`
	TrackName  string `json:"trackName"`
	AlbumID    string `json:"albumId"`
	AlbumName  string `json:"albumName"`
	ArtistID   string `json:"artistId"`
	ArtistName string `json:"artistName"`
	// HasTake is a take of this very song on the track.
	HasTake bool `json:"hasTake"`
	// Why is what agreed, for a review: "title", "style", "length".
	Why []string `json:"why"`
}

// SunoLibraryMatch is one song's standing.
type SunoLibraryMatch struct {
	State string `json:"state"`
	// By is the strongest thing that matched an in-library song.
	By string `json:"by"`
	// Note says why, in words the page shows as they are.
	Note string `json:"note"`
	// Tracks are the tracks an in-library song is on; Candidates the tracks a
	// song under review might be.
	Tracks     []SunoMatchTrack `json:"tracks"`
	Candidates []SunoMatchTrack `json:"candidates"`
	// HasAudio is the song's audio being here: a take, or an import's file.
	HasAudio bool `json:"hasAudio"`
	// Imported is suno_imports having it, whatever else matched.
	Imported bool `json:"imported"`
}

// sunoMatchIndex is what the library knows, read once for a page of songs.
type sunoMatchIndex struct {
	tracks  map[string]SunoMatchTrack
	prompts map[string]string
	order   []string
	byTitle map[string][]string
	byStyle map[string][]string
	// clipTakes: clip -> tracks with a take filed from it.
	clipTakes map[string][]string
	// plainTakes: track -> lengths of its takes with no clip.
	plainTakes map[string][]int
	// links: clip -> track -> source.
	links   map[string]map[string]string
	imports map[string]SunoImport
}

// sunoStyleKey is a style prompt as the run sends it (trimmed, cut to Suno's
// limit), with case and spacing folded — Suno has been seen to keep a prompt
// exactly, but a hand-pasted one picks up a stray space.
func sunoStyleKey(s string) string {
	s = clip(strings.TrimSpace(s), sunoStyleLimit)
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// loadSunoMatchIndex reads every track, take and recorded clip, plus the
// imports of the clips asked about. The library is hundreds of tracks, not
// millions; one read of each is cheaper than a query per song.
func (s *Store) loadSunoMatchIndex(clipIDs []string) (*sunoMatchIndex, error) {
	idx := &sunoMatchIndex{
		tracks: map[string]SunoMatchTrack{}, prompts: map[string]string{},
		byTitle: map[string][]string{}, byStyle: map[string][]string{},
		clipTakes: map[string][]string{}, plainTakes: map[string][]int{},
		links: map[string]map[string]string{}, imports: map[string]SunoImport{},
	}
	if s == nil || s.db == nil {
		return idx, nil
	}
	rows, err := s.db.Query(`SELECT t.id, t.name, t.prompt, t.album_id, COALESCE(al.name, ''),
			COALESCE(ar.id, ''), COALESCE(ar.name, '')
		FROM tracks t
		LEFT JOIN albums al ON al.id = t.album_id
		LEFT JOIN artists ar ON ar.id = al.artist_id
		ORDER BY al.created_at, t.position, t.created_at`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t SunoMatchTrack
		var prompt string
		if err := rows.Scan(&t.TrackID, &t.TrackName, &prompt, &t.AlbumID, &t.AlbumName,
			&t.ArtistID, &t.ArtistName); err != nil {
			rows.Close()
			return nil, err
		}
		t.Why = []string{}
		idx.tracks[t.TrackID] = t
		idx.prompts[t.TrackID] = prompt
		idx.order = append(idx.order, t.TrackID)
		if key := normalizeTitle(t.TrackName); key != "" {
			idx.byTitle[key] = append(idx.byTitle[key], t.TrackID)
		}
		if key := sunoStyleKey(prompt); key != "" {
			idx.byStyle[key] = append(idx.byStyle[key], t.TrackID)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Joined through tracks, so a deleted track's takes and clips drop out.
	rows, err = s.db.Query(`SELECT f.track_id, f.suno_clip, f.seconds
		FROM track_files f JOIN tracks t ON t.id = f.track_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var trackID, clipID string
		var seconds int
		if err := rows.Scan(&trackID, &clipID, &seconds); err != nil {
			rows.Close()
			return nil, err
		}
		if clipID != "" {
			idx.clipTakes[clipID] = appendOnce(idx.clipTakes[clipID], trackID)
		} else if seconds > 0 {
			idx.plainTakes[trackID] = append(idx.plainTakes[trackID], seconds)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(clipIDs) == 0 {
		return idx, nil
	}
	args := make([]any, len(clipIDs))
	for i, id := range clipIDs {
		args[i] = id
	}
	rows, err = s.db.Query(`SELECT c.clip_id, c.track_id, c.source FROM suno_track_clips c
		JOIN tracks t ON t.id = c.track_id
		WHERE c.clip_id IN (?`+strings.Repeat(", ?", len(clipIDs)-1)+`) ORDER BY c.at`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var clipID, trackID, source string
		if err := rows.Scan(&clipID, &trackID, &source); err != nil {
			rows.Close()
			return nil, err
		}
		if idx.links[clipID] == nil {
			idx.links[clipID] = map[string]string{}
		}
		idx.links[clipID][trackID] = source
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range clipIDs {
		imp, found, err := s.sunoImportByClip(id)
		if err != nil {
			return nil, err
		}
		if found {
			idx.imports[id] = imp
		}
	}
	return idx, nil
}

func appendOnce(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// match places one song.
func (idx *sunoMatchIndex) match(clipID, title, style string, seconds float64) SunoLibraryMatch {
	out := SunoLibraryMatch{State: sunoMatchNew, Tracks: []SunoMatchTrack{}, Candidates: []SunoMatchTrack{}}
	seen := map[string]int{}
	add := func(trackID string, hasTake bool) {
		t, ok := idx.tracks[trackID]
		if !ok {
			return
		}
		if i, dup := seen[trackID]; dup {
			out.Tracks[i].HasTake = out.Tracks[i].HasTake || hasTake
			return
		}
		t.HasTake = hasTake
		seen[trackID] = len(out.Tracks)
		out.Tracks = append(out.Tracks, t)
	}
	by := func(b string) {
		if out.By == "" {
			out.By = b
		}
	}

	// 1. By its id. Strongest first, so By says the most certain thing.
	if takes := idx.clipTakes[clipID]; len(takes) > 0 {
		by(sunoByTake)
		out.HasAudio = true
		for _, id := range takes {
			add(id, true)
		}
	}
	if imp, ok := idx.imports[clipID]; ok {
		by(sunoByImport)
		out.Imported = true
		if imp.AudioState == sunoAudioFiled {
			out.HasAudio = true
		}
		for _, t := range imp.Tracks {
			add(t.TrackID, false)
		}
	}
	rejected := map[string]bool{}
	for _, source := range []string{sunoClipFromRun, sunoClipLinked} {
		for _, trackID := range idx.order {
			if idx.links[clipID][trackID] == source {
				if source == sunoClipFromRun {
					by(sunoByRun)
				} else {
					by(sunoByLinked)
				}
				add(trackID, false)
			}
		}
	}
	for trackID, source := range idx.links[clipID] {
		if source == sunoClipRejected {
			rejected[trackID] = true
		}
	}
	if out.By != "" {
		out.State = sunoMatchInLibrary
		out.Note = sunoMatchNote(out)
		return out
	}

	// 2. By what it says, for records from before ids were kept.
	styleKey := sunoStyleKey(style)
	evidence := func(trackID string) []string {
		why := []string{}
		if styleKey != "" && sunoStyleKey(idx.prompts[trackID]) == styleKey {
			why = append(why, "style")
		}
		if seconds > 0 {
			for _, s := range idx.plainTakes[trackID] {
				if math.Abs(float64(s)-seconds) <= sunoTakeTolerance {
					why = append(why, "length")
					break
				}
			}
		}
		return why
	}
	candidate := func(trackID string, why []string) SunoMatchTrack {
		t := idx.tracks[trackID]
		t.Why = why
		t.HasTake = slices.Contains(why, "length")
		return t
	}
	titled := []string{}
	if key := normalizeTitle(title); key != "" {
		for _, id := range idx.byTitle[key] {
			if !rejected[id] {
				titled = append(titled, id)
			}
		}
	}
	strong := []SunoMatchTrack{}
	weak := []SunoMatchTrack{}
	for _, id := range titled {
		if why := evidence(id); len(why) > 0 {
			strong = append(strong, candidate(id, append([]string{"title"}, why...)))
		} else {
			weak = append(weak, candidate(id, []string{"title"}))
		}
	}
	switch {
	case len(strong) == 1:
		out.State = sunoMatchInLibrary
		if slices.Contains(strong[0].Why, "style") {
			out.By = sunoByTitleStyle
		} else {
			out.By = sunoByTitleTake
		}
		out.HasAudio = strong[0].HasTake
		out.Tracks = strong
		out.Note = sunoMatchNote(out)
		return out
	case len(strong) > 1:
		out.State = sunoMatchReview
		out.Candidates = strong
		out.Note = fmt.Sprintf("%d tracks have this title and match it — choose which it is, or import it as its own song.", len(strong))
		return out
	case len(weak) > 0:
		out.State = sunoMatchReview
		out.Candidates = weak
		if len(weak) == 1 {
			out.Note = "A track has this title, but neither its style prompt nor a take's length matches this song."
		} else {
			out.Note = fmt.Sprintf("%d tracks have this title, and none matches its style prompt or a take's length.", len(weak))
		}
		return out
	}
	// 3. The same exact prompt under another name: renamed here, perhaps.
	// Only when one track has it — a prompt shared across an album says
	// nothing about which song this is.
	// Counted before the producer's rejections: a prompt three tracks share is
	// still shared when two of them have been ruled out.
	if styleKey != "" {
		same := idx.byStyle[styleKey]
		if len(same) == 1 && !rejected[same[0]] {
			why := evidence(same[0])
			out.State = sunoMatchReview
			out.Candidates = []SunoMatchTrack{candidate(same[0], why)}
			out.Note = "Its style prompt is exactly a track's here under another title — renamed after it was made?"
		}
	}
	return out
}

// sunoMatchNote says why an in-library song is in the library.
func sunoMatchNote(m SunoLibraryMatch) string {
	where := "a track"
	if len(m.Tracks) == 1 {
		where = m.Tracks[0].TrackName
		if m.Tracks[0].AlbumName != "" {
			where += " — " + m.Tracks[0].AlbumName
		}
	} else if len(m.Tracks) > 1 {
		where = fmt.Sprintf("%d tracks", len(m.Tracks))
	}
	audio := ""
	if !m.HasAudio {
		audio = " Its audio is not downloaded here."
	}
	switch m.By {
	case sunoByTake:
		return "Saved as a take on " + where + "."
	case sunoByImport:
		if len(m.Tracks) == 0 {
			return "Imported, not on an album yet." + audio
		}
		return "Imported, on " + where + "." + audio
	case sunoByRun:
		return "Made here with Create via Suno MCP for " + where + "." + audio
	case sunoByLinked:
		return "You matched it to " + where + "." + audio
	case sunoByTitleStyle:
		return "Matched to " + where + " by its title and exact style prompt." + audio
	case sunoByTitleTake:
		return "Matched to " + where + " by its title and a take of the same length."
	}
	return ""
}

// ---------------------------------------------------------------------------
// The producer's answers
// ---------------------------------------------------------------------------

// ResolveSunoSongMatch records the producer's answer about a song in the Suno
// browser: "link" says it is this track's song, "reject" says it is not (so a
// title match stops offering that track), and "clear" takes either back. A
// link is what the album run would have recorded had it made the song, so the
// song counts as in the library from then on. Asking twice changes nothing.
func (a *App) ResolveSunoSongMatch(clipID, trackID, decision string) error {
	if a.store == nil {
		return errNoStore
	}
	clipID = strings.ToLower(strings.TrimSpace(clipID))
	if !sunoClipPattern.MatchString(clipID) {
		return fmt.Errorf("%q is not a Suno song id", clipID)
	}
	if _, err := a.store.track(trackID); err != nil {
		return err
	}
	var err error
	switch decision {
	case "link":
		err = a.store.setSunoTrackClip(clipID, trackID, sunoClipLinked)
	case "reject":
		err = a.store.setSunoTrackClip(clipID, trackID, sunoClipRejected)
	case "clear":
		err = a.store.clearSunoTrackClip(clipID, trackID)
	default:
		return errors.New(`decision is "link", "reject" or "clear"`)
	}
	if err != nil {
		return err
	}
	a.store.changed(scopeSunoImports)
	return nil
}

// recordSunoRunClips keeps the clips a run made for a track. A clip already
// recorded either way keeps what it has: the producer's word, or the first
// run's, is not overwritten by a retry answering the same ids.
func (s *Store) recordSunoRunClips(trackID, runID string, clipIDs []string) error {
	if s == nil || s.db == nil {
		return errNoStore
	}
	at := nowStamp()
	for _, id := range clipIDs {
		id = strings.ToLower(strings.TrimSpace(id))
		if id == "" {
			continue
		}
		if _, err := s.db.Exec(`INSERT INTO suno_track_clips (clip_id, track_id, source, run_id, at)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT(clip_id, track_id) DO NOTHING`,
			id, trackID, sunoClipFromRun, runID, at); err != nil {
			return err
		}
	}
	return nil
}

// GetSunoAlbumSongCounts is, for each track on the album, how many songs are
// known to be its in Suno — made for it by a run, or linked to it by the
// producer — whether or not any was filed. The album's Suno dialog reads it so
// a track made in an earlier run, or in a run the window was closed on, is not
// made a second time without the producer seeing that it was made once.
func (a *App) GetSunoAlbumSongCounts(albumID string) (map[string]int, error) {
	if a.store == nil {
		return map[string]int{}, nil
	}
	return a.store.sunoSongsByTrack(albumID)
}

func (s *Store) sunoSongsByTrack(albumID string) (map[string]int, error) {
	out := map[string]int{}
	if s == nil || s.db == nil {
		return out, nil
	}
	rows, err := s.db.Query(`SELECT c.track_id, COUNT(*) FROM suno_track_clips c
		JOIN tracks t ON t.id = c.track_id
		WHERE t.album_id = ? AND c.source IN ('run', 'linked') GROUP BY c.track_id`, albumID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return out, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// setSunoTrackClip is the producer's answer. It does not overwrite a run's
// record with a rejection — the run made that clip for that track, which no
// answer about a title match changes.
func (s *Store) setSunoTrackClip(clipID, trackID, source string) error {
	if s == nil || s.db == nil {
		return errNoStore
	}
	_, err := s.db.Exec(`INSERT INTO suno_track_clips (clip_id, track_id, source, at)
		VALUES (?, ?, ?, ?) ON CONFLICT(clip_id, track_id) DO UPDATE
		SET source = excluded.source, at = excluded.at WHERE suno_track_clips.source <> 'run'`,
		clipID, trackID, source, nowStamp())
	return err
}

func (s *Store) clearSunoTrackClip(clipID, trackID string) error {
	if s == nil || s.db == nil {
		return errNoStore
	}
	_, err := s.db.Exec(`DELETE FROM suno_track_clips
		WHERE clip_id = ? AND track_id = ? AND source <> 'run'`, clipID, trackID)
	return err
}

// sunoTrackClipTracks is the tracks a clip was made for here or linked to.
func (s *Store) sunoTrackClipTracks(clipID string) ([]string, error) {
	out := []string{}
	if s == nil || s.db == nil {
		return out, nil
	}
	rows, err := s.db.Query(`SELECT c.track_id FROM suno_track_clips c
		JOIN tracks t ON t.id = c.track_id
		WHERE c.clip_id = ? AND c.source IN ('run', 'linked') ORDER BY c.at`, clipID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return out, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
