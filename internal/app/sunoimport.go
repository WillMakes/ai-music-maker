package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"aimusicmaker/internal/mcpclient"
)

// ---------------------------------------------------------------------------
// Importing songs already in the producer's Suno library
//
// The reverse of sunomcp.go: there a track written here becomes songs in Suno;
// here a song made in Suno — on suno.com, or by an earlier run whose take was
// never filed — becomes a record here. Through the same sign-in, never a second
// one.
//
// An import is not a track. It is the song as Suno knows it, kept in a table of
// its own (suno_imports) with Suno's title, style, lyrics and ids exactly as
// they came — and the whole answer verbatim beside them — because a track is
// the producer's to edit and an import is the record of where it came from.
// Assigning one to an album makes a track from it there; assigning it to a
// second album makes a second track, and the import, with its original prompt,
// is untouched by anything done to either.
//
// Read against Suno's live tools/list (server 5fa774a, 2026-11-26), not the
// docs; see docs/suno-mcp.md. What shapes this file:
//
//   - library-list / library-search / playlists-list-clips page the library
//     but leave out metadata.lyrics, so each import reads audio-retrieve,
//     which has them for the producer's own songs. Every one of those reads is
//     free.
//   - The audio is only reachable through audio-download, which on this
//     account answers requires_credit: one *download credit* per song. Asking
//     without confirm costs nothing, so an import always asks, takes the file
//     when Suno hands it over free, and spends a credit only when the producer
//     approved it, up to the number they approved. Without that the song is
//     imported with its metadata and marked as needing a credit; the
//     extension's recording (sunocapture.go) can still file it for nothing.
//   - Covers are on Suno's public CDN and cost nothing.
// ---------------------------------------------------------------------------

// sunoImportEvent carries each song's outcome to the window as it lands.
const sunoImportEvent = "sunoimport:progress"

// scopeSunoImports is reported after an import or an assignment changes.
const scopeSunoImports = "suno_imports"

// sunoImportSource is what every import's provenance says.
const sunoImportSource = "suno"

// sunoImportFolder is where imported audio waits, under the music root, until
// it is assigned to an album (and copied into that album's folder).
const sunoImportFolder = "Suno imports"

// How each song in an import went.
const (
	sunoImported    = "imported"    // new, with whatever audio it could have
	sunoAlready     = "already"     // imported before; nothing written
	sunoAudioAdded  = "audio_added" // imported before, and now has its audio
	sunoUnavailable = "unavailable" // Suno has no finished song under this id
	sunoImportFail  = "failed"      // Suno or this app could not do it
	sunoStopped     = "stopped"     // the import was stopped before this song
)

// Where an import's audio stands.
const (
	sunoAudioNone        = "none"         // not asked for
	sunoAudioFiled       = "filed"        // on disk
	sunoAudioNeedsCredit = "needs_credit" // Suno wants a download credit the producer did not approve
	sunoAudioFailed      = "failed"       // asked for, and it went wrong
)

// sunoImportParallel is how many songs are read from Suno at once.
const sunoImportParallel = 3

// sunoToolsFresh is how long a tools/list read stays good enough to browse
// with. Browsing pages through the library; reading the list on every page
// would double the calls to learn nothing new.
const sunoToolsFresh = 10 * time.Minute

var errSunoNeedsCredit = errors.New("Suno wants a download credit for this song")

// SunoSong is one song as the library lists it, for the browser.
type SunoSong struct {
	ClipID     string  `json:"clipId"`
	Title      string  `json:"title"`
	Style      string  `json:"style"`
	Seconds    float64 `json:"seconds"`
	Model      string  `json:"model"`
	Kind       string  `json:"kind"`
	Status     string  `json:"status"`
	Visibility string  `json:"visibility"`
	CreatedAt  string  `json:"createdAt"`
	SongURL    string  `json:"songUrl"`
	CoverURL   string  `json:"coverUrl"`
	// ImportID is set when this song was imported already.
	ImportID string `json:"importId"`
	// Library is whether the song is here already — imported, a take, made
	// here, or matched by an older record — or needs the producer to say
	// (sunomatch.go).
	Library SunoLibraryMatch `json:"library"`
}

// SunoBrowseQuery is which page of the library to list.
type SunoBrowseQuery struct {
	// Text searches titles and styles (library-search); empty lists all.
	Text string `json:"text"`
	// WorkspaceID or PlaylistID narrow it to one; a playlist wins over a
	// workspace, and over Text, since Suno's playlist listing takes neither.
	WorkspaceID string `json:"workspaceId"`
	PlaylistID  string `json:"playlistId"`
	// Visibility is "", "public" or "private".
	Visibility string `json:"visibility"`
	Liked      bool   `json:"liked"`
	Cursor     string `json:"cursor"`
	// Limit is Suno's page size, 1–50; 0 is 24.
	Limit int `json:"limit"`
}

// SunoBrowsePage is one page.
type SunoBrowsePage struct {
	Songs      []SunoSong `json:"songs"`
	NextCursor string     `json:"nextCursor"`
	// Tool is which of Suno's tools answered, so a report can say.
	Tool string `json:"tool"`
}

// SunoCollection is a workspace or a playlist, to browse by.
type SunoCollection struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// SunoCollections is both kinds.
type SunoCollections struct {
	Workspaces []SunoCollection `json:"workspaces"`
	Playlists  []SunoCollection `json:"playlists"`
}

// SunoImportOptions is what the producer chose.
type SunoImportOptions struct {
	// Audio asks for the finished file. Without SpendDownloadCredits only a
	// file Suno hands over free is taken.
	Audio bool `json:"audio"`
	// SpendDownloadCredits is the producer's approval to spend up to
	// MaxDownloadCredits of the account's download credits on this import.
	SpendDownloadCredits bool `json:"spendDownloadCredits"`
	MaxDownloadCredits   int  `json:"maxDownloadCredits"`
	// AlbumID, when set, assigns every song imported (or already imported) to
	// that album as it lands.
	AlbumID string `json:"albumId"`
}

// SunoImportItem is one song's outcome.
type SunoImportItem struct {
	ClipID     string `json:"clipId"`
	Title      string `json:"title"`
	Outcome    string `json:"outcome"`
	Message    string `json:"message"`
	ImportID   string `json:"importId"`
	AudioState string `json:"audioState"`
	// CreditSpent is a download credit this song cost.
	CreditSpent bool `json:"creditSpent"`
}

