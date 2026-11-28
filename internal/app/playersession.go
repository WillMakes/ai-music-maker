package app

import (
	"encoding/json"
	"log"
	"math"
	"sync"

	"aimusicmaker/internal/playback"
)

// ---------------------------------------------------------------------------
// The listening session, kept across a restart
//
// The queue lives in the window's player (PlayerProvider), so the window
// reports it here on every change that matters — a new queue, a different
// song, shuffle or repeat, play, pause, a seek — and each report is written to
// the settings table at once, beside the player's volume. Writing as it goes
// rather than only at the end is what keeps the session when the process does
// not get to shut down cleanly; the last word is still shutdown's, which reads
// the position from the speaker to the moment rather than from the last
// report.
//
// What is kept is the queue itself, entry by entry, not "the album that was
// pressed": a queue grows with Add to queue (#60), and rebuilding it from the
// press would lose those, and would pick up any running-order edits made
// since, putting the saved position in the wrong song.
//
// What comes back is rebuilt against the library as it is now (PlayerSession):
// a song deleted since, or one whose files have all gone, is dropped, and the
// saved place moves to the song that would have played next.
// ---------------------------------------------------------------------------

// playerSessionSetting is the settings key the session is kept under.
const playerSessionSetting = "player_session"

// playerSessionVersion names the saved shape, so a later change to it reads an
// old one as nothing saved rather than as a queue of wrong guesses.
const playerSessionVersion = 1

// PlayerSessionEntry is one queue entry as the window reports it: the song and
// the take that plays. Names, covers and stream addresses are not kept — they
// are the library's, and are read fresh on the way back.
type PlayerSessionEntry struct {
	TrackID string `json:"trackId"`
	FileID  string `json:"fileId"`
}

// PlayerSessionReport is what the window sends on every change.
type PlayerSessionReport struct {
	Queue           []PlayerSessionEntry `json:"queue"`
	Index           int                  `json:"index"`
	PositionSeconds float64              `json:"positionSeconds"`
	// DurationSeconds is the current take's length, so the restored bar can
	// say how long the song is before the take has been opened.
	DurationSeconds float64 `json:"durationSeconds"`
	Repeat          bool    `json:"repeat"`
	Shuffle         bool    `json:"shuffle"`
}

// PlayerSession is what the window restores on launch: the queue, rebuilt
// from the library, which entry is current and how far into it.
type PlayerSession struct {
	Queue           []PlayerTrack `json:"queue"`
	Index           int           `json:"index"`
	PositionSeconds float64       `json:"positionSeconds"`
	// DurationSeconds is the current take's length as last known, 0 when it
	// is not (a different take, or the current song moved).
	DurationSeconds float64 `json:"durationSeconds"`
	Repeat          bool    `json:"repeat"`
	Shuffle         bool    `json:"shuffle"`
	// Dropped is how many saved songs are no longer in the library or have
	// nothing left on disk to play.
	Dropped int `json:"dropped"`
}

// savedPlayerSession is the row's JSON.
type savedPlayerSession struct {
	Version int `json:"v"`
	PlayerSessionReport
}

// playerSessionState is the last report and the take in the speaker.
type playerSessionState struct {
	mu     sync.Mutex
	report *PlayerSessionReport
	// loaded is the take the speaker holds, so shutdown knows whether the
	// speaker's position is the current entry's or a song the window has
	// already moved on from.
	loaded string
	// closed is set by shutdown: a report still in flight from the closing
	// window must not write after the session's last word, or after the
	// database has gone.
	closed bool
}

func (s *playerSessionState) speakerLoaded(fileID string) {
	s.mu.Lock()
	s.loaded = fileID
	s.mu.Unlock()
}

// cleanPosition is a saved position made safe to seek to: NaN, infinities and
// anything before the start are the start. The far end is the window's to
// judge, once it has loaded the take and knows how long it is.
func cleanPosition(seconds float64) float64 {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		return 0
	}
	return seconds
}

// cleanReport drops entries that name no song, keeping the current one
// pointed at the same song, and makes the index and position usable. An empty
// queue answers nil: there is nothing to keep.
func cleanReport(r PlayerSessionReport) *PlayerSessionReport {
	out := PlayerSessionReport{
		Queue:           []PlayerSessionEntry{},
		PositionSeconds: cleanPosition(r.PositionSeconds),
		DurationSeconds: cleanPosition(r.DurationSeconds),
		Repeat:          r.Repeat,
		Shuffle:         r.Shuffle,
	}
	index := -1
	for i, entry := range r.Queue {
		if entry.TrackID == "" {
			continue
		}
		// The current entry, or the nearest kept one to it: the last kept at
		// or before it, else the first after it.
		if i <= r.Index || index < 0 {
			index = len(out.Queue)
		}
		out.Queue = append(out.Queue, entry)
	}
	if len(out.Queue) == 0 {
		return nil
	}
	if r.Index < 0 || r.Index >= len(r.Queue) || r.Queue[r.Index].TrackID == "" {
		out.PositionSeconds, out.DurationSeconds = 0, 0
	}
	out.Index = max(index, 0)
	return &out
}

