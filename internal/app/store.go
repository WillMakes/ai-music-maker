package app

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	// modernc.org/sqlite rather than mattn/go-sqlite3: it is pure Go, so the
	// three platform builds need no cgo toolchain and cross-compiling from any
	// one of them stays a single `wails build`.
	_ "modernc.org/sqlite"
)

// errNoStore is what a binding returns when the database could not be opened.
// Reads answer empty rather than failing — a window that cannot show its data is
// still a window somebody can read Settings in — but a write that silently did
// nothing would be a lie, so writes say so.
var errNoStore = errors.New("the AIMusicMaker database is not available")

// Setting keys used in the key/value `settings` table. Keys shared with the
// frontend are mirrored in frontend/src/lib/settings.ts — change both together.
const (
	// keyTheme holds the UI theme preference: "system" | "light" | "dark".
	keyTheme = "theme"
	// keyNavCollapsed ("true"/"false") remembers the sidebar rail's width.
	keyNavCollapsed = "nav_collapsed"
	// keyLastRoute is the route last open, as the frontend's JSON, so the app
	// reopens where it was closed. Written and read by the frontend alone; named
	// here so the key list is the whole list.
	keyLastRoute = "last_route"
	// keyMusicRoot is where finished Suno files are filed. Empty means the OS
	// music folder's AIMusicMaker directory (see musicRoot in musicdir.go) — a
	// place outside ~/.aimusicmaker on purpose: the audio is the thing that should
	// outlive an uninstall, and it belongs where a music player will find it.
	keyMusicRoot = "music_root"
	// keyDefaultTrackLength is the target length new tracks start at, in
	// seconds. Stored because a producer making an album works to one shape.
	keyDefaultTrackLength = "default_track_length"
	// keyMusicVideoGap is the silence between songs in an album's music video,
	// in seconds (#118). Unset is one second.
	keyMusicVideoGap = "music_video_gap"
	// keyOnboardingHelper is whether the setup guide opens at launch (#127):
	// "on" or "off". Unset is a fresh install, and the frontend decides it by
	// whether any AI is connected yet. Written and read by the frontend alone.
	keyOnboardingHelper = "onboarding_helper"
	// keyRecentLibrary is the artists and playlists opened lately, newest
	// first, as the frontend's JSON — what the rail's short lists and Home
	// lead with. Written and read by the frontend alone.
	keyRecentLibrary = "recent_library"
)

// Change scopes emitted on the "data:changed" event. A scope is either a
// settings key or a table name; the frontend subscribes by scope so an open page
// picks up writes made behind its back (see lib/dataChanged.ts).
const (
	scopeArtists = "artists"
	// scopeAlbums covers albums and their artwork together: the panel reads an
	// album as its cover plus its fields, and two scopes would only ever make it
	// reload twice.
	scopeAlbums = "albums"
	// scopeTracks covers tracks and the files attached to them, for the same
	// reason — importing four variations writes one track and four files, and a
	// list that reloaded per file would flicker through the import.
	scopeTracks          = "tracks"
	scopeSkills          = "skills"
	scopeBugReports      = "bug_reports"
	scopeResolvedReports = "resolved_reports"
	// scopeAIServices is reported after a provider connection changes, so an
	// open Settings page picks it up.
	scopeAIServices = "ai_services"
	// scopeYouTube is the YouTube connection changing (#121).
	scopeYouTube = "youtube"
	// scopeChats is a stored interview transcript moving (see interview.go).
	scopeChats = "chats"
	// scopePlaylists covers playlists and the tracks in them (#107), for
	// scopeTracks' reason.
	scopePlaylists = "playlists"
)

// Store wraps the SQLite database that persists all app data. The database lives
// under the user's home directory so it is shared across builds and survives
// reinstalls.
type Store struct {
	db *sql.DB
	// onChange, when set, is called with a change scope after every write — how
	// the app tells open pages their data moved underneath them (see startup's
	// "data:changed" emit). Called from whichever goroutine wrote, so the hook
	// must be safe to call concurrently.
	onChange func(scope string)
}