// SunoImportReport is the whole import.
type SunoImportReport struct {
	Items []SunoImportItem `json:"items"`
	// Counts by outcome.
	Imported    int `json:"imported"`
	Already     int `json:"already"`
	AudioAdded  int `json:"audioAdded"`
	Unavailable int `json:"unavailable"`
	Failed      int `json:"failed"`
	// Stopped is songs the producer's Stop reached before they were read.
	Stopped int `json:"stopped"`
	// CreditsSpent is download credits this import spent, by this app's count.
	CreditsSpent int `json:"creditsSpent"`
	// Before and After are the account either side, when audio was asked for.
	Before SunoAccount `json:"before"`
	After  SunoAccount `json:"after"`
}

// SunoImportTrack is a track made from an import.
type SunoImportTrack struct {
	TrackID    string `json:"trackId"`
	TrackName  string `json:"trackName"`
	AlbumID    string `json:"albumId"`
	AlbumName  string `json:"albumName"`
	ArtistID   string `json:"artistId"`
	ArtistName string `json:"artistName"`
	At         string `json:"at"`
}

// SunoImport is a song brought in from Suno, as Suno described it.
type SunoImport struct {
	ID     string `json:"id"`
	ClipID string `json:"clipId"`
	// Source is always "suno": what the record says about where it came from.
	Source        string  `json:"source"`
	Title         string  `json:"title"`
	Style         string  `json:"style"`
	NegativeStyle string  `json:"negativeStyle"`
	Lyrics        string  `json:"lyrics"`
	Model         string  `json:"model"`
	Kind          string  `json:"kind"`
	Description   string  `json:"description"`
	Seconds       float64 `json:"seconds"`
	Handle        string  `json:"handle"`
	Visibility    string  `json:"visibility"`
	SongURL       string  `json:"songUrl"`
	// CoverURL is Suno's address for the cover; ArtworkURL is the copy kept
	// here, empty when it could not be fetched.
	CoverURL   string `json:"coverUrl"`
	CoverFile  string `json:"coverFile"`
	ArtworkURL string `json:"artworkUrl"`
	// MadeFrom is what Suno says the song was made from, as "cover:<id>",
	// "extend:<id>", "mashup:<id>" or "reference:<id>".
	MadeFrom []string `json:"madeFrom"`
	// SourceCreatedAt is when Suno made it.
	SourceCreatedAt string `json:"sourceCreatedAt"`
	AudioState      string `json:"audioState"`
	AudioNote       string `json:"audioNote"`
	AudioPath       string `json:"audioPath"`
	AudioBytes      int64  `json:"audioBytes"`
	// Raw is audio-retrieve's answer exactly as it came, so nothing Suno said
	// is lost to the columns above.
	Raw        string            `json:"raw"`
	ImportedAt string            `json:"importedAt"`
	UpdatedAt  string            `json:"updatedAt"`
	Tracks     []SunoImportTrack `json:"tracks"`
}

// sunoSongAnswer is a clip object as audio-retrieve and the library listings
// answer it. Fields the import does not use stay in Raw.
type sunoSongAnswer struct {
	ID                 string          `json:"id"`
	Title              string          `json:"title"`
	Status             string          `json:"status"`
	Error              json.RawMessage `json:"error"`
	SongURL            string          `json:"song_url"`
	CoverImageURL      string          `json:"cover_image_url"`
	CoverImageLargeURL string          `json:"cover_image_large_url"`
	CreatedAt          string          `json:"created_at"`
	Handle             string          `json:"handle"`
	Visibility         string          `json:"visibility"`
	CoverAudioID       string          `json:"cover_audio_id"`
	ExtendAudioID      string          `json:"extend_audio_id"`
	MashupClipIDs      []string        `json:"mashup_clip_ids"`
	ReferenceAudioIDs  []string        `json:"reference_audio_ids"`
	Metadata           struct {
		Style         string  `json:"style"`
		Tags          string  `json:"tags"`
		NegativeStyle string  `json:"negative_style"`
		Lyrics        string  `json:"lyrics"`
		Prompt        string  `json:"prompt"`
		Model         string  `json:"model"`
		Type          string  `json:"type"`
		Description   string  `json:"description"`
		Duration      float64 `json:"duration"`
	} `json:"metadata"`
}

// style is the song's style prompt. Older clips carried it as tags.
func (c sunoSongAnswer) style() string {
	if c.Metadata.Style != "" {
		return c.Metadata.Style
	}
	return c.Metadata.Tags
}

// lyrics are the song's lyrics. Older clips carried them as prompt.
func (c sunoSongAnswer) lyrics() string {
	if c.Metadata.Lyrics != "" {
		return c.Metadata.Lyrics
	}
	return c.Metadata.Prompt
}

func (c sunoSongAnswer) cover() string {
	if c.CoverImageLargeURL != "" {
		return c.CoverImageLargeURL
	}
	return c.CoverImageURL
}

func (c sunoSongAnswer) madeFrom() []string {
	out := []string{}
	if c.CoverAudioID != "" {
		out = append(out, "cover:"+c.CoverAudioID)
	}
	if c.ExtendAudioID != "" {
		out = append(out, "extend:"+c.ExtendAudioID)
	}
	for _, id := range c.MashupClipIDs {
		out = append(out, "mashup:"+id)
	}
	for _, id := range c.ReferenceAudioIDs {
		out = append(out, "reference:"+id)
	}
	return out
}

func (c sunoSongAnswer) errorText() string {
	return sunoClipAnswer{Error: c.Error}.errorText()
}

// ---------------------------------------------------------------------------
// Suno's tools, as listed now
// ---------------------------------------------------------------------------

// sunoListedTools is Suno's tool list: the stored one when it was read within
// maxAge, otherwise read again (and stored) when the client can list, else
// the stored one however old. nil means nobody knows.
func (a *App) sunoListedTools(ctx context.Context, client toolCaller, maxAge time.Duration) []mcpclient.Tool {
	record, recErr := a.mcpServerRecord(sunoServerID)
	if maxAge > 0 && recErr == nil && len(record.Tools) > 0 {
		if at, err := time.Parse(time.RFC3339, record.ToolsAt); err == nil && time.Since(at) < maxAge {
			return record.Tools
		}
	}
	if lister, ok := client.(toolLister); ok {
		listCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		live, err := lister.ListTools(listCtx)
		cancel()
		if err == nil {
			_, _ = a.updateMCPServer(sunoServerID, func(r *mcpServerRecord) { r.Tools, r.ToolsAt = live, nowStamp() })
			return live
		}
		log.Printf("aimusicmaker: could not read Suno's tools, using the stored list: %v", err)
	}
	if recErr == nil && record.Tools != nil {
		return record.Tools
	}
	return nil
}