// ReportPlayerSession records the window's queue for the next launch. An
// empty queue forgets the saved one: the producer cleared it, and a cleared
// queue coming back on the next launch would be a queue they cannot get rid of.
func (a *App) ReportPlayerSession(report PlayerSessionReport) error {
	a.session.mu.Lock()
	defer a.session.mu.Unlock()
	if a.session.closed {
		return nil
	}
	a.session.report = cleanReport(report)
	return a.writePlayerSessionLocked()
}

// writePlayerSessionLocked saves the last report, or forgets the saved session
// when there is none. Called with session.mu held, which is what keeps two
// reports' writes, and shutdown's, in the order they were made.
func (a *App) writePlayerSessionLocked() error {
	if a.store == nil {
		return errNoStore
	}
	if a.session.report == nil {
		return a.store.setSetting(playerSessionSetting, "")
	}
	raw, err := json.Marshal(savedPlayerSession{Version: playerSessionVersion, PlayerSessionReport: *a.session.report})
	if err != nil {
		return err
	}
	return a.store.setSetting(playerSessionSetting, string(raw))
}

// speakerNow is the speaker's state, or nothing when it never opened. A
// variable so a test can stand in for the audio device.
var speakerNow = func(a *App) (playback.State, bool) {
	if a.speaker == nil {
		return playback.State{}, false
	}
	return a.speaker.State(), true
}

// savePlayerSessionAtShutdown writes the session's last word: the last report
// with the position the speaker is at now, when the speaker holds the current
// entry's take. A window that reported nothing this run — closed before its
// restore was read — leaves the saved session as it was.
func (a *App) savePlayerSessionAtShutdown() {
	a.session.mu.Lock()
	defer a.session.mu.Unlock()
	if a.session.closed {
		return
	}
	a.session.closed = true
	r := a.session.report
	if r == nil {
		return
	}
	if r.Index < len(r.Queue) && a.session.loaded != "" && a.session.loaded == r.Queue[r.Index].FileID {
		if state, ok := speakerNow(a); ok && state.Loaded {
			r.PositionSeconds = cleanPosition(state.Position)
			if state.Duration > 0 {
				r.DurationSeconds = state.Duration
			}
		}
	}
	if err := a.writePlayerSessionLocked(); err != nil && err != errNoStore {
		log.Printf("aimusicmaker: saving the player's queue: %v", err)
	}
}

// PlayerSession is the saved session, rebuilt against the library: what the
// window restores on launch. Nothing saved, or a saved row that does not
// read, is an empty session rather than an error — the player starts empty,
// as it always did.
func (a *App) PlayerSession() PlayerSession {
	out := PlayerSession{Queue: []PlayerTrack{}}
	raw, err := a.store.setting(playerSessionSetting)
	if err != nil || raw == "" {
		return out
	}
	var saved savedPlayerSession
	if json.Unmarshal([]byte(raw), &saved) != nil || saved.Version != playerSessionVersion {
		return out
	}
	out.Repeat, out.Shuffle = saved.Repeat, saved.Shuffle

	albums := map[string]Album{}
	current := -1
	for i, entry := range saved.Queue {
		built, ok := a.sessionEntry(entry, albums)
		if !ok {
			out.Dropped++
			continue
		}
		// The current song, or — when it is gone — the one that would have
		// played after it, from its start.
		if current < 0 && i >= saved.Index {
			current = len(out.Queue)
			// A position is a place in one take; in another take of the song
			// it is nowhere in particular, so that one starts from the top.
			if i == saved.Index && built.FileID == entry.FileID {
				out.PositionSeconds = cleanPosition(saved.PositionSeconds)
				out.DurationSeconds = cleanPosition(saved.DurationSeconds)
			}
		}
		out.Queue = append(out.Queue, built)
	}
	if len(out.Queue) == 0 {
		out.PositionSeconds = 0
		return out
	}
	if current < 0 {
		// Everything from the current song on is gone: the last that is left,
		// from its start, rather than an index past the end of the queue.
		current = len(out.Queue) - 1
	}
	out.Index = current
	return out
}

// sessionEntry rebuilds one saved entry: the same take when it is still there
// to play — the saved position is a place in that take — and otherwise the
// one the song's own play button would play now.
func (a *App) sessionEntry(entry PlayerSessionEntry, albums map[string]Album) (PlayerTrack, bool) {
	if entry.TrackID == "" {
		return PlayerTrack{}, false
	}
	track, err := a.GetTrack(entry.TrackID)
	if err != nil || track.ID == "" {
		return PlayerTrack{}, false
	}
	album, known := albums[track.AlbumID]
	if !known {
		if album, err = a.GetAlbum(track.AlbumID); err != nil {
			return PlayerTrack{}, false
		}
		albums[track.AlbumID] = album
	}
	for _, f := range track.Files {
		if f.ID == entry.FileID && !f.Missing {
			track.Files = []TrackFile{f}
			break
		}
	}
	missing := 0
	built := a.appendPlayable(nil, album, []Track{track}, &missing)
	if len(built) != 1 {
		return PlayerTrack{}, false
	}
	return built[0], true
}