// changed reports a write to scope through the onChange hook (nil-safe).
func (s *Store) changed(scope string) {
	if s == nil || s.onChange == nil {
		return
	}
	s.onChange(scope)
}

// openStore opens (creating if needed) the app's database and applies the
// schema.
func openStore() (*Store, error) {
	dir, err := dataDir()
	if err != nil {
		return nil, err
	}
	store, err := openStoreAt(settleStorePath(dir))
	if err != nil {
		return nil, err
	}
	// Paths recorded before the folder was renamed (#103, see
	// datamigration.go). Not fatal: a stale attachment path is a missing
	// thumbnail, not a reason to refuse the whole library.
	if filepath.Base(dir) == dataDirName {
		legacy := filepath.Join(filepath.Dir(dir), legacyDataDirName)
		if err := store.rewriteLegacyPaths(legacy, dir); err != nil {
			log.Printf("aimusicmaker: could not update paths from %s: %v", legacy, err)
		}
	}
	return store, nil
}

// openStoreAt opens a store at an explicit path. Tests use it against a temp
// directory so they never touch the real database.
func openStoreAt(path string) (*Store, error) {
	// busy_timeout is what makes two *processes* able to share this file. The
	// window is not the only writer: the MCP server (see mcp.go) is this same
	// binary relaunched, and it writes here while the window is reading. Without
	// a timeout SQLite fails the second writer instantly rather than waiting.
	//
	// WAL is what makes the waiting short: readers do not block the writer, so a
	// page polling for changes cannot hold an insert off.
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	// SQLite allows a single writer; serialising connections avoids spurious
	// "database is locked" errors under this app's light, bursty write load.
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the underlying database handle.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// migrate creates the schema. Every statement is IF NOT EXISTS, so this runs on
// every launch and is the only place the shape of the database is stated.
func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
-- One row per artist. base_style is the technical breakdown every album under
-- this artist is combined with: the sound that makes them recognisably one
-- artist across records, as against an album's own colour.
CREATE TABLE IF NOT EXISTS artists (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL DEFAULT '',
	slug       TEXT NOT NULL DEFAULT '',
	summary    TEXT NOT NULL DEFAULT '',
	base_style TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_artists_slug ON artists(slug);
-- The references an artist's sound was decided from: YouTube or YouTube Music
-- links, each with what it was chosen for. Its own table rather than a column,
-- because deciding a style is gathering several of them and the note against
-- each one is the part that survives — a bare list of URLs a year later says
-- nothing about why any of them is there.
CREATE TABLE IF NOT EXISTS artist_inspirations (
	id          TEXT PRIMARY KEY,
	artist_id   TEXT NOT NULL,
	url         TEXT NOT NULL DEFAULT '',
	title       TEXT NOT NULL DEFAULT '',
	artist      TEXT NOT NULL DEFAULT '',
	album       TEXT NOT NULL DEFAULT '',
	artwork_url TEXT NOT NULL DEFAULT '',
	note        TEXT NOT NULL DEFAULT '',
	position    INTEGER NOT NULL DEFAULT 0,
	at          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_inspirations_artist
	ON artist_inspirations(artist_id, position);
-- Sections of an inspiration's video (see inspirationranges.go): the
-- pre-chorus, not the song. Times in milliseconds so equality is exact — a
-- breakdown is only kept while its range still has the times it was made for.
-- cite_no is the range's letter under its inspiration (1 = a), handed out
-- once. breakdown is JSON: measurements and the model's prose, kept apart.
CREATE TABLE IF NOT EXISTS inspiration_ranges (
	id             TEXT PRIMARY KEY,
	inspiration_id TEXT NOT NULL,
	artist_id      TEXT NOT NULL,
	start_ms       INTEGER NOT NULL DEFAULT 0,
	end_ms         INTEGER NOT NULL DEFAULT 0,
	label          TEXT NOT NULL DEFAULT '',
	cite_no        INTEGER NOT NULL DEFAULT 0,
	breakdown      TEXT NOT NULL DEFAULT '',
	position       INTEGER NOT NULL DEFAULT 0,
	at             TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_inspiration_ranges_artist
	ON inspiration_ranges(artist_id, inspiration_id, position);
-- Each inspiration's citation number again, in a table only builds with
-- citation keys know about. A build from before them rewrites
-- artist_inspirations whole on every save and drops the number; this is what
-- gives the reference its own number back rather than the next free one, so
-- running an older build beside this one cannot renumber what albums cite.
CREATE TABLE IF NOT EXISTS inspiration_keys (
	inspiration_id TEXT PRIMARY KEY,
	artist_id      TEXT NOT NULL,
	cite_no        INTEGER NOT NULL DEFAULT 0,
	range_seq      INTEGER NOT NULL DEFAULT 0
);
-- One row per album. artwork_file is a name under the app's artwork folder, not
-- the bytes: the album list draws every cover at once, and a base64 image in a
-- column is a payload every listing carries around to draw a thumbnail.
CREATE TABLE IF NOT EXISTS albums (
	id              TEXT PRIMARY KEY,
	artist_id       TEXT NOT NULL,
	name            TEXT NOT NULL DEFAULT '',
	slug            TEXT NOT NULL DEFAULT '',
	artwork_file    TEXT NOT NULL DEFAULT '',
	artwork_prompt  TEXT NOT NULL DEFAULT '',
	technical_style TEXT NOT NULL DEFAULT '',
	apple_music_url TEXT NOT NULL DEFAULT '',
	spotify_url     TEXT NOT NULL DEFAULT '',
	youtube_url     TEXT NOT NULL DEFAULT '',
	video_file      TEXT NOT NULL DEFAULT '',
	video_description TEXT NOT NULL DEFAULT '',
	video_youtube_id TEXT NOT NULL DEFAULT '',
	ytmusic_uploaded_at TEXT NOT NULL DEFAULT '',
	created_at      TEXT NOT NULL DEFAULT '',
	updated_at      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_albums_artist ON albums(artist_id, created_at);
-- One row per track. prompt is what gets pasted into Suno's Style field and
-- lyrics into its Lyrics field, both reachable from the browser extension.
-- target_seconds is a target rather than a measurement: it shapes the prompt,
-- and what Suno actually returns is whatever the file turns out to be.
CREATE TABLE IF NOT EXISTS tracks (
	id             TEXT PRIMARY KEY,
	album_id       TEXT NOT NULL,
	name           TEXT NOT NULL DEFAULT '',
	position       INTEGER NOT NULL DEFAULT 0,
	target_seconds INTEGER NOT NULL DEFAULT 0,
	prompt         TEXT NOT NULL DEFAULT '',
	lyrics         TEXT NOT NULL DEFAULT '',
	notes          TEXT NOT NULL DEFAULT '',
	created_at     TEXT NOT NULL DEFAULT '',
	updated_at     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_tracks_album ON tracks(album_id, position);
-- The finished files Suno gave back, one row per variation. The bytes are on
-- disk under the OS music folder (see musicdir.go) and never in the row: this is
-- audio, it is megabytes, and it belongs somewhere a music player can see it.
-- path is absolute so a file whose library the producer moved is still findable
-- from the row that named it.
CREATE TABLE IF NOT EXISTS track_files (
	id       TEXT PRIMARY KEY,
	track_id TEXT NOT NULL,
	label    TEXT NOT NULL DEFAULT '',
	name     TEXT NOT NULL DEFAULT '',
	path     TEXT NOT NULL DEFAULT '',
	bytes    INTEGER NOT NULL DEFAULT 0,
	chosen   INTEGER NOT NULL DEFAULT 0,
	at       TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_track_files_track ON track_files(track_id, at);
-- Songs imported from the producer's Suno library (see sunoimport.go), one row
-- per Suno clip — the UNIQUE clip_id is what makes importing the same song
-- again a no-op, from the window or the MCP server alike. Not tracks: an
-- import is the record of what Suno made, kept exactly (raw is Suno's whole
-- answer), and a track made from it is the producer's to change.
CREATE TABLE IF NOT EXISTS suno_imports (
	id                TEXT PRIMARY KEY,
	clip_id           TEXT NOT NULL UNIQUE,
	source            TEXT NOT NULL DEFAULT 'suno',
	title             TEXT NOT NULL DEFAULT '',
	style             TEXT NOT NULL DEFAULT '',
	negative_style    TEXT NOT NULL DEFAULT '',
	lyrics            TEXT NOT NULL DEFAULT '',
	model             TEXT NOT NULL DEFAULT '',
	kind              TEXT NOT NULL DEFAULT '',
	description       TEXT NOT NULL DEFAULT '',
	seconds           REAL NOT NULL DEFAULT 0,
	handle            TEXT NOT NULL DEFAULT '',
	visibility        TEXT NOT NULL DEFAULT '',
	song_url          TEXT NOT NULL DEFAULT '',
	cover_url         TEXT NOT NULL DEFAULT '',
	cover_file        TEXT NOT NULL DEFAULT '',
	made_from         TEXT NOT NULL DEFAULT '[]',
	source_created_at TEXT NOT NULL DEFAULT '',
	audio_state       TEXT NOT NULL DEFAULT 'none',
	audio_note        TEXT NOT NULL DEFAULT '',
	audio_path        TEXT NOT NULL DEFAULT '',
	audio_bytes       INTEGER NOT NULL DEFAULT 0,
	raw               TEXT NOT NULL DEFAULT '',
	imported_at       TEXT NOT NULL DEFAULT '',
	updated_at        TEXT NOT NULL DEFAULT ''
);
-- The tracks made from an import, on as many albums as it was assigned to.
-- Reads join through tracks, so a deleted track's row is simply never shown.
CREATE TABLE IF NOT EXISTS suno_import_tracks (
	import_id TEXT NOT NULL,
	track_id  TEXT NOT NULL,
	at        TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (import_id, track_id)
);
CREATE INDEX IF NOT EXISTS idx_suno_import_tracks_track ON suno_import_tracks(track_id);
-- Which Suno clips belong to which track when no take says so (see
-- sunomatch.go): source 'run' is a clip "Create via Suno MCP" made for the
-- track, recorded as Suno answered with its id, so a song made here and never
-- downloaded is still known for this track's; 'linked' is the producer saying
-- a song is this track's; 'rejected' is the producer saying it is not, which
-- keeps a title match from offering that track again.
CREATE TABLE IF NOT EXISTS suno_track_clips (
	clip_id  TEXT NOT NULL,
	track_id TEXT NOT NULL,
	source   TEXT NOT NULL DEFAULT 'run',
	run_id   TEXT NOT NULL DEFAULT '',
	at       TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (clip_id, track_id)
);
CREATE INDEX IF NOT EXISTS idx_suno_track_clips_track ON suno_track_clips(track_id);
-- What an import's audio measured (see soundprofile.go), one row per import.
-- Its own table so measuring never writes to suno_imports, which is Suno's
-- record and stays exactly as it came. Only a successful measurement is kept;
-- audio_path and audio_bytes say which file it was, so a new file is measured
-- again rather than answered from the old one.
CREATE TABLE IF NOT EXISTS suno_import_measurements (
	import_id    TEXT PRIMARY KEY,
	state        TEXT NOT NULL DEFAULT '',
	note         TEXT NOT NULL DEFAULT '',
	audio_path   TEXT NOT NULL DEFAULT '',
	audio_bytes  INTEGER NOT NULL DEFAULT 0,
	measurements TEXT NOT NULL DEFAULT '',
	at           TEXT NOT NULL DEFAULT ''
);
-- Sound profiles derived from imported songs (see soundprofile.go): one row
-- per version, the whole profile as JSON in body — evidence, generated text
-- and the producer's draft together, since it is only ever read whole. A
-- rerun is a new row under the same root_id; nothing overwrites a version
-- but the producer's own edits to its draft.
CREATE TABLE IF NOT EXISTS sound_profiles (
	id         TEXT PRIMARY KEY,
	root_id    TEXT NOT NULL DEFAULT '',
	parent_id  TEXT NOT NULL DEFAULT '',
	version    INTEGER NOT NULL DEFAULT 1,
	name       TEXT NOT NULL DEFAULT '',
	status     TEXT NOT NULL DEFAULT 'draft',
	body       TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sound_profiles_root ON sound_profiles(root_id, version);
-- Playlists (#107): a name, and tracks from any album in an order of the
-- producer's choosing (see playlists.go). The tracks are referenced, never
-- copied — a playlist is a way of listening to the library, and a rename or a
-- new chosen take on the track has to show through it.
CREATE TABLE IF NOT EXISTS playlists (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS playlist_tracks (
	id          TEXT PRIMARY KEY,
	playlist_id TEXT NOT NULL,
	track_id    TEXT NOT NULL,
	position    INTEGER NOT NULL DEFAULT 0,
	at          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_playlist_tracks_playlist
	ON playlist_tracks(playlist_id, position);
-- Skills written in the app, and overrides of the built-in Application Skills
-- (see skills.go). A row under a built-in's own id is an override; there is no
-- row for a built-in left at its default, which is what makes resetting a delete
-- and lets a later build improve a default nobody has edited.
CREATE TABLE IF NOT EXISTS skills (
	id          TEXT PRIMARY KEY,
	title       TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	body        TEXT NOT NULL DEFAULT '',
	-- A JSON array. Tags are a handful of short strings read as a set, never
	-- joined against anything, so a table of them would be a join to maintain
	-- for a list the app always wants whole.
	tags       TEXT NOT NULL DEFAULT '[]',
	created_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
-- One row per interview in progress (see interview.go). Keyed by what is being
-- talked about, because the three conversations are different conversations:
-- resuming an album's thread into a track's would hand somebody half a
-- discussion they never had.
CREATE TABLE IF NOT EXISTS chats (
	subject_kind TEXT NOT NULL,
	subject_id   TEXT NOT NULL,
	messages     TEXT NOT NULL DEFAULT '[]',
	at           TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (subject_kind, subject_id)
);
-- The open bug queue (see bugs.go). Rows leave this table when they are fixed
-- rather than gaining a status, so that an empty table means nothing is known to
-- be broken. created_at is what "oldest first" sorts on, and being oldest is
-- what decides which report an agent is allowed to claim.
CREATE TABLE IF NOT EXISTS bug_reports (
	id            TEXT PRIMARY KEY,
	description   TEXT NOT NULL DEFAULT '',
	route         TEXT NOT NULL DEFAULT '',
	global        INTEGER NOT NULL DEFAULT 0,
	-- What was on screen, where the page was about a record. The name is not
	-- copied here: it is joined at read time, so a rename lands on every report
	-- and a deleted record stops being offered as the example.
	subject_kind  TEXT NOT NULL DEFAULT '',
	subject_id    TEXT NOT NULL DEFAULT '',
	checked_out   INTEGER NOT NULL DEFAULT 0,
	issue_url     TEXT NOT NULL DEFAULT '',
	issue_number  INTEGER NOT NULL DEFAULT 0,
	-- The matching report in Jax, which is where this queue is watched from. 0
	-- means it has not been filed there yet.
	jax_report_id INTEGER NOT NULL DEFAULT 0,
	-- What Jax said when it declined to record a claim or a resolve (#15). A
	-- refusal is not a failure and does not stop the work; it is kept so the two
	-- queues cannot disagree in silence.
	jax_note      TEXT NOT NULL DEFAULT '',
	created_at    TEXT NOT NULL DEFAULT '',
	updated_at    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_bug_reports_queue
	ON bug_reports(checked_out, created_at);
-- Reports that were fixed, kept for good. Deliberately not the same table with a
-- flag: the open queue has to stay short enough to read at a glance.
CREATE TABLE IF NOT EXISTS resolved_reports (
	id            TEXT PRIMARY KEY,
	description   TEXT NOT NULL DEFAULT '',
	route         TEXT NOT NULL DEFAULT '',
	global        INTEGER NOT NULL DEFAULT 0,
	issue_url     TEXT NOT NULL DEFAULT '',
	issue_number  INTEGER NOT NULL DEFAULT 0,
	jax_report_id INTEGER NOT NULL DEFAULT 0,
	jax_note      TEXT NOT NULL DEFAULT '',
	created_at    TEXT NOT NULL DEFAULT '',
	resolved_at   TEXT NOT NULL DEFAULT '',
	seen          INTEGER NOT NULL DEFAULT 0,
	-- The commit the fix landed in, and where it can be read. Both stored rather
	-- than the url built from the sha when the list is drawn: this is history,
	-- and a repository that moves forge should not rewrite where a fix from two
	-- years ago was made.
	commit_sha TEXT NOT NULL DEFAULT '',
	commit_url TEXT NOT NULL DEFAULT ''
);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	if err := s.addColumns(); err != nil {
		return err
	}
	// After the columns exist: references from before citation keys get
	// theirs, in the order they were listed.
	return s.backfillCitations()
}

// addColumns widens tables that already exist.
//
// migrate's statements are all CREATE TABLE IF NOT EXISTS, which is what lets it
// run on every launch — and what makes it silently do nothing about a column
// added after somebody's database was created. Theirs is the only database that
// matters: a new one gets the column from the schema above, and every producer
// who has been running the app since before it does not.
//
// SQLite has no ADD COLUMN IF NOT EXISTS, so the duplicate is the expected
// answer on the second launch and is swallowed by name. Every entry here must be
// additive with a default — this runs unconditionally, so a statement that could
// lose data would lose it on every launch.
func (s *Store) addColumns() error {
	columns := []struct{ table, column, definition string }{
		// What Jax said when it declined to record a claim or a resolve (#15).
		{"bug_reports", "jax_note", "TEXT NOT NULL DEFAULT ''"},
		// The files on a report, as a JSON array of paths (#20, see
		// bugattachments.go).
		{"bug_reports", "attachments", "TEXT NOT NULL DEFAULT ''"},
		{"resolved_reports", "jax_note", "TEXT NOT NULL DEFAULT ''"},
		// The song's identity on a reference, grabbed at analysis time (#51).
		{"artist_inspirations", "artist", "TEXT NOT NULL DEFAULT ''"},
		{"artist_inspirations", "album", "TEXT NOT NULL DEFAULT ''"},
		{"artist_inspirations", "artwork_url", "TEXT NOT NULL DEFAULT ''"},
		// Citation keys (see inspirationranges.go): an artist's counter, so a
		// number is never handed out twice, and each reference's number and
		// its own counter for its ranges' letters. The video's length, once
		// known, is what a range is checked against.
		{"artists", "cite_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"artist_inspirations", "cite_no", "INTEGER NOT NULL DEFAULT 0"},
		{"artist_inspirations", "range_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"artist_inspirations", "duration_seconds", "REAL NOT NULL DEFAULT 0"},
		// The inspirations an album's plan cited, as citation lines.
		{"albums", "citations", "TEXT NOT NULL DEFAULT ''"},
		// The take's real playing time, read at import (#85).
		{"track_files", "seconds", "INTEGER NOT NULL DEFAULT 0"},
		// The Suno clip a take was filed from while it played (#91), so the
		// same clip heard twice is filed once.
		{"track_files", "suno_clip", "TEXT NOT NULL DEFAULT ''"},
		// Where the album's music video was filed (#118).
		{"albums", "video_file", "TEXT NOT NULL DEFAULT ''"},
		// The video's YouTube description, timestamps and all (#120).
		{"albums", "video_description", "TEXT NOT NULL DEFAULT ''"},
		// The YouTube video the album's music video was uploaded as (#122).
		{"albums", "video_youtube_id", "TEXT NOT NULL DEFAULT ''"},
		// When the album's takes went to the producer's YouTube Music library (#124).
		{"albums", "ytmusic_uploaded_at", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, c := range columns {
		_, err := s.db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s",
			c.table, c.column, c.definition))
		if err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("adding %s.%s: %w", c.table, c.column, err)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Settings
// ---------------------------------------------------------------------------

// setting reads one key, answering "" for a key nobody has written. A missing
// key and an empty value are the same thing to every caller here — "the producer
// has not chosen" — so they are not distinguished.
func (s *Store) setting(key string) (string, error) {
	if s == nil || s.db == nil {
		return "", nil
	}
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return value, err
}

func (s *Store) setSetting(key, value string) error {
	if s == nil || s.db == nil {
		return errNoStore
	}
	_, err := s.db.Exec(
		`INSERT INTO settings (key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	if err == nil {
		s.changed(key)
	}
	return err
}

// GetSetting is the frontend's read of one key.
func (a *App) GetSetting(key string) (string, error) {
	if a.store == nil {
		return "", nil
	}
	return a.store.setting(key)
}

// SetSetting is the frontend's write of one key.
func (a *App) SetSetting(key, value string) error {
	if a.store == nil {
		return errNoStore
	}
	return a.store.setSetting(key, value)
}

// ---------------------------------------------------------------------------
// Identifiers, timestamps and names
// ---------------------------------------------------------------------------

// newID mints a prefixed random id. Prefixed so an id read in a log says what it
// identifies without a lookup; random rather than sequential so two processes
// (the window and the MCP server) never mint the same one.
func newID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail in practice, and a failure here must not
		// take a save down with it. The clock is a poor id and a fine fallback.
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

// nowStamp is the one timestamp format written to the database: RFC3339 in UTC,
// which sorts as a string and so needs no date functions in any query here.
func nowStamp() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// slugify reduces a name to the lowercase, hyphenated form used for uniqueness
// and for folder names on disk. Everything that is not a letter or a digit
// becomes a separator, which is what makes it safe as a path segment on all
// three platforms.
func slugify(name string) string {
	var b strings.Builder
	lastHyphen := true // leading hyphens are dropped by starting "already at one"
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastHyphen = false
		default:
			if !lastHyphen {
				b.WriteByte('-')
				lastHyphen = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// uniqueSlug returns base, or base-2, base-3 … — whichever is not yet taken in
// table. Uniqueness is settled here rather than by letting the unique index
// reject the insert, because the caller is a person typing a name and "that
// already exists" is not a useful answer when they meant a second one.
func (s *Store) uniqueSlug(table, base, exceptID string) (string, error) {
	if base == "" {
		base = "untitled"
	}
	if s == nil || s.db == nil {
		return base, nil
	}
	for n := 1; ; n++ {
		candidate := base
		if n > 1 {
			candidate = fmt.Sprintf("%s-%d", base, n)
		}
		var found string
		// The table name is interpolated rather than bound: SQLite binds values,
		// not identifiers. Every caller passes one of this file's own constants,
		// never anything from outside the process.
		err := s.db.QueryRow(
			fmt.Sprintf(`SELECT id FROM %s WHERE slug = ? AND id <> ?`, table),
			candidate, exceptID).Scan(&found)
		if err == sql.ErrNoRows {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
	}
}