// sunoTool is the declared inputs of a tool the import needs, or an error
// saying Suno has stopped offering it. An unknown list is no reason to refuse:
// the call is made, and Suno's own answer says what is wrong.
func sunoTool(tools []mcpclient.Tool, name string) (map[string]bool, error) {
	if tools == nil {
		return nil, nil
	}
	for _, t := range tools {
		if t.Name == name {
			return declaredInputs(t.InputSchema), nil
		}
	}
	return nil, fmt.Errorf("Suno's server no longer offers %s, which importing needs — check Settings → MCP servers for what it lists now", name)
}

// callSunoRead calls a tool that spends nothing, waiting out rate limits.
func (a *App) callSunoRead(ctx context.Context, client toolCaller, name string, args map[string]any) (mcpclient.ToolResult, error) {
	var res mcpclient.ToolResult
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		res, err = client.CallTool(ctx, name, args)
		if err == nil || !sunoRateLimited(err) || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(attempt+1) * 3 * time.Second):
		}
	}
	return res, err
}

// sunoNotFound is Suno saying there is no such song (for this account).
func sunoNotFound(err error) bool {
	var toolErr *mcpclient.ToolError
	if !errors.As(err, &toolErr) {
		return false
	}
	text := strings.ToLower(toolErr.Text)
	return strings.Contains(text, "not_found") || strings.Contains(text, "not found") ||
		strings.Contains(text, "404") || strings.Contains(text, "invalid_asset")
}

// ---------------------------------------------------------------------------
// Browsing
// ---------------------------------------------------------------------------

// BrowseSunoLibrary lists a page of the producer's Suno songs, each marked
// with whether it has been imported. Free: library reads spend nothing.
func (a *App) BrowseSunoLibrary(q SunoBrowseQuery) (SunoBrowsePage, error) {
	client, err := sunoClient(a)
	if err != nil {
		return SunoBrowsePage{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return a.browseSuno(ctx, client, q)
}

func (a *App) browseSuno(ctx context.Context, client toolCaller, q SunoBrowseQuery) (SunoBrowsePage, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 24
	}
	limit = min(max(limit, 1), 50)
	args := map[string]any{"limit": limit}
	if c := strings.TrimSpace(q.Cursor); c != "" {
		args["cursor"] = c
	}
	tool := "library-list"
	switch {
	case strings.TrimSpace(q.PlaylistID) != "":
		tool = "playlists-list-clips"
		args["id"] = strings.TrimSpace(q.PlaylistID)
	default:
		if text := strings.TrimSpace(q.Text); text != "" {
			tool = "library-search"
			args["query"] = clip(text, 200)
		}
		if ws := strings.TrimSpace(q.WorkspaceID); ws != "" {
			args["workspace_id"] = ws
		}
		if q.Visibility == "public" || q.Visibility == "private" {
			args["visibility"] = q.Visibility
		}
		if q.Liked {
			args["liked"] = true
		}
	}
	declared, err := sunoTool(a.sunoListedTools(ctx, client, sunoToolsFresh), tool)
	if err != nil {
		return SunoBrowsePage{}, err
	}
	keepDeclared(tool, args, declared)
	res, err := a.callSunoRead(ctx, client, tool, args)
	if err != nil {
		return SunoBrowsePage{}, a.sunoError(err)
	}
	var page struct {
		Items      *[]sunoSongAnswer `json:"items"`
		Clips      *[]sunoSongAnswer `json:"clips"`
		NextCursor string            `json:"next_cursor"`
	}
	if err := res.Decode(&page); err != nil {
		return SunoBrowsePage{}, fmt.Errorf("Suno's %s answer could not be read: %w", tool, err)
	}
	// An answer with no song list at all is not an empty library: it is a
	// shape this app does not know, and saying "no songs" would hide that.
	if page.Items == nil && page.Clips == nil {
		return SunoBrowsePage{}, fmt.Errorf("Suno's %s answer had no song list in it (neither items nor clips) — its shape may have changed; see docs/suno-mcp.md", tool)
	}
	var items []sunoSongAnswer
	if page.Items != nil {
		items = *page.Items
	}
	if len(items) == 0 && page.Clips != nil {
		items = *page.Clips
	}
	out := SunoBrowsePage{Songs: []SunoSong{}, NextCursor: page.NextCursor, Tool: tool}
	ids := []string{}
	for _, c := range items {
		ids = append(ids, strings.ToLower(c.ID))
	}
	idx, err := a.store.loadSunoMatchIndex(ids)
	if err != nil {
		return SunoBrowsePage{}, err
	}
	for _, c := range items {
		id := strings.ToLower(c.ID)
		song := SunoSong{
			ClipID: id, Title: c.Title, Style: c.style(), Seconds: c.Metadata.Duration,
			Model: c.Metadata.Model, Kind: c.Metadata.Type, Status: c.Status, Visibility: c.Visibility,
			CreatedAt: c.CreatedAt, SongURL: c.SongURL, CoverURL: c.CoverImageURL,
		}
		if imp, ok := idx.imports[id]; ok {
			song.ImportID = imp.ID
		}
		song.Library = idx.match(id, song.Title, song.Style, song.Seconds)
		// A song Suno has not finished, or could not make, has no audio to
		// bring in; importing it would only fail. One already here stays
		// marked as here.
		if song.Library.State != sunoMatchInLibrary && c.Status != "" && c.Status != "complete" {
			song.Library.State = sunoMatchUnavailable
			song.Library.Candidates = []SunoMatchTrack{}
			if c.Status == "error" {
				song.Library.Note = "Suno could not make this song"
				if e := c.errorText(); e != "" {
					song.Library.Note += ": " + e
				}
				song.Library.Note += " — there is no audio to import."
			} else {
				song.Library.Note = fmt.Sprintf("Suno has not finished this song yet (it is %s) — it can be imported once it is.", c.Status)
			}
		}
		out.Songs = append(out.Songs, song)
	}
	return out, nil
}

// ListSunoCollections lists the producer's Suno workspaces and playlists, to
// browse by. Free. A kind Suno will not list is left empty rather than
// failing the other.
func (a *App) ListSunoCollections() (SunoCollections, error) {
	client, err := sunoClient(a)
	if err != nil {
		return SunoCollections{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return a.sunoCollections(ctx, client)
}

func (a *App) sunoCollections(ctx context.Context, client toolCaller) (SunoCollections, error) {
	out := SunoCollections{Workspaces: []SunoCollection{}, Playlists: []SunoCollection{}}
	tools := a.sunoListedTools(ctx, client, sunoToolsFresh)
	var firstErr error
	for _, kind := range []struct {
		tool string
		into *[]SunoCollection
	}{{"workspaces-list", &out.Workspaces}, {"playlists-list", &out.Playlists}} {
		declared, err := sunoTool(tools, kind.tool)
		if err != nil {
			continue
		}
		cursor := ""
		// A few pages at most: this fills a picker, not a report.
		for page := 0; page < 5; page++ {
			args := map[string]any{}
			if cursor != "" {
				args["cursor"] = cursor
			}
			keepDeclared(kind.tool, args, declared)
			res, err := a.callSunoRead(ctx, client, kind.tool, args)
			if err != nil {
				if firstErr == nil {
					firstErr = a.sunoError(err)
				}
				break
			}
			// Live, each list is under its own name ("workspaces",
			// "playlists"); "items" is what the song listings use, read too
			// in case Suno makes them agree.
			type entry struct {
				ID        string `json:"id"`
				Name      string `json:"name"`
				ClipCount int    `json:"clip_count"`
			}
			var answer struct {
				Workspaces []entry `json:"workspaces"`
				Playlists  []entry `json:"playlists"`
				Items      []entry `json:"items"`
				NextCursor string  `json:"next_cursor"`
			}
			if err := res.Decode(&answer); err != nil {
				break
			}
			for _, it := range slices.Concat(answer.Workspaces, answer.Playlists, answer.Items) {
				*kind.into = append(*kind.into, SunoCollection{ID: it.ID, Name: it.Name, Count: it.ClipCount})
			}
			if answer.NextCursor == "" || answer.NextCursor == cursor {
				break
			}
			cursor = answer.NextCursor
		}
	}
	if len(out.Workspaces) == 0 && len(out.Playlists) == 0 && firstErr != nil {
		return out, firstErr
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Importing
// ---------------------------------------------------------------------------

// sunoImportMu guards the in-flight set, so two imports of one song at once —
// two presses, or the window and a retry — cannot both spend a credit on it.
var (
	sunoImportMu   sync.Mutex
	sunoImportBusy = map[string]bool{}
	// sunoImportStops are the cancels of the imports running now, so the
	// window's Stop reaches every one of them. Songs already in stay in; the
	// rest are reported as stopped, never as failed.
	sunoImportStops = map[int]context.CancelFunc{}
	sunoImportSeq   int
)

// CancelSunoImport stops every import running in this process. A song being
// read when it lands finishes or fails on its own; one not yet started is
// reported as stopped. It answers how many imports it stopped.
func (a *App) CancelSunoImport() int {
	sunoImportMu.Lock()
	defer sunoImportMu.Unlock()
	for _, stop := range sunoImportStops {
		stop()
	}
	return len(sunoImportStops)
}

// ImportSunoSongs imports songs from the producer's Suno library by clip id.
// Every song is reported on its own; one that fails does not stop the rest.
// A song imported before is not imported again.
func (a *App) ImportSunoSongs(clipIDs []string, opts SunoImportOptions) (SunoImportReport, error) {
	if a.store == nil {
		return SunoImportReport{}, errNoStore
	}
	client, err := sunoClient(a)
	if err != nil {
		return SunoImportReport{}, err
	}
	// An hour: a long list with audio is minutes of downloads, and the window
	// shows each song as it lands.
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	sunoImportMu.Lock()
	sunoImportSeq++
	seq := sunoImportSeq
	sunoImportStops[seq] = cancel
	sunoImportMu.Unlock()
	defer func() {
		sunoImportMu.Lock()
		delete(sunoImportStops, seq)
		sunoImportMu.Unlock()
	}()
	return a.importSuno(ctx, client, clipIDs, opts)
}

func (a *App) importSuno(ctx context.Context, client toolCaller, clipIDs []string, opts SunoImportOptions) (SunoImportReport, error) {
	if opts.SpendDownloadCredits && opts.MaxDownloadCredits <= 0 {
		return SunoImportReport{}, errors.New("say how many download credits this import may spend")
	}
	if opts.AlbumID != "" {
		if _, err := a.store.album(opts.AlbumID); err != nil {
			return SunoImportReport{}, err
		}
	}
	// Each id once, in the order given.
	seen := map[string]bool{}
	ids := []string{}
	for _, raw := range clipIDs {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return SunoImportReport{}, errors.New("choose at least one song to import")
	}
	tools := a.sunoListedTools(ctx, client, sunoToolsFresh)
	if _, err := sunoTool(tools, "audio-retrieve"); err != nil {
		return SunoImportReport{}, err
	}
	if opts.Audio {
		if _, err := sunoTool(tools, "audio-download"); err != nil {
			return SunoImportReport{}, err
		}
	}

	report := SunoImportReport{Items: make([]SunoImportItem, len(ids))}
	if opts.Audio {
		if before, err := a.sunoAccount(ctx, client); err == nil {
			report.Before = before
		}
	}
	budget := &creditBudget{left: 0}
	if opts.SpendDownloadCredits {
		budget.left = opts.MaxDownloadCredits
	}

	var wg sync.WaitGroup
	slots := make(chan struct{}, sunoImportParallel)
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			var item SunoImportItem
			if ctx.Err() != nil {
				// Stopped before this song was reached: nothing was read or
				// written for it, so it is neither a failure nor imported.
				item = SunoImportItem{ClipID: id, Outcome: sunoStopped,
					Message: "Stopped before this song was imported. Import it again to bring it in."}
			} else {
				item = a.importOneSuno(ctx, client, id, opts, budget)
				// A read cut off by the Stop is the Stop, not Suno failing.
				if item.Outcome == sunoImportFail && item.ImportID == "" && errors.Is(ctx.Err(), context.Canceled) {
					item.Outcome = sunoStopped
					item.Message = "Stopped while this song was being read. Import it again to bring it in."
				}
			}
			report.Items[i] = item
			a.emit(sunoImportEvent, item)
		}(i, id)
	}
	wg.Wait()

	for _, it := range report.Items {
		switch it.Outcome {
		case sunoImported:
			report.Imported++
		case sunoAlready:
			report.Already++
		case sunoAudioAdded:
			report.AudioAdded++
		case sunoUnavailable:
			report.Unavailable++
		case sunoStopped:
			report.Stopped++
		default:
			report.Failed++
		}
		if it.CreditSpent {
			report.CreditsSpent++
		}
	}
	if opts.Audio {
		if after, err := a.sunoAccount(context.Background(), client); err == nil {
			report.After = after
		}
	}
	a.store.changed(scopeSunoImports)
	return report, nil
}

// creditBudget is the download credits the producer approved, shared by the
// songs of one import.
type creditBudget struct {
	mu   sync.Mutex
	left int
}

func (b *creditBudget) take() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.left <= 0 {
		return false
	}
	b.left--
	return true
}

func (b *creditBudget) giveBack() {
	b.mu.Lock()
	b.left++
	b.mu.Unlock()
}

// importOneSuno imports one song and says how it went. It never returns an
// error: whatever went wrong is this song's outcome.
func (a *App) importOneSuno(ctx context.Context, client toolCaller, clipID string, opts SunoImportOptions, budget *creditBudget) SunoImportItem {
	item := SunoImportItem{ClipID: clipID}
	fail := func(outcome, msg string) SunoImportItem {
		item.Outcome, item.Message = outcome, msg
		return item
	}
	if !sunoClipPattern.MatchString(clipID) {
		return fail(sunoImportFail, fmt.Sprintf("%q is not a Suno song id", clipID))
	}

	sunoImportMu.Lock()
	if sunoImportBusy[clipID] {
		sunoImportMu.Unlock()
		return fail(sunoAlready, "This song is being imported already.")
	}
	sunoImportBusy[clipID] = true
	sunoImportMu.Unlock()
	defer func() {
		sunoImportMu.Lock()
		delete(sunoImportBusy, clipID)
		sunoImportMu.Unlock()
	}()

	existing, found, err := a.store.sunoImportByClip(clipID)
	if err != nil {
		return fail(sunoImportFail, err.Error())
	}
	if found {
		item.ImportID, item.Title, item.AudioState = existing.ID, existing.Title, existing.AudioState
		item.Outcome, item.Message = sunoAlready, "Imported before — nothing was changed."
		if opts.Audio && existing.AudioState != sunoAudioFiled {
			state, note, spent := a.fetchSunoImportAudio(ctx, client, existing, opts, budget)
			item.AudioState, item.CreditSpent = state, spent
			if state == sunoAudioFiled {
				item.Outcome, item.Message = sunoAudioAdded, "Imported before; its audio is here now."
			} else if note != "" {
				item.Message = "Imported before. " + note
			}
		}
		a.assignIfAsked(&item, opts)
		return item
	}

	res, err := a.callSunoRead(ctx, client, "audio-retrieve", map[string]any{"id": clipID})
	if err != nil {
		if sunoNotFound(err) {
			return fail(sunoUnavailable, "Suno has no song with this id on your account.")
		}
		return fail(sunoImportFail, a.sunoError(err).Error())
	}
	raw, err := sunoAnswerJSON(res)
	if err != nil {
		return fail(sunoImportFail, err.Error())
	}
	var song sunoSongAnswer
	if err := json.Unmarshal(raw, &song); err != nil {
		return fail(sunoImportFail, fmt.Sprintf("Suno's answer for this song could not be read: %v", err))
	}
	item.Title = song.Title
	switch song.Status {
	case "complete":
	case "error":
		msg := "Suno could not make this song"
		if e := song.errorText(); e != "" {
			msg += ": " + e
		}
		return fail(sunoUnavailable, msg+".")
	default:
		return fail(sunoUnavailable, fmt.Sprintf("Suno has not finished this song yet (it is %s) — import it once it is.", orWord(song.Status, "pending")))
	}
	if song.ID != "" && strings.ToLower(song.ID) != clipID {
		return fail(sunoImportFail, fmt.Sprintf("Suno answered for a different song (%s)", song.ID))
	}

	imp := SunoImport{
		ID: newID("sunoimp"), ClipID: clipID, Source: sunoImportSource,
		Title: song.Title, Style: song.style(), NegativeStyle: song.Metadata.NegativeStyle,
		Lyrics: song.lyrics(), Model: song.Metadata.Model, Kind: song.Metadata.Type,
		Description: song.Metadata.Description, Seconds: song.Metadata.Duration,
		Handle: song.Handle, Visibility: song.Visibility, SongURL: song.SongURL,
		CoverURL: song.cover(), MadeFrom: song.madeFrom(), SourceCreatedAt: song.CreatedAt,
		AudioState: sunoAudioNone, Raw: string(raw), ImportedAt: nowStamp(),
	}
	imp.UpdatedAt = imp.ImportedAt
	if imp.SongURL == "" {
		imp.SongURL = "https://suno.com/song/" + clipID
	}
	// A cover is worth having and never worth failing the song over.
	if imp.CoverURL != "" {
		if file, err := a.fetchSunoCover(ctx, clipID, imp.CoverURL); err == nil {
			imp.CoverFile = file
		}
	}
	// Already filed here — by an album run that downloaded it, or a recording
	// in the browser: that file is the audio, and its track is where the song
	// already lives, so neither a credit nor a second copy is spent on it.
	filedTrack, err := a.store.trackWithSunoClip(clipID)
	if err != nil {
		return fail(sunoImportFail, err.Error())
	}
	if filedTrack != "" {
		if f, ok := a.trackFileForClip(filedTrack, clipID); ok {
			imp.AudioState, imp.AudioPath, imp.AudioBytes = sunoAudioFiled, f.Path, f.Bytes
			imp.AudioNote = "Already filed in this app."
		}
	}
	inserted, err := a.store.insertSunoImport(imp)
	if err != nil {
		return fail(sunoImportFail, err.Error())
	}
	if !inserted {
		// Another process (the MCP server is this binary too) got there first.
		if other, ok, _ := a.store.sunoImportByClip(clipID); ok {
			item.ImportID = other.ID
		}
		return fail(sunoAlready, "Imported before — nothing was changed.")
	}
	item.ImportID, item.Outcome, item.AudioState = imp.ID, sunoImported, imp.AudioState
	item.Message = "Imported."
	if filedTrack != "" {
		_ = a.store.addSunoImportTrack(imp.ID, filedTrack)
	}
	// A song made here by an album run, or matched to its track by the
	// producer, is that track's: the import says so, so organizing it later
	// offers the album it is on rather than making a second track of it.
	if made, err := a.store.sunoTrackClipTracks(clipID); err == nil {
		for _, trackID := range made {
			_ = a.store.addSunoImportTrack(imp.ID, trackID)
		}
	}
	if opts.Audio && imp.AudioState != sunoAudioFiled {
		state, note, spent := a.fetchSunoImportAudio(ctx, client, imp, opts, budget)
		item.AudioState, item.CreditSpent = state, spent
		if note != "" {
			item.Message = "Imported. " + note
		}
	}
	a.assignIfAsked(&item, opts)
	return item
}

func orWord(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// assignIfAsked puts the import on the album the import was started for.
func (a *App) assignIfAsked(item *SunoImportItem, opts SunoImportOptions) {
	if opts.AlbumID == "" || item.ImportID == "" {
		return
	}
	if _, err := a.AssignSunoImport(item.ImportID, opts.AlbumID); err != nil {
		item.Message = strings.TrimSpace(item.Message + " Not added to the album: " + err.Error())
	}
}

// sunoAnswerJSON is a tool's answer as JSON text, exactly as it came.
func sunoAnswerJSON(res mcpclient.ToolResult) (json.RawMessage, error) {
	if len(res.StructuredContent) > 0 && string(res.StructuredContent) != "null" {
		return res.StructuredContent, nil
	}
	for _, c := range res.Content {
		if c.Type == "text" && json.Valid([]byte(c.Text)) && strings.HasPrefix(strings.TrimSpace(c.Text), "{") {
			return json.RawMessage(c.Text), nil
		}
	}
	return nil, errors.New("Suno's answer for this song could not be read")
}

// fetchSunoImportAudio gets an import's audio if it can — free when Suno hands
// it over free, otherwise only within the approved credits — and records the
// result on the import. It answers the state, a note for the producer, and
// whether a credit was spent.
func (a *App) fetchSunoImportAudio(ctx context.Context, client toolCaller, imp SunoImport, opts SunoImportOptions, budget *creditBudget) (string, string, bool) {
	record := func(state, note, path string, bytes int64) {
		_ = a.store.setSunoImportAudio(imp.ID, state, note, path, bytes)
	}
	spent := false
	link, err := a.sunoDownloadURL(ctx, client, imp.ClipID, false)
	if errors.Is(err, errSunoNeedsCredit) {
		if !budget.take() {
			note := "Its audio needs one Suno download credit, which this import was not approved to spend."
			if opts.SpendDownloadCredits {
				note = "Its audio needs one Suno download credit, and this import had spent the ones it was approved for."
			}
			record(sunoAudioNeedsCredit, note, "", 0)
			return sunoAudioNeedsCredit, note, false
		}
		link, err = a.sunoDownloadURL(ctx, client, imp.ClipID, true)
		if err != nil {
			// A refusal to confirm is not a credit spent.
			budget.giveBack()
		} else {
			spent = true
		}
	}
	if err != nil {
		note := "Its audio could not be fetched: " + err.Error()
		record(sunoAudioFailed, note, "", 0)
		return sunoAudioFailed, note, spent
	}
	path, bytes, err := a.saveSunoImportAudio(ctx, imp, link)
	if err != nil {
		note := "Its audio could not be saved: " + err.Error()
		if spent {
			note += " (a download credit was spent; asking again re-downloads without another)"
		}
		record(sunoAudioFailed, note, "", 0)
		return sunoAudioFailed, note, spent
	}
	note := ""
	if spent {
		note = "Its audio cost one download credit."
	}
	record(sunoAudioFiled, note, path, bytes)
	imp.AudioState, imp.AudioPath = sunoAudioFiled, path
	// Tracks already made from it get the take now.
	a.fileImportOntoTracks(imp)
	return sunoAudioFiled, note, spent
}

// saveSunoImportAudio downloads the file into the music root's import folder.
func (a *App) saveSunoImportAudio(ctx context.Context, imp SunoImport, link string) (string, int64, error) {
	root, err := a.musicRoot()
	if err != nil {
		return "", 0, err
	}
	dir := filepath.Join(root, sunoImportFolder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, err
	}
	name := slugify(imp.Title)
	if name == "" {
		name = "suno-song"
	}
	tmp, err := os.MkdirTemp("", "aimusicmaker-sunoimport-")
	if err != nil {
		return "", 0, err
	}
	defer os.RemoveAll(tmp)
	temp := filepath.Join(tmp, "song.mp3")
	if err := downloadTo(ctx, link, temp); err != nil {
		return "", 0, err
	}
	dest, err := uniquePath(dir, name+" "+imp.ClipID[:8], ".mp3")
	if err != nil {
		return "", 0, err
	}
	if err := copyFile(temp, dest); err != nil {
		return "", 0, err
	}
	info, err := os.Stat(dest)
	if err != nil {
		return "", 0, err
	}
	return dest, info.Size(), nil
}

// sunoCoverHTTP fetches covers from Suno's CDN.
var sunoCoverHTTP = &http.Client{Timeout: time.Minute}

// fetchSunoCover keeps a copy of a song's cover beside the album artwork and
// answers its file name there.
func (a *App) fetchSunoCover(ctx context.Context, clipID, link string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return "", err
	}
	resp, err := sunoCoverHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the cover answered %s", resp.Status)
	}
	ext := ".jpg"
	switch strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])) {
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	}
	dir, err := artworkDir()
	if err != nil {
		return "", err
	}
	name := "suno-" + clipID + ext
	out, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		return "", err
	}
	const maxCover = 20 << 20
	written, copyErr := io.Copy(out, io.LimitReader(resp.Body, maxCover+1))
	closeErr := out.Close()
	if copyErr == nil && closeErr == nil && written > 0 && written <= maxCover {
		return name, nil
	}
	_ = os.Remove(filepath.Join(dir, name))
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	return "", errors.New("the cover was empty or too large")
}

func (a *App) trackFileForClip(trackID, clipID string) (TrackFile, bool) {
	files, err := a.store.trackFiles(trackID)
	if err != nil {
		return TrackFile{}, false
	}
	for _, f := range files {
		if f.SunoClip == clipID {
			return f, true
		}
	}
	return TrackFile{}, false
}

// fileImportOntoTracks files an import's audio onto every track made from it
// that does not have it yet.
func (a *App) fileImportOntoTracks(imp SunoImport) {
	if imp.AudioPath == "" {
		return
	}
	tracks, err := a.store.sunoImportTracks(imp.ID)
	if err != nil {
		return
	}
	sunoCaptureMu.Lock()
	defer sunoCaptureMu.Unlock()
	for _, t := range tracks {
		if _, has := a.trackFileForClip(t.TrackID, imp.ClipID); has {
			continue
		}
		_, _ = a.importTrackFile(t.TrackID, imp.AudioPath, importTakeLabel(imp.ClipID), imp.ClipID)
	}
}

func importTakeLabel(clipID string) string {
	return "Imported from Suno " + clipID[:min(8, len(clipID))]
}

// adoptSunoImportAudio records a take just filed for a clip as its import's
// audio, when the import has none — how a song recorded in the browser stops
// being marked as needing a credit.
func (a *App) adoptSunoImportAudio(clipID string) {
	imp, found, err := a.store.sunoImportByClip(clipID)
	if err != nil || !found || imp.AudioState == sunoAudioFiled {
		return
	}
	trackID, err := a.store.trackWithSunoClip(clipID)
	if err != nil || trackID == "" {
		return
	}
	if f, ok := a.trackFileForClip(trackID, clipID); ok {
		_ = a.store.setSunoImportAudio(imp.ID, sunoAudioFiled, "Recorded from Suno's player.", f.Path, f.Bytes)
		a.store.changed(scopeSunoImports)
	}
}

// ---------------------------------------------------------------------------
// The imported songs, and putting them on albums
// ---------------------------------------------------------------------------

// ListSunoImports lists every imported song, newest import first.
func (a *App) ListSunoImports() ([]SunoImport, error) {
	out, err := a.store.listSunoImports()
	for i := range out {
		out[i].ArtworkURL = a.artworkURL(out[i].CoverFile)
	}
	return out, err
}

// GetSunoImport reads one.
func (a *App) GetSunoImport(id string) (SunoImport, error) {
	imp, err := a.store.sunoImport(id)
	if err != nil {
		return SunoImport{}, err
	}
	imp.ArtworkURL = a.artworkURL(imp.CoverFile)
	return imp, nil
}

// AssignSunoImport makes a track from an imported song on an album: Suno's
// title, its exact style prompt as the prompt, its lyrics, its length, a note
// saying where it came from, and its audio as the take when there is any. The
// import keeps its own copy of all of it. Assigning it to an album it is on
// already changes nothing.
func (a *App) AssignSunoImport(importID, albumID string) (SunoImport, error) {
	if a.store == nil {
		return SunoImport{}, errNoStore
	}
	imp, err := a.store.sunoImport(importID)
	if err != nil {
		return SunoImport{}, err
	}
	if _, _, err := a.assignSunoImport(imp, albumID, SunoTrackEdits{}); err != nil {
		return SunoImport{}, err
	}
	a.store.changed(scopeSunoImports)
	a.store.changed(scopeTracks)
	return a.GetSunoImport(importID)
}

// SunoTrackEdits are the producer's corrections to the track an import
// becomes. They are the track's, never the import's: the import keeps Suno's
// words whatever is written here. A nil field takes Suno's own.
type SunoTrackEdits struct {
	Title  *string `json:"title,omitempty"`
	Prompt *string `json:"prompt,omitempty"`
	Lyrics *string `json:"lyrics,omitempty"`
}

// edited says whether any field differs from what Suno had, so the track's
// note can say which words are not Suno's.
func (e SunoTrackEdits) edited(imp SunoImport) []string {
	out := []string{}
	if e.Title != nil && strings.TrimSpace(*e.Title) != strings.TrimSpace(imp.Title) {
		out = append(out, "title")
	}
	if e.Prompt != nil && *e.Prompt != imp.Style {
		out = append(out, "style prompt")
	}
	if e.Lyrics != nil && *e.Lyrics != imp.Lyrics {
		out = append(out, "lyrics")
	}
	return out
}

// assignSunoImport makes the track for one import on one album, with the
// producer's edits, and answers it — or, when the import is on that album
// already, the track it has there and true. It reports no change scopes; the
// callers do, once for however many they assign.
func (a *App) assignSunoImport(imp SunoImport, albumID string, edits SunoTrackEdits) (Track, bool, error) {
	if _, err := a.store.album(albumID); err != nil {
		return Track{}, false, err
	}
	for _, t := range imp.Tracks {
		if t.AlbumID == albumID {
			track, err := a.store.track(t.TrackID)
			return track, true, err
		}
	}
	name := strings.TrimSpace(imp.Title)
	if edits.Title != nil && strings.TrimSpace(*edits.Title) != "" {
		name = strings.TrimSpace(*edits.Title)
	}
	if name == "" {
		name = "Untitled Suno song " + imp.ClipID[:8]
	}
	prompt, lyrics := imp.Style, imp.Lyrics
	if edits.Prompt != nil {
		prompt = *edits.Prompt
	}
	if edits.Lyrics != nil {
		lyrics = *edits.Lyrics
	}
	notes := sunoImportNote(imp)
	if changed := edits.edited(imp); len(changed) > 0 {
		notes += "\nCorrected on import: " + strings.Join(changed, ", ") + ". Suno's originals are kept under Suno imports."
	}
	seconds := int(math.Round(imp.Seconds))
	track, err := a.SaveTrack(Track{
		AlbumID: albumID, Name: name, Prompt: prompt, Lyrics: lyrics,
		TargetSeconds: seconds, Notes: notes,
	})
	if err != nil {
		return Track{}, false, err
	}
	if err := a.store.addSunoImportTrack(imp.ID, track.ID); err != nil {
		return Track{}, false, err
	}
	if imp.AudioState == sunoAudioFiled && imp.AudioPath != "" {
		if _, statErr := os.Stat(imp.AudioPath); statErr == nil {
			sunoCaptureMu.Lock()
			_, err = a.importTrackFile(track.ID, imp.AudioPath, importTakeLabel(imp.ClipID), imp.ClipID)
			sunoCaptureMu.Unlock()
			if err != nil {
				return track, false, fmt.Errorf("the track was made, but its audio could not be filed: %w", err)
			}
		}
	}
	return track, false, nil
}

// sunoImportNote is the provenance a track made from an import carries.
func sunoImportNote(imp SunoImport) string {
	lines := []string{"Imported from Suno — " + imp.SongURL, "Suno song id: " + imp.ClipID}
	made := []string{}
	if imp.SourceCreatedAt != "" {
		made = append(made, "made "+imp.SourceCreatedAt)
	}
	if imp.Model != "" {
		made = append(made, "model "+imp.Model)
	}
	if len(made) > 0 {
		lines = append(lines, strings.Join(made, ", "))
	}
	lines = append(lines, "The prompt and lyrics are Suno's own, copied exactly. The original stays under Suno imports whatever is changed here.")
	return strings.Join(lines, "\n")
}

// ---------------------------------------------------------------------------
// Storage
// ---------------------------------------------------------------------------

const sunoImportColumns = `id, clip_id, source, title, style, negative_style, lyrics, model, kind,
	description, seconds, handle, visibility, song_url, cover_url, cover_file, made_from,
	source_created_at, audio_state, audio_note, audio_path, audio_bytes, raw, imported_at, updated_at`

func scanSunoImport(scan func(...any) error) (SunoImport, error) {
	imp := SunoImport{MadeFrom: []string{}, Tracks: []SunoImportTrack{}}
	var madeFrom string
	err := scan(&imp.ID, &imp.ClipID, &imp.Source, &imp.Title, &imp.Style, &imp.NegativeStyle,
		&imp.Lyrics, &imp.Model, &imp.Kind, &imp.Description, &imp.Seconds, &imp.Handle,
		&imp.Visibility, &imp.SongURL, &imp.CoverURL, &imp.CoverFile, &madeFrom,
		&imp.SourceCreatedAt, &imp.AudioState, &imp.AudioNote, &imp.AudioPath, &imp.AudioBytes,
		&imp.Raw, &imp.ImportedAt, &imp.UpdatedAt)
	if err == nil && madeFrom != "" {
		_ = json.Unmarshal([]byte(madeFrom), &imp.MadeFrom)
	}
	return imp, err
}

// insertSunoImport stores a new import, answering false when the clip was
// imported already — the unique clip_id is what makes a repeat a no-op even
// across processes.
func (s *Store) insertSunoImport(imp SunoImport) (bool, error) {
	if s == nil || s.db == nil {
		return false, errNoStore
	}
	madeFrom, _ := json.Marshal(imp.MadeFrom)
	res, err := s.db.Exec(`INSERT INTO suno_imports (`+sunoImportColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(clip_id) DO NOTHING`,
		imp.ID, imp.ClipID, imp.Source, imp.Title, imp.Style, imp.NegativeStyle, imp.Lyrics,
		imp.Model, imp.Kind, imp.Description, imp.Seconds, imp.Handle, imp.Visibility,
		imp.SongURL, imp.CoverURL, imp.CoverFile, string(madeFrom), imp.SourceCreatedAt,
		imp.AudioState, imp.AudioNote, imp.AudioPath, imp.AudioBytes, imp.Raw,
		imp.ImportedAt, imp.UpdatedAt)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.changed(scopeSunoImports)
	}
	return n > 0, nil
}

func (s *Store) setSunoImportAudio(id, state, note, path string, bytes int64) error {
	if s == nil || s.db == nil {
		return errNoStore
	}
	_, err := s.db.Exec(`UPDATE suno_imports SET audio_state = ?, audio_note = ?,
		audio_path = CASE WHEN ? = '' THEN audio_path ELSE ? END,
		audio_bytes = CASE WHEN ? = '' THEN audio_bytes ELSE ? END, updated_at = ? WHERE id = ?`,
		state, note, path, path, path, bytes, nowStamp(), id)
	return err
}

func (s *Store) sunoImportByClip(clipID string) (SunoImport, bool, error) {
	if s == nil || s.db == nil {
		return SunoImport{}, false, errNoStore
	}
	imp, err := scanSunoImport(s.db.QueryRow(
		`SELECT `+sunoImportColumns+` FROM suno_imports WHERE clip_id = ?`, clipID).Scan)
	if err == sql.ErrNoRows {
		return SunoImport{}, false, nil
	}
	if err != nil {
		return SunoImport{}, false, err
	}
	imp.Tracks, err = s.sunoImportTracks(imp.ID)
	return imp, true, err
}

func (s *Store) sunoImport(id string) (SunoImport, error) {
	if s == nil || s.db == nil {
		return SunoImport{}, errNoStore
	}
	imp, err := scanSunoImport(s.db.QueryRow(
		`SELECT `+sunoImportColumns+` FROM suno_imports WHERE id = ?`, id).Scan)
	if err == sql.ErrNoRows {
		return SunoImport{}, fmt.Errorf("no imported Suno song %s", id)
	}
	if err != nil {
		return SunoImport{}, err
	}
	imp.Tracks, err = s.sunoImportTracks(imp.ID)
	return imp, err
}

func (s *Store) listSunoImports() ([]SunoImport, error) {
	out := []SunoImport{}
	if s == nil || s.db == nil {
		return out, nil
	}
	rows, err := s.db.Query(`SELECT ` + sunoImportColumns + ` FROM suno_imports
		ORDER BY imported_at DESC, source_created_at DESC`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		imp, err := scanSunoImport(rows.Scan)
		if err != nil {
			rows.Close()
			return out, err
		}
		out = append(out, imp)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	for i := range out {
		if out[i].Tracks, err = s.sunoImportTracks(out[i].ID); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (s *Store) addSunoImportTrack(importID, trackID string) error {
	if s == nil || s.db == nil {
		return errNoStore
	}
	_, err := s.db.Exec(`INSERT INTO suno_import_tracks (import_id, track_id, at) VALUES (?, ?, ?)
		ON CONFLICT(import_id, track_id) DO NOTHING`, importID, trackID, nowStamp())
	return err
}

// sunoImportTracks lists the tracks made from an import. Joined through
// tracks, so a track since deleted drops out without its row being chased —
// the way playlist rows outlive their tracks.
func (s *Store) sunoImportTracks(importID string) ([]SunoImportTrack, error) {
	out := []SunoImportTrack{}
	rows, err := s.db.Query(`SELECT t.id, t.name, t.album_id, COALESCE(al.name, ''),
			COALESCE(ar.id, ''), COALESCE(ar.name, ''), it.at
		FROM suno_import_tracks it
		JOIN tracks t ON t.id = it.track_id
		LEFT JOIN albums al ON al.id = t.album_id
		LEFT JOIN artists ar ON ar.id = al.artist_id
		WHERE it.import_id = ? ORDER BY it.at`, importID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var t SunoImportTrack
		if err := rows.Scan(&t.TrackID, &t.TrackName, &t.AlbumID, &t.AlbumName,
			&t.ArtistID, &t.ArtistName, &t.At); err != nil {
			return out, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
