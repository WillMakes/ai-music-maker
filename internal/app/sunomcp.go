package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"aimusicmaker/internal/mcpclient"
)

// ---------------------------------------------------------------------------
// Making an album through Suno's MCP server
//
// The other way to make a record, beside the extension filling Suno's form in
// Chrome: the app sends each track's title, style prompt, lyrics and target
// length — exactly what the extension types — to Suno's audio-create, waits on
// audio-wait, and files the takes through importTrackFile with their clip id,
// the way a take recorded in the browser is filed. The rest of the app cannot
// tell the two apart, and a take later heard in the browser is recognised by
// its clip and not filed twice.
//
// Built against the tools in docs/suno-mcp.md, not guessed at. Two things in
// there shape this file:
//
//   - audio-retrieve answers no audio address, and Suno's CDN refuses private
//     songs, so the only way to the file is audio-download — which on a
//     suno.com sign-in answers requires_credit and spends one of the account's
//     *download* credits per take once confirmed. The tool says to ask the
//     user first, so a run downloads only when the producer approved that cost
//     when starting it. Without approval the songs stay in their Suno library,
//     titled as the tracks, where the extension's recording can still file
//     them for nothing.
//   - audio-create makes two songs from one call, as suno.com's Create does.
//     It once took a clip_count to ask for one; Suno dropped that on
//     2026-10-30 and now refuses arguments it does not declare, so every
//     track is two songs and the dialog says so. Each call sends only what the
//     live schema lists, so the next field Suno drops costs that field, not
//     the album.
//
// The run lives in this process, not the database: it is minutes of polling,
// and a run the window was closed on cannot be resumed from a row — its songs
// carry on in Suno either way, and the producer can file them from there.
// What does outlive it is the clip record (suno_track_clips), written the
// moment Suno names a track's songs, so the next run's dialog knows a track
// has songs already and does not make it again unasked.
//
// Two more things the server does shape the middle of the file: the account
// has a limit on songs in progress (sunoAccountGate), and audio-create takes
// an idempotency key, which is what lets a failed track be recovered without
// paying twice (the sunoRecover* kinds).
// ---------------------------------------------------------------------------

// sunoRunEvent carries a run's whole state to the window on every change.
const sunoRunEvent = "sunomcp:run"

// Suno's own limits on audio-create, from its input schema.
const (
	sunoTitleLimit  = 256
	sunoStyleLimit  = 1000
	sunoLyricsLimit = 5000
	sunoMinSeconds  = 15
	sunoMaxSeconds  = 360
)

// sunoWaitLimit is how long one track's songs are waited on before the run
// gives up on them. Generous: a busy Suno takes minutes, and the songs are not
// lost by giving up — they finish in the library.
var sunoWaitLimit = 20 * time.Minute

// sunoParallel is how many tracks are downloaded at once. How many are being
// made at once is the account's limit, sunoAccountGate. Sending stays one at a
// time, so running out of credits stops at the track that ran out rather than
// at whichever of several racing calls lost.
const sunoParallel = 3

// toolCaller is what the run needs of a server.
type toolCaller interface {
	CallTool(ctx context.Context, name string, args any) (mcpclient.ToolResult, error)
}

// toolLister is a server that can say what its tools take. The real client
// can; a stand-in need not.
type toolLister interface {
	ListTools(ctx context.Context) ([]mcpclient.Tool, error)
}

var errSunoNotConnected = errors.New("Suno is not connected — authorize it in Settings → MCP servers")

// sunoClient is the Suno server's client, a variable so a test can stand in
// for Suno.
var sunoClient = func(a *App) (toolCaller, error) {
	record, err := a.mcpServerRecord(sunoServerID)
	if err != nil {
		return nil, err
	}
	if record.state() != mcpConnected {
		return nil, errSunoNotConnected
	}
	return a.mcpClient(record), nil
}

// sunoConnected says whether Suno is signed in, from the stored record alone.
// It reaches nothing: an interview turn asks it every time, and a turn must not
// wait on Suno to learn what Settings already shows. A sign-in Suno has since
// refused is learned the first time something calls it, which marks the record.
func (a *App) sunoConnected() bool {
	record, err := a.mcpServerRecord(sunoServerID)
	return err == nil && record.state() == mcpConnected
}

// sunoDownloadHTTP fetches the files audio-download points at.
var sunoDownloadHTTP = &http.Client{Timeout: 10 * time.Minute}

// SunoAccount is account-usage, for the dialog to show before anything is spent.
type SunoAccount struct {
	Plan             string `json:"plan"`
	CreditsRemaining int    `json:"creditsRemaining"`
	MonthlyLimit     int    `json:"monthlyLimit"`
	MonthlyUsage     int    `json:"monthlyUsage"`
	// DownloadCreditsRemaining is the separate allowance audio-download spends.
	DownloadCreditsRemaining int      `json:"downloadCreditsRemaining"`
	RenewsOn                 string   `json:"renewsOn"`
	AllowedModels            []string `json:"allowedModels"`
	// Reported is false when the server answered without a suno_account, so
	// the dialog does not show zeros as if they were balances.
	Reported bool `json:"reported"`
}

// GetSunoAccount reads the plan and the credits. It spends nothing.
func (a *App) GetSunoAccount() (SunoAccount, error) {
	client, err := sunoClient(a)
	if err != nil {
		return SunoAccount{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return a.sunoAccount(ctx, client)
}

func (a *App) sunoAccount(ctx context.Context, client toolCaller) (SunoAccount, error) {
	res, err := client.CallTool(ctx, "account-usage", map[string]any{})
	if err != nil {
		return SunoAccount{}, a.sunoError(err)
	}
	var usage struct {
		AllowedModels []string `json:"allowed_models"`
		Account       *struct {
			CreditsRemaining         int    `json:"credits_remaining"`
			DownloadCreditsRemaining int    `json:"download_credits_remaining"`
			MonthlyLimit             int    `json:"monthly_limit"`
			MonthlyUsage             int    `json:"monthly_usage"`
			RenewsOn                 string `json:"renews_on"`
			Plan                     struct {
				Name string `json:"name"`
			} `json:"plan"`
		} `json:"suno_account"`
	}
	if err := res.Decode(&usage); err != nil {
		return SunoAccount{}, fmt.Errorf("Suno's account answer could not be read: %w", err)
	}
	out := SunoAccount{AllowedModels: []string{}}
	out.AllowedModels = append(out.AllowedModels, usage.AllowedModels...)
	if acct := usage.Account; acct != nil {
		out.Reported = true
		out.Plan = acct.Plan.Name
		out.CreditsRemaining, out.DownloadCreditsRemaining = acct.CreditsRemaining, acct.DownloadCreditsRemaining
		out.MonthlyLimit, out.MonthlyUsage, out.RenewsOn = acct.MonthlyLimit, acct.MonthlyUsage, acct.RenewsOn
	}
	return out, nil
}

// SunoRunOptions is what the producer chose in the dialog.
type SunoRunOptions struct {
	// TrackIDs is which tracks to make; empty is every track with no take yet.
	TrackIDs []string `json:"trackIds"`
	// Model is a label from allowed_models, "" for the plan's default.
	Model string `json:"model"`
	// Download is the producer's approval to spend a download credit per take.
	Download bool `json:"download"`
}

// Per-track states.
const (
	sunoTrackQueued      = "queued"
	sunoTrackSubmitting  = "submitting"
	sunoTrackGenerating  = "generating"
	sunoTrackDownloading = "downloading"
	sunoTrackFiled       = "filed"
	sunoTrackInLibrary   = "in_library"
	sunoTrackFailed      = "failed"
	sunoTrackSkipped     = "skipped"
	// sunoTrackWaiting is a track that was not made because Suno's account had
	// too many songs in progress: the one Suno turned away, and every track
	// after it, which the run stopped sending. Nothing was made or spent for
	// it; the producer retries it once the account's songs finish.
	sunoTrackWaiting = "waiting"
)

// How a track that did not make it can be recovered. Which one is decided by
// what is known of what Suno did, because the one thing a recovery must not
// do is pay for a second pair of songs when the first pair exists.
//
// Every create a run sends for a track goes under the one key the track has in
// that run (sunoRun.sunoKey) with the arguments it was first sent with, so
// even a recovery chosen wrongly can only get back what that key already made.
// There is deliberately no recovery that makes a second pair: songs that
// failed on Suno's side are left with their reason, and making the track again
// is a new run the producer chooses in the dialog, where it is marked as
// having songs in Suno already.
const (
	// sunoRecoverRetry: Suno answered with a refusal, or was never asked —
	// nothing was made. Sent again under the same key, with the arguments it
	// was sent with before (or, never sent, as it reads now).
	sunoRecoverRetry = "retry"
	// sunoRecoverReplay: the call went out and no answer came back, so Suno may
	// have made the songs. It is sent again with the same idempotency key and
	// the same arguments, which Suno answers with the original songs if it made
	// them and makes them if it did not.
	sunoRecoverReplay = "replay"
	// sunoRecoverResume: Suno named the songs; only waiting on them, or filing
	// them, did not finish. Nothing is created — they are read again by id.
	sunoRecoverResume = "resume"
)

// SunoClip is one song Suno made for a track.
type SunoClip struct {
	ID      string  `json:"id"`
	Status  string  `json:"status"`
	Seconds float64 `json:"seconds"`
	SongURL string  `json:"songUrl"`
	Error   string  `json:"error"`
	// FileID is the take it was filed as, "" until it is.
	FileID string `json:"fileId"`
}

// SunoTrackRun is one track's progress.
type SunoTrackRun struct {
	TrackID  string     `json:"trackId"`
	Name     string     `json:"name"`
	Position int        `json:"position"`
	State    string     `json:"state"`
	Error    string     `json:"error"`
	Clips    []SunoClip `json:"clips"`
	// Recovery is how this track can be picked up again (sunoRecover*), ""
	// while it is going or once it is done.
	Recovery string `json:"recovery"`
}

// sunoSubmission is what was last sent for a track: the key and the exact
// arguments, so a replay is byte-for-byte the call it replays — Suno answers
// 409 to a key reused with different input, and the producer may have edited
// the lyrics since.
type sunoSubmission struct {
	key  string
	args map[string]any
}

// SunoAlbumRun is one press of the button.
type SunoAlbumRun struct {
	ID      string `json:"id"`
	AlbumID string `json:"albumId"`
	// State is running, done, failed or cancelled; "" means no run.
	State      string         `json:"state"`
	Error      string         `json:"error"`
	StartedAt  string         `json:"startedAt"`
	FinishedAt string         `json:"finishedAt"`
	Options    SunoRunOptions `json:"options"`
	Tracks     []SunoTrackRun `json:"tracks"`
	// Before and After are the account at either end, so the run says what
	// it spent; After is unreported until the run ends.
	Before SunoAccount `json:"before"`
	After  SunoAccount `json:"after"`
}

type sunoRun struct {
	mu     sync.Mutex
	state  SunoAlbumRun
	cancel context.CancelFunc
	// sent is each track's submission, by track id: set the first time the
	// track is sent and never replaced, so every later send of it in this run
	// is the same call.
	sent map[string]sunoSubmission
	// clips is the clip ids Suno named for each track in this run. Once a
	// track has them, no create is sent for it again in this run whatever its
	// recovery says — its songs are read back by id instead.
	clips map[string][]string
}

// sunoKey is a track's idempotency key in this run. It is the same for every
// send of the track — a first send, a retry after a refusal, a replay after a
// lost answer — so Suno can only ever make one pair under it. A fresh key per
// retry was tried (2026-11-28) and dropped: it is a second paid creation the
// moment a "refusal" turns out to have been an answer that did not arrive.
func (r *sunoRun) sunoKey(trackID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.ID + ":" + trackID
}

func (r *sunoRun) submission(trackID string) (sunoSubmission, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sent[trackID]
	return s, ok
}

// submissionFor is the track's submission, made from build the first time.
func (r *sunoRun) submissionFor(trackID string, build func(key string) map[string]any) sunoSubmission {
	key := r.sunoKey(trackID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sent[trackID]; ok {
		return s
	}
	s := sunoSubmission{key: key, args: build(key)}
	r.sent[trackID] = s
	return s
}

func (r *sunoRun) knownClips(trackID string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.clips[trackID]...)
}

func (r *sunoRun) rememberClips(trackID string, ids []string) {
	r.mu.Lock()
	r.clips[trackID] = append([]string{}, ids...)
	r.mu.Unlock()
}

// sunoTracksInFlight is every track some run is working on now, across every
// album in the process, guarded by sunoRunsMu. A track is claimed in the same
// critical section that sets its run going and let go when its job ends, so
// two presses — a double click, Retry beside Start, an agent beside the
// window — cannot both send it.
var sunoTracksInFlight = map[string]bool{}

// claimSunoTracks claims the jobs' tracks, all or none. Held: sunoRunsMu.
func claimSunoTracks(jobs []sunoJob) error {
	for _, j := range jobs {
		if sunoTracksInFlight[j.track.ID] {
			return fmt.Errorf("%q is already being sent to Suno — wait for it to finish", j.track.Name)
		}
	}
	for _, j := range jobs {
		sunoTracksInFlight[j.track.ID] = true
	}
	return nil
}

func releaseSunoTracks(jobs []sunoJob) {
	sunoRunsMu.Lock()
	for _, j := range jobs {
		delete(sunoTracksInFlight, j.track.ID)
	}
	sunoRunsMu.Unlock()
}

func newSunoRun(albumID string, opts SunoRunOptions, cancel context.CancelFunc) *sunoRun {
	return &sunoRun{
		cancel: cancel,
		state: SunoAlbumRun{
			ID: newID("sunorun"), AlbumID: albumID, State: "running", StartedAt: nowStamp(),
			Options: opts, Tracks: []SunoTrackRun{},
		},
		sent:  map[string]sunoSubmission{},
		clips: map[string][]string{},
	}
}

// ---------------------------------------------------------------------------
// The account's limit on songs in progress
//
// Suno refuses audio-create with concurrency_limit_exceeded ("too many songs
// in progress on your suno.com account") once the account has a certain number
// of songs generating. The limit is the account's, not this app's or this
// album's: two albums running here, or the producer making songs on suno.com,
// all count. Suno does not say what the number is, so the gate starts at a
// guess and learns it — a refusal lowers it to what was in flight then, and a
// track finishing raises it again one step at a time, back to the guess, since
// the songs that crowded it out may have been made elsewhere and be done.
//
// A track holds a place from just before its call until its songs settle
// (complete or error), which is when Suno stops counting them. Downloading
// does not hold one.
//
// The gate only keeps this app from crowding the account itself. When Suno
// refuses anyway, the run stops sending (sendSunoTrack): the songs crowding
// the account may be the producer's on suno.com, which nothing here can wait
// out sensibly, and a run that loops on the refusal keeps the album "running"
// for as long as someone else's songs take while looking as if it is working.
// ---------------------------------------------------------------------------

// sunoInFlightTracks is the starting guess, in tracks (two songs each).
const sunoInFlightTracks = 3

type sunoGate struct {
	mu       sync.Mutex
	limit    int
	inFlight int
	// freed is closed and replaced whenever a place is given back, so a
	// waiter wakes as soon as there is room rather than on a timer.
	freed chan struct{}
}

var sunoAccountGate = &sunoGate{limit: sunoInFlightTracks, freed: make(chan struct{})}

// acquire waits for a place.
func (g *sunoGate) acquire(ctx context.Context) error {
	for {
		g.mu.Lock()
		if g.inFlight < g.limit {
			g.inFlight++
			g.mu.Unlock()
			return nil
		}
		freed := g.freed
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-freed:
		}
	}
}

// release gives a place back. settled says the track's songs finished, which
// is evidence the account has room again, so a lowered limit creeps back up.
func (g *sunoGate) release(settled bool) {
	g.mu.Lock()
	g.inFlight--
	if settled && g.limit < sunoInFlightTracks {
		g.limit++
	}
	close(g.freed)
	g.freed = make(chan struct{})
	g.mu.Unlock()
}

// refused is Suno saying the account is full while the caller held a place.
// The limit drops to the places the others hold — at least one, or nothing
// would ever be sent again — and the caller's place is given back.
func (g *sunoGate) refused() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.inFlight--
	others := g.inFlight
	if g.limit != max(1, others) {
		log.Printf("aimusicmaker: Suno's account is full at %d tracks in flight here — sending at most %d at once", others+1, max(1, others))
	}
	g.limit = max(1, others)
	close(g.freed)
	g.freed = make(chan struct{})
}

var (
	sunoRunsMu sync.Mutex
	sunoRuns   = map[string]*sunoRun{}
)

func (r *sunoRun) snapshot() SunoAlbumRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.state
	out.Tracks = make([]SunoTrackRun, len(r.state.Tracks))
	for i, t := range r.state.Tracks {
		t.Clips = append([]SunoClip{}, t.Clips...)
		out.Tracks[i] = t
	}
	out.Options.TrackIDs = append([]string{}, r.state.Options.TrackIDs...)
	return out
}

// update changes the run and tells the window.
func (a *App) updateSunoRun(r *sunoRun, change func(*SunoAlbumRun)) {
	r.mu.Lock()
	change(&r.state)
	r.mu.Unlock()
	a.emit(sunoRunEvent, r.snapshot())
}

func (a *App) updateSunoTrack(r *sunoRun, index int, change func(*SunoTrackRun)) {
	a.updateSunoRun(r, func(s *SunoAlbumRun) { change(&s.Tracks[index]) })
}

// GetSunoAlbumRun is the album's latest run in this process, or one with no
// state when there has been none.
func (a *App) GetSunoAlbumRun(albumID string) SunoAlbumRun {
	sunoRunsMu.Lock()
	r := sunoRuns[albumID]
	sunoRunsMu.Unlock()
	if r == nil {
		return SunoAlbumRun{AlbumID: albumID, Tracks: []SunoTrackRun{}, Options: SunoRunOptions{TrackIDs: []string{}}}
	}
	return r.snapshot()
}

// CancelSunoAlbumRun stops waiting. What was already sent carries on in Suno
// and lands in the library; nothing more is sent or downloaded.
func (a *App) CancelSunoAlbumRun(albumID string) SunoAlbumRun {
	sunoRunsMu.Lock()
	r := sunoRuns[albumID]
	sunoRunsMu.Unlock()
	if r != nil && r.cancel != nil {
		r.cancel()
	}
	return a.GetSunoAlbumRun(albumID)
}

// RetrySunoAlbumTracks picks up tracks the album's last run did not finish,
// each the way its Recovery says: a refused, unsent or unanswered track is
// sent again under its own key with the arguments it was sent with, and a
// track whose songs Suno named has them read again by id — never a new
// create. trackIDs empty is every track that has a recovery.
//
// It joins the last run rather than starting a new one: the keys and the
// exact arguments they were sent with live on that run, and a new run's keys
// would let Suno make a second pair of songs for a call that may have made
// the first.
func (a *App) RetrySunoAlbumTracks(albumID string, trackIDs []string) (SunoAlbumRun, error) {
	if a.store == nil {
		return SunoAlbumRun{}, errNoStore
	}
	sunoRunsMu.Lock()
	run := sunoRuns[albumID]
	sunoRunsMu.Unlock()
	if run == nil {
		return SunoAlbumRun{}, errors.New("there is no Suno run for this album since the app opened — start one with Create via Suno MCP")
	}
	snapshot := run.snapshot()
	if snapshot.State == "running" {
		return SunoAlbumRun{}, errors.New("wait for this run to finish before retrying its tracks")
	}
	client, err := sunoClient(a)
	if err != nil {
		return SunoAlbumRun{}, err
	}
	tracks, err := a.ListTracks(albumID)
	if err != nil {
		return SunoAlbumRun{}, err
	}
	byID := map[string]Track{}
	for _, t := range tracks {
		byID[t.ID] = t
	}
	named := map[string]bool{}
	for _, id := range trackIDs {
		named[id] = true
	}

	jobs := []sunoJob{}
	for i, tr := range snapshot.Tracks {
		if len(named) > 0 && !named[tr.TrackID] {
			continue
		}
		if tr.Recovery == "" {
			if len(named) > 0 {
				return SunoAlbumRun{}, fmt.Errorf("%q has nothing to retry", tr.Name)
			}
			continue
		}
		t, ok := byID[tr.TrackID]
		if !ok {
			return SunoAlbumRun{}, fmt.Errorf("%q is no longer on this album", tr.Name)
		}
		kind := tr.Recovery
		// Songs Suno named are read back, whatever the recovery says: this is
		// the last line between a wrong label and a second paid pair.
		if len(run.knownClips(t.ID)) > 0 {
			kind = sunoRecoverResume
		}
		_, sent := run.submission(t.ID)
		switch {
		case kind == sunoRecoverReplay && !sent:
			return SunoAlbumRun{}, fmt.Errorf("%q's last call to Suno is not known any more — check your Suno library before making it again", t.Name)
		case kind == sunoRecoverRetry && !sent && strings.TrimSpace(t.Prompt) == "" && strings.TrimSpace(t.Lyrics) == "":
			return SunoAlbumRun{}, fmt.Errorf("%q has neither a style prompt nor lyrics — write one first", t.Name)
		}
		jobs = append(jobs, sunoJob{index: i, track: t, kind: kind})
	}
	if len(jobs) == 0 {
		return SunoAlbumRun{}, errors.New("no track in the last run needs retrying")
	}

	ctx, cancel := context.WithCancel(context.Background())
	sunoRunsMu.Lock()
	// Checked again under the lock that StartSunoAlbumRun takes, so two
	// presses cannot both send.
	if current := sunoRuns[albumID]; current != run || run.snapshot().State == "running" {
		sunoRunsMu.Unlock()
		cancel()
		return SunoAlbumRun{}, errors.New("this album's run changed — look again before retrying")
	}
	run.mu.Lock()
	// A press that read the run before another press's retry went out — and
	// finished — would otherwise pass every check above. A track that still
	// needs recovering still says so; one that was recovered meanwhile says
	// nothing, and the press is refused rather than sent again.
	for _, j := range jobs {
		if run.state.Tracks[j.index].Recovery == "" {
			run.mu.Unlock()
			sunoRunsMu.Unlock()
			cancel()
			return SunoAlbumRun{}, fmt.Errorf("%q was picked up already — look again before retrying", j.track.Name)
		}
	}
	if err := claimSunoTracks(jobs); err != nil {
		run.mu.Unlock()
		sunoRunsMu.Unlock()
		cancel()
		return SunoAlbumRun{}, err
	}
	run.cancel = cancel
	run.state.State, run.state.Error, run.state.FinishedAt = "running", "", ""
	for _, j := range jobs {
		tr := &run.state.Tracks[j.index]
		tr.State, tr.Error, tr.Recovery = sunoTrackQueued, "", ""
	}
	run.mu.Unlock()
	sunoRunsMu.Unlock()
	a.emit(sunoRunEvent, run.snapshot())
	go func() {
		defer run.cancel()
		inputs := a.sunoToolInputs(ctx, client, "audio-create")
		stop := a.makeSunoTracks(ctx, run, client, jobs, inputs)
		// Let go before the run says it has finished, so a Retry pressed on
		// that news is not refused as still in flight.
		releaseSunoTracks(jobs)
		a.finishSunoRun(ctx, run, client, stop)
	}()
	return run.snapshot(), nil
}

// StartSunoAlbumRun begins making the album's tracks and answers at once; the
// run reports itself on sunomcp:run and through GetSunoAlbumRun.
func (a *App) StartSunoAlbumRun(albumID string, opts SunoRunOptions) (SunoAlbumRun, error) {
	if a.store == nil {
		return SunoAlbumRun{}, errNoStore
	}
	client, err := sunoClient(a)
	if err != nil {
		return SunoAlbumRun{}, err
	}
	tracks, err := a.ListTracks(albumID)
	if err != nil {
		return SunoAlbumRun{}, err
	}
	made, err := a.store.sunoSongsByTrack(albumID)
	if err != nil {
		return SunoAlbumRun{}, err
	}
	chosen := []Track{}
	if len(opts.TrackIDs) == 0 {
		for _, t := range tracks {
			// A track imported from Suno is a song that exists there already;
			// making it again would pay for a copy of what the producer has.
			// So is one an earlier run made songs for, filed or not.
			if len(t.Files) == 0 && t.SunoImportID == "" && made[t.ID] == 0 {
				chosen = append(chosen, t)
			}
		}
	} else {
		want := map[string]bool{}
		for _, id := range opts.TrackIDs {
			want[id] = true
		}
		for _, t := range tracks {
			if want[t.ID] {
				chosen = append(chosen, t)
			}
		}
	}
	if len(chosen) == 0 {
		return SunoAlbumRun{}, errors.New("no tracks to make — every track has a take, has songs in Suno already or was imported from there, or none was chosen")
	}
	for _, t := range chosen {
		if strings.TrimSpace(t.Prompt) == "" && strings.TrimSpace(t.Lyrics) == "" {
			return SunoAlbumRun{}, fmt.Errorf("%q has neither a style prompt nor lyrics — write one first", t.Name)
		}
	}

	sunoRunsMu.Lock()
	if existing := sunoRuns[albumID]; existing != nil {
		last := existing.snapshot()
		if last.State == "running" {
			sunoRunsMu.Unlock()
			return SunoAlbumRun{}, errors.New("this album is already being made through Suno")
		}
		// A new run takes new keys. For a track whose last call was never
		// answered that is exactly the blind second creation the replay is
		// there to prevent, so it has to be recovered instead.
		want := map[string]bool{}
		for _, t := range chosen {
			want[t.ID] = true
		}
		// So is one whose songs Suno named but that did not finish: they
		// exist, and only want reading back.
		for _, tr := range last.Tracks {
			if !want[tr.TrackID] {
				continue
			}
			switch tr.Recovery {
			case sunoRecoverReplay:
				sunoRunsMu.Unlock()
				return SunoAlbumRun{}, fmt.Errorf("%q may already have songs in Suno from the last run — use Recover on it instead of making it again", tr.Name)
			case sunoRecoverResume:
				sunoRunsMu.Unlock()
				return SunoAlbumRun{}, fmt.Errorf("%q already has songs in Suno from the last run — use Check again on it to file them instead of making it again", tr.Name)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := newSunoRun(albumID, opts, cancel)
	run.state.Options.TrackIDs = []string{}
	jobs := []sunoJob{}
	for i, t := range chosen {
		run.state.Options.TrackIDs = append(run.state.Options.TrackIDs, t.ID)
		run.state.Tracks = append(run.state.Tracks, SunoTrackRun{
			TrackID: t.ID, Name: t.Name, Position: t.Position, State: sunoTrackQueued, Clips: []SunoClip{},
		})
		jobs = append(jobs, sunoJob{index: i, track: t})
	}
	if err := claimSunoTracks(jobs); err != nil {
		sunoRunsMu.Unlock()
		cancel()
		return SunoAlbumRun{}, err
	}
	sunoRuns[albumID] = run
	sunoRunsMu.Unlock()

	// The balance before anything is spent, so the end can say what was.
	// Not fatal: a server that stops reporting usage can still make songs.
	if before, err := a.sunoAccount(ctx, client); err == nil {
		run.mu.Lock()
		run.state.Before = before
		run.mu.Unlock()
	}
	a.emit(sunoRunEvent, run.snapshot())
	go func() {
		defer run.cancel()
		// What audio-create takes today, read once per run (it costs nothing).
		inputs := a.sunoToolInputs(ctx, client, "audio-create")
		stop := a.makeSunoTracks(ctx, run, client, jobs, inputs)
		releaseSunoTracks(jobs)
		a.finishSunoRun(ctx, run, client, stop)
	}()
	return run.snapshot(), nil
}

// sunoJob is one track for makeSunoTracks: index is its place in the run,
// kind "" for a first send or the Recovery it is being picked up by.
type sunoJob struct {
	index int
	track Track
	kind  string
}

// makeSunoTracks sends the tracks in order and waits for all of them. Sends
// go one at a time, so the producer sees them go in order and an empty
// balance stops the run at the track it ran out on; each track's songs are
// then waited on beside the next send, as far as the account's limit allows.
// It answers why it stopped sending, nil when it did not.
func (a *App) makeSunoTracks(ctx context.Context, run *sunoRun, client toolCaller, jobs []sunoJob, inputs map[string]bool) error {
	var wg sync.WaitGroup
	var stop error
	for _, j := range jobs {
		if stop == nil && ctx.Err() != nil {
			stop = ctx.Err()
		}
		// A full account stops creates, not reads: songs Suno already named
		// cost nothing more to read back, and settling them is what makes room.
		blocked := stop != nil && !(errors.Is(stop, errSunoConcurrency) && j.kind == sunoRecoverResume)
		if blocked {
			a.updateSunoTrack(run, j.index, func(tr *SunoTrackRun) { markSunoNotSent(tr, j.kind, stop) })
			continue
		}

		var ids []string
		if j.kind == sunoRecoverResume {
			ids = run.knownClips(j.track.ID)
			if len(ids) == 0 {
				for _, c := range run.snapshot().Tracks[j.index].Clips {
					ids = append(ids, c.ID)
				}
			}
			a.updateSunoTrack(run, j.index, func(tr *SunoTrackRun) { tr.State = sunoTrackGenerating })
			// Songs still generating count against the account like any other,
			// so a resumed track holds a place too.
			if err := sunoAccountGate.acquire(ctx); err != nil {
				a.updateSunoTrack(run, j.index, func(tr *SunoTrackRun) {
					tr.State, tr.Error, tr.Recovery = sunoTrackFailed, sunoStoppedText(err, "before its songs were read again"), sunoRecoverResume
				})
				continue
			}
		} else {
			sent, err := a.sendSunoTrack(ctx, run, client, j.index, j.track, inputs, j.kind)
			if err != nil {
				if errors.Is(err, errSunoOutOfCredits) || errors.Is(err, errSunoSignIn) || errors.Is(err, errSunoConcurrency) {
					stop = err
				}
				continue
			}
			ids = sent
			run.rememberClips(j.track.ID, ids)
			// Kept as soon as Suno names them, not only once a take is filed:
			// a run without downloads, or one stopped before them, made songs
			// that are this track's all the same, and the Suno browser — and
			// the next run's dialog — should say so.
			if err := a.store.recordSunoRunClips(j.track.ID, run.snapshot().ID, ids); err != nil {
				log.Printf("aimusicmaker: could not record %s's Suno songs: %v", j.track.Name, err)
			} else {
				a.store.changed(scopeSunoImports)
			}
			a.updateSunoTrack(run, j.index, func(tr *SunoTrackRun) {
				tr.State, tr.Error, tr.Recovery = sunoTrackGenerating, "", ""
				tr.Clips = tr.Clips[:0]
				for _, id := range ids {
					tr.Clips = append(tr.Clips, SunoClip{ID: id, Status: "submitted"})
				}
			})
		}
		wg.Add(1)
		go func(j sunoJob, ids []string) {
			defer wg.Done()
			a.finishSunoTrack(ctx, run, client, j.index, j.track, ids, run.snapshot().Options)
		}(j, ids)
	}
	wg.Wait()
	return stop
}

// markSunoNotSent is a track the run stopped before sending, for stop. Its
// recovery is the one it came in with — a replay is still a replay, since
// nothing new is known of that call — or a retry for a first send.
func markSunoNotSent(tr *SunoTrackRun, kind string, stop error) {
	switch kind {
	case sunoRecoverResume:
		tr.State, tr.Error, tr.Recovery = sunoTrackFailed, sunoStoppedText(stop, "before its songs were read again"), sunoRecoverResume
		return
	case sunoRecoverReplay:
		tr.Recovery = sunoRecoverReplay
	default:
		tr.Recovery = sunoRecoverRetry
	}
	tr.State, tr.Error = sunoTrackSkipped, ""
	if errors.Is(stop, errSunoConcurrency) {
		tr.State, tr.Error = sunoTrackWaiting, sunoNotSentText
	}
}

// What a track reads when Suno's account is full: the one Suno turned away,
// and the ones the run then held back.
const (
	sunoRefusedText = "Not made: Suno has too many songs in progress on your account. Nothing was made or spent — retry this track once your songs in progress on suno.com finish."
	sunoNotSentText = "Not sent: Suno's account was full, so the run stopped sending. Nothing was made or spent — retry once your songs in progress on suno.com finish."
)

// sendSunoTrack sends one track once this app's share of the account has
// room, and answers the clip ids with the account place still held for them.
// An error has already been written onto the track, with how it can be
// recovered.
//
// Every send of a track in a run is the same call: its one key and the
// arguments it was first sent with (sunoRun.submissionFor). So a retry after
// a refusal, a replay after a lost answer, and a second press racing the
// first all reach Suno as one request, which it makes at most once. A track
// whose songs Suno already named is not sent at all.
//
// A concurrency refusal (errSunoAccountBusy) is answered at once with
// errSunoConcurrency, which stops the run: it is not a few-second rate limit,
// the account is full until songs finish, and every track after this one
// would be turned away the same way.
func (a *App) sendSunoTrack(ctx context.Context, run *sunoRun, client toolCaller, index int, t Track, inputs map[string]bool, kind string) ([]string, error) {
	if err := sunoAccountGate.acquire(ctx); err != nil {
		a.failSunoSend(run, index, err, kind)
		return nil, err
	}
	if ids := run.knownClips(t.ID); len(ids) > 0 {
		// Reached only if a recovery was mislabelled: read, never remake.
		log.Printf("aimusicmaker: %s already has songs from this run — reading them instead of creating again", t.Name)
		return ids, nil
	}
	a.updateSunoTrack(run, index, func(tr *SunoTrackRun) { tr.State, tr.Error = sunoTrackSubmitting, "" })
	opts := run.snapshot().Options
	sub := run.submissionFor(t.ID, func(key string) map[string]any {
		args := sunoCreateArgs(t, opts, key)
		keepDeclared("audio-create", args, inputs)
		return args
	})
	ids, err := a.submitSunoTrack(ctx, client, sub.args)
	if err == nil {
		return ids, nil
	}
	if errors.Is(err, errSunoAccountBusy) {
		sunoAccountGate.refused()
		// Suno answers a key it made songs under with those songs, so a
		// refusal — of a first send or a replay alike — means nothing exists
		// under this one. The same key and arguments are sent on retry.
		a.updateSunoTrack(run, index, func(tr *SunoTrackRun) {
			tr.State, tr.Error, tr.Recovery = sunoTrackWaiting, sunoRefusedText, sunoRecoverRetry
		})
		return nil, errSunoConcurrency
	}
	sunoAccountGate.release(false)
	a.failSunoSend(run, index, err, kind)
	return nil, err
}

// failSunoSend writes a send that did not go through onto the track: a call
// that may have reached Suno is recovered by replaying it, one Suno refused or
// never saw by sending it again — under the same key either way.
func (a *App) failSunoSend(run *sunoRun, index int, err error, kind string) {
	var unanswered *sunoUnanswered
	switch {
	case errors.As(err, &unanswered):
		a.updateSunoTrack(run, index, func(tr *SunoTrackRun) {
			tr.State, tr.Recovery = sunoTrackFailed, sunoRecoverReplay
			tr.Error = unanswered.Error() + " — Suno may have made the songs anyway. Recover asks again under the same key, which answers the songs if they were made and makes them once if not."
		})
	case errors.Is(err, errSunoKeyConflict):
		// Suno holds something else under this key; no automatic recovery is
		// safe, and the producer can look in the library.
		a.updateSunoTrack(run, index, func(tr *SunoTrackRun) {
			tr.State, tr.Error, tr.Recovery = sunoTrackFailed, err.Error(), ""
		})
	// A bare cancellation is the producer stopping the run before this track
	// went out, while it waited for a place. (One that cut a call short is
	// sunoUnanswered, above.)
	case errors.Is(err, context.Canceled):
		a.updateSunoTrack(run, index, func(tr *SunoTrackRun) { markSunoNotSent(tr, kind, err) })
	default:
		a.updateSunoTrack(run, index, func(tr *SunoTrackRun) {
			tr.State, tr.Error, tr.Recovery = sunoTrackFailed, err.Error(), sunoRecoverRetry
		})
	}
}

// sunoRunWaiting is a run that stopped sending because Suno's account was
// full; its waiting tracks are retried from the album once there is room.
const sunoRunWaiting = "waiting"

// finishSunoRun says how the run ended, with the account's balance after it.
func (a *App) finishSunoRun(ctx context.Context, run *sunoRun, client toolCaller, stop error) {
	after, _ := a.sunoAccount(context.Background(), client)
	a.updateSunoRun(run, func(s *SunoAlbumRun) {
		s.After, s.FinishedAt = after, nowStamp()
		failed, waiting := 0, 0
		for _, tr := range s.Tracks {
			switch tr.State {
			case sunoTrackFailed, sunoTrackSkipped:
				failed++
			case sunoTrackWaiting:
				waiting++
			}
		}
		switch {
		// ctx is only cancelled by the producer here: the run's own cancel is
		// deferred until after this.
		case ctx.Err() != nil:
			s.State = "cancelled"
			s.Error = "Stopped. Songs already sent to Suno carry on there and land in your Suno library."
		// Not a failure: Suno said come back later. The run ends rather than
		// waiting, and says what is left and what to do.
		case errors.Is(stop, errSunoConcurrency):
			s.State = sunoRunWaiting
			s.Error = fmt.Sprintf("%d of %d tracks were not sent. %s", waiting, len(s.Tracks), errSunoConcurrency.Error())
		case stop != nil:
			s.State, s.Error = "failed", stop.Error()
		case failed == len(s.Tracks):
			s.State, s.Error = "failed", "No track was made — see each track for why."
		default:
			s.State, s.Error = "done", ""
			if failed > 0 {
				s.Error = fmt.Sprintf("%d of %d tracks did not make it — see each track for why.", failed, len(s.Tracks))
			}
		}
	})
}

// sunoStoppedText is what a track reads when the producer stopped the run.
func sunoStoppedText(err error, what string) string {
	if errors.Is(err, context.Canceled) {
		return "Stopped " + what + "."
	}
	return err.Error()
}

var (
	errSunoOutOfCredits = errors.New("Suno is out of credits — top up on suno.com, then make the rest")
	errSunoSignIn       = errors.New("Suno's sign-in has expired — authorize it again in Settings → MCP servers")
	errSunoConcurrency  = errors.New("Suno has too many songs in progress on your account, so the run stopped sending. Nothing was made or spent for the waiting tracks — press Retry once your songs in progress on suno.com finish")
	errSunoAccountBusy  = errors.New("Suno has too many songs in progress on your account — try again once some finish")
	errSunoKeyConflict  = errors.New("Suno already holds a different request under this track's key — check your Suno library for its songs before making it again")
)

// sunoUnanswered is a create call whose outcome is not known: it went out,
// and what came back (if anything) did not say what Suno made.
type sunoUnanswered struct{ err error }

func (e *sunoUnanswered) Error() string { return "Suno did not answer the request: " + e.err.Error() }
func (e *sunoUnanswered) Unwrap() error { return e.err }

// sunoError turns what the server said into what the producer should read,
// and marks the server for a new sign-in when that is the trouble.
func (a *App) sunoError(err error) error {
	if err == nil {
		return nil
	}
	if needsSignIn(err) {
		_, _ = a.updateMCPServer(sunoServerID, func(r *mcpServerRecord) {
			r.NeedsAuth, r.LastError = true, err.Error()
		})
		return errSunoSignIn
	}
	var toolErr *mcpclient.ToolError
	if errors.As(err, &toolErr) {
		text := strings.ToLower(toolErr.Text)
		if sunoAccountFull(text) {
			return errSunoAccountBusy
		}
		// Only audio-create sends a key, and only a key reused with different
		// input is a 409 there.
		if strings.Contains(text, "409") || strings.Contains(text, "idempotency") {
			return errSunoKeyConflict
		}
		if strings.Contains(text, "402") || strings.Contains(text, "insufficient_credits") ||
			strings.Contains(text, "quota_exhausted") || strings.Contains(text, "out of credits") {
			return errSunoOutOfCredits
		}
		return fmt.Errorf("Suno refused: %s", strings.TrimSpace(toolErr.Text))
	}
	return err
}

// sunoRateLimited is a refusal worth waiting out.
func sunoRateLimited(err error) bool {
	var toolErr *mcpclient.ToolError
	if !errors.As(err, &toolErr) {
		return false
	}
	text := strings.ToLower(toolErr.Text)
	// A full account may come back as a 429 too, but it is not waited out on
	// a few seconds' timer: it waits for songs to finish (sendSunoTrack).
	return (strings.Contains(text, "429") || strings.Contains(text, "rate_limited")) && !sunoAccountFull(text)
}

// sunoAccountFull is Suno's refusal for an account with too many songs in
// progress: `concurrency_limit_exceeded`, "too many songs in progress on your
// suno.com account, please retry later". It is account-wide — songs made on
// suno.com count — and nothing was made or spent.
func sunoAccountFull(text string) bool {
	return strings.Contains(text, "concurrency_limit_exceeded") || strings.Contains(text, "too many songs in progress")
}

// sunoCreateArgs is audio-create's custom mode, filled the way the extension
// fills Suno's form: title, style, lyrics and duration.
func sunoCreateArgs(t Track, opts SunoRunOptions, key string) map[string]any {
	args := map[string]any{
		"title":           clip(strings.TrimSpace(t.Name), sunoTitleLimit),
		"idempotency_key": key,
	}
	if style := strings.TrimSpace(t.Prompt); style != "" {
		args["style"] = clip(style, sunoStyleLimit)
	}
	if lyrics := strings.TrimSpace(t.Lyrics); lyrics != "" {
		args["lyrics"] = clip(lyrics, sunoLyricsLimit)
	} else {
		// Custom mode with no lyrics is refused unless it says it means it.
		args["instrumental"] = true
	}
	if t.TargetSeconds > 0 {
		seconds := min(max(t.TargetSeconds, sunoMinSeconds), sunoMaxSeconds)
		args["duration"] = seconds
		// A soft target, the way the form treats it. Strict caps the song at
		// the length and cuts off one that overruns mid-phrase, which is worse
		// than a song that runs a little long.
		args["duration_strict"] = false
	}
	if opts.Model != "" {
		args["model"] = opts.Model
	}
	return args
}

// clip cuts s to n characters (runes, since lyrics are not ASCII).
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// sunoToolInputs is the set of arguments a tool's listed inputSchema
// declares. It is read from the server when the client can list its tools —
// and the fresh list is kept, so Settings shows it too — or else from the list
// stored at the last sign-in. nil means neither said, and nothing is dropped.
func (a *App) sunoToolInputs(ctx context.Context, client toolCaller, name string) map[string]bool {
	// Always read fresh (maxAge 0): a run is about to spend credits, and a
	// minute-old list is the one that let clip_count through.
	for _, tool := range a.sunoListedTools(ctx, client, 0) {
		if tool.Name == name {
			return declaredInputs(tool.InputSchema)
		}
	}
	return nil
}

// declaredInputs is the property names of a JSON schema, nil when it lists
// none — a schema that says nothing is no reason to send nothing.
func declaredInputs(schema json.RawMessage) map[string]bool {
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(schema, &s) != nil || len(s.Properties) == 0 {
		return nil
	}
	out := map[string]bool{}
	for name := range s.Properties {
		out[name] = true
	}
	return out
}

// keepDeclared drops (and logs) every argument the tool does not declare, so
// a field Suno has since removed costs that field rather than the whole call.
func keepDeclared(tool string, args map[string]any, declared map[string]bool) {
	if declared == nil {
		return
	}
	for name := range args {
		if !declared[name] {
			delete(args, name)
			log.Printf("aimusicmaker: %s no longer takes %q — sent without it", tool, name)
		}
	}
}

// unknownArgument is the argument Suno named when it refused one.
var unknownArgument = regexp.MustCompile(`unknown argument "([^"]+)"`)

// submitSunoTrack makes one audio-create call with args — idempotency key and
// all — and answers the clip ids Suno made: two, as suno.com's Create makes,
// since audio-create no longer takes a count. It is retried through rate
// limits and dropped connections under the same key, so a retry gets the
// songs the first call made rather than paying again, and once per argument
// Suno says it does not know (a tool list gone stale mid-run).
//
// What goes wrong comes back as one of three kinds, because each is recovered
// differently: a refusal (Suno answered with an error, so nothing was made), a
// full account (errSunoAccountBusy, also nothing made), or *sunoUnanswered
// (the call may have reached Suno and nothing says what it did).
func (a *App) submitSunoTrack(ctx context.Context, client toolCaller, args map[string]any) ([]string, error) {
	var res mcpclient.ToolResult
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		res, err = client.CallTool(ctx, "audio-create", args)
		if err == nil || ctx.Err() != nil {
			break
		}
		var toolErr *mcpclient.ToolError
		if errors.As(err, &toolErr) {
			// The tool list was stale: drop what was named and go again now.
			if m := unknownArgument.FindStringSubmatch(toolErr.Text); m != nil {
				if _, sent := args[m[1]]; sent && m[1] != "idempotency_key" {
					delete(args, m[1])
					log.Printf("aimusicmaker: audio-create refused %q — sent again without it", m[1])
					continue
				}
			}
			if sunoAccountFull(strings.ToLower(toolErr.Text)) {
				break
			}
		}
		retry := sunoRateLimited(err) || (!errors.As(err, &toolErr) && !needsSignIn(err))
		if !retry {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(attempt+1) * 5 * time.Second):
		}
	}
	if err != nil {
		var toolErr *mcpclient.ToolError
		if errors.As(err, &toolErr) || needsSignIn(err) {
			return nil, a.sunoError(err)
		}
		// No answer from Suno: a dropped connection, a timeout, or the
		// producer stopping the run while the call was out.
		if errors.Is(err, context.Canceled) {
			err = errors.New("the run was stopped while the request was out")
		}
		return nil, &sunoUnanswered{err: err}
	}
	var created struct {
		ID      string   `json:"id"`
		ClipIDs []string `json:"clip_ids"`
	}
	decodeErr := res.Decode(&created)
	ids := created.ClipIDs
	if len(ids) == 0 && created.ID != "" {
		ids = []string{created.ID}
	}
	if len(ids) == 0 {
		// An answer in a shape that does not read still names the songs in
		// its text ("This made 2 songs, one per id"). Those ids are as good as
		// the field's: they are what Suno made, so nothing is made again.
		ids = sunoClipIDsIn(res.Text())
	}
	if len(ids) == 0 {
		// Suno answered without an error, so the songs most likely exist;
		// only a replay under the same key can say which they are.
		if decodeErr != nil {
			return nil, &sunoUnanswered{err: fmt.Errorf("its answer could not be read (%v)", decodeErr)}
		}
		return nil, &sunoUnanswered{err: errors.New("it answered without a song id")}
	}
	return ids, nil
}

// sunoClipIDAnywhere finds clip ids in prose.
var sunoClipIDAnywhere = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func sunoClipIDsIn(text string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, id := range sunoClipIDAnywhere.FindAllString(strings.ToLower(text), -1) {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// sunoClipAnswer is the part of a clip object the run reads.
type sunoClipAnswer struct {
	ID       string          `json:"id"`
	Status   string          `json:"status"`
	Title    string          `json:"title"`
	SongURL  string          `json:"song_url"`
	Error    json.RawMessage `json:"error"`
	Metadata struct {
		Duration float64 `json:"duration"`
	} `json:"metadata"`
}

func (c sunoClipAnswer) errorText() string {
	raw := strings.TrimSpace(string(c.Error))
	if raw == "" || raw == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(c.Error, &s) == nil {
		return s
	}
	var obj struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	if json.Unmarshal(c.Error, &obj) == nil && (obj.Message != "" || obj.Code != "") {
		return strings.TrimSpace(obj.Message + " " + obj.Code)
	}
	return raw
}

func sunoSettled(status string) bool { return status == "complete" || status == "error" }

// sunoDownloads is how many tracks are downloaded at once, across every run.
var sunoDownloads = make(chan struct{}, sunoParallel)

// finishSunoTrack waits for a track's songs and files them. It is called
// holding the track's place on the account, and gives it back once the songs
// settle — Suno stops counting them then, whether or not they are filed.
func (a *App) finishSunoTrack(ctx context.Context, run *sunoRun, client toolCaller, index int, t Track, ids []string, opts SunoRunOptions) {
	clips, err := a.waitSunoClips(ctx, client, ids, func(clips []sunoClipAnswer) {
		a.updateSunoTrack(run, index, func(tr *SunoTrackRun) { mergeSunoClips(tr, clips) })
	})
	sunoAccountGate.release(err == nil)
	if err != nil {
		// The ids are known, so this is never sent again: Recover reads the
		// same songs back.
		a.updateSunoTrack(run, index, func(tr *SunoTrackRun) {
			tr.State, tr.Error, tr.Recovery = sunoTrackFailed, sunoStoppedText(err, "while Suno was making it — the songs carry on in your Suno library"), sunoRecoverResume
		})
		return
	}
	good := []sunoClipAnswer{}
	var failures []string
	for _, c := range clips {
		if c.Status == "complete" {
			good = append(good, c)
		} else if msg := c.errorText(); msg != "" {
			failures = append(failures, msg)
		} else {
			failures = append(failures, "the song ended in "+c.Status)
		}
	}
	if len(good) == 0 {
		// Suno made this track's pair and both failed on its side. Nothing here
		// can recover them, and making another pair is a second spend on a
		// track Suno already made songs for — so it is not offered as a
		// recovery. The producer can choose it in a new run, where the dialog
		// marks the track as having songs in Suno.
		msg := "Suno made this track's songs but both failed on its side"
		if len(failures) > 0 {
			msg += " (" + strings.Join(failures, "; ") + ")"
		}
		msg += ". Nothing more is sent for it; to try again, tick it in a new run — that is a new creation and spends credits."
		a.updateSunoTrack(run, index, func(tr *SunoTrackRun) {
			tr.State, tr.Error, tr.Recovery = sunoTrackFailed, msg, ""
		})
		return
	}
	if !opts.Download {
		a.updateSunoTrack(run, index, func(tr *SunoTrackRun) { tr.State = sunoTrackInLibrary })
		return
	}

	a.updateSunoTrack(run, index, func(tr *SunoTrackRun) { tr.State = sunoTrackDownloading })
	select {
	case sunoDownloads <- struct{}{}:
	case <-ctx.Done():
		a.updateSunoTrack(run, index, func(tr *SunoTrackRun) {
			tr.State, tr.Error, tr.Recovery = sunoTrackFailed, "Stopped before its songs were filed. They are in your Suno library.", sunoRecoverResume
		})
		return
	}
	defer func() { <-sunoDownloads }()
	var problems []string
	for _, c := range good {
		fileID, err := a.fileSunoClip(ctx, client, t, c.ID)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		a.updateSunoTrack(run, index, func(tr *SunoTrackRun) {
			for i := range tr.Clips {
				if tr.Clips[i].ID == c.ID {
					tr.Clips[i].FileID = fileID
				}
			}
		})
	}
	a.updateSunoTrack(run, index, func(tr *SunoTrackRun) {
		filed := 0
		for _, c := range tr.Clips {
			if c.FileID != "" {
				filed++
			}
		}
		switch {
		case filed == 0:
			tr.State = sunoTrackFailed
		default:
			tr.State = sunoTrackFiled
		}
		// A song made but not filed is picked up by reading it again, not
		// by making it again; a take already filed is skipped by clip id.
		if len(problems) > 0 {
			tr.Recovery = sunoRecoverResume
		}
		if len(problems) > 0 {
			tr.Error = strings.Join(problems, "; ")
		} else if len(failures) > 0 {
			tr.Error = "One song failed: " + strings.Join(failures, "; ")
		}
	})
}

func mergeSunoClips(tr *SunoTrackRun, clips []sunoClipAnswer) {
	for _, c := range clips {
		for i := range tr.Clips {
			if tr.Clips[i].ID == c.ID {
				tr.Clips[i].Status, tr.Clips[i].SongURL = c.Status, c.SongURL
				tr.Clips[i].Seconds, tr.Clips[i].Error = c.Metadata.Duration, c.errorText()
			}
		}
	}
}

// waitSunoClips calls audio-wait until every clip is complete or failed.
// audio-wait answers after about fifty seconds with the clips still pending,
// so it is called again until the run's own limit.
func (a *App) waitSunoClips(ctx context.Context, client toolCaller, ids []string, progress func([]sunoClipAnswer)) ([]sunoClipAnswer, error) {
	deadline := time.Now().Add(sunoWaitLimit)
	for {
		res, err := client.CallTool(ctx, "audio-wait", map[string]any{"ids": ids, "until": "complete"})
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if sunoRateLimited(err) && time.Now().Before(deadline) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(5 * time.Second):
				}
				continue
			}
			return nil, a.sunoError(err)
		}
		var answer struct {
			sunoClipAnswer
			Clips []sunoClipAnswer `json:"clips"`
		}
		if err := res.Decode(&answer); err != nil {
			return nil, fmt.Errorf("Suno's answer could not be read: %w", err)
		}
		clips := answer.Clips
		if len(clips) == 0 {
			clips = []sunoClipAnswer{answer.sunoClipAnswer}
		}
		progress(clips)
		settled := len(clips) >= len(ids)
		for _, c := range clips {
			if !sunoSettled(c.Status) {
				settled = false
			}
		}
		if settled {
			return clips, nil
		}
		if time.Now().After(deadline) {
			return nil, errors.New("Suno has not finished after twenty minutes — the songs will land in your Suno library when it does")
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
}

// fileSunoClip downloads one song and files it onto the track as a take.
// A clip already filed — by an earlier run, or recorded in the browser — is
// left alone, which is what the clip id is kept for.
func (a *App) fileSunoClip(ctx context.Context, client toolCaller, t Track, clipID string) (string, error) {
	sunoCaptureMu.Lock()
	already, err := a.store.trackWithSunoClip(clipID)
	sunoCaptureMu.Unlock()
	if err != nil {
		return "", err
	}
	if already != "" {
		return a.fileIDForClip(already, clipID), nil
	}

	link, err := a.sunoDownloadURL(ctx, client, clipID, true)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "aimusicmaker-sunomcp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	name := slugify(t.Name)
	if name == "" {
		name = "take"
	}
	temp := filepath.Join(dir, name+".mp3")
	if err := downloadTo(ctx, link, temp); err != nil {
		return "", err
	}

	sunoCaptureMu.Lock()
	defer sunoCaptureMu.Unlock()
	// Checked again under the lock: the browser may have recorded the same
	// song while this one was downloading.
	if already, err := a.store.trackWithSunoClip(clipID); err == nil && already != "" {
		return a.fileIDForClip(already, clipID), nil
	}
	label := "Made through Suno MCP " + clipID[:min(8, len(clipID))]
	track, err := a.importTrackFile(t.ID, temp, label, clipID)
	if err != nil {
		return "", err
	}
	return a.fileIDForClip(track.ID, clipID), nil
}

func (a *App) fileIDForClip(trackID, clipID string) string {
	files, err := a.store.trackFiles(trackID)
	if err != nil {
		return ""
	}
	for _, f := range files {
		if f.SunoClip == clipID {
			return f.ID
		}
	}
	return ""
}

// sunoDownloadURL asks audio-download for the file. spend says the producer
// approved a download credit for it — in the album dialog, or the import's
// own approval — and only then is a requires_credit answer confirmed; without
// it the answer is errSunoNeedsCredit, and nothing was spent asking.
func (a *App) sunoDownloadURL(ctx context.Context, client toolCaller, clipID string, spend bool) (string, error) {
	confirm := false
	for attempt := 0; attempt < 8; attempt++ {
		args := map[string]any{"id": clipID, "format": "mp3"}
		if confirm {
			args["confirm"] = true
		}
		res, err := client.CallTool(ctx, "audio-download", args)
		if err != nil {
			if sunoRateLimited(err) {
				time.Sleep(5 * time.Second)
				continue
			}
			return "", a.sunoError(err)
		}
		var answer struct {
			Status  string `json:"status"`
			URL     string `json:"url"`
			Message string `json:"message"`
		}
		if err := res.Decode(&answer); err != nil {
			return "", fmt.Errorf("Suno's download answer could not be read: %w", err)
		}
		switch {
		case answer.URL != "":
			return answer.URL, nil
		case answer.Status == "requires_credit" && !confirm:
			if !spend {
				return "", errSunoNeedsCredit
			}
			confirm = true
		case answer.Status == "processing":
			// The tool has already waited about fifty seconds; ask again.
		default:
			msg := answer.Message
			if msg == "" {
				msg = answer.Status
			}
			return "", fmt.Errorf("Suno would not hand over the file: %s", msg)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}
	return "", errors.New("Suno was still preparing the file after several tries — it is in your Suno library")
}

func downloadTo(ctx context.Context, link, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return err
	}
	resp, err := sunoDownloadHTTP.Do(req)
	if err != nil {
		return fmt.Errorf("could not download the song: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading the song answered %s", resp.Status)
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, io.LimitReader(resp.Body, maxTrackFileBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written > maxTrackFileBytes {
		return fmt.Errorf("the song is larger than this app will file (%d MB)", maxTrackFileBytes>>20)
	}
	if written == 0 {
		return errors.New("Suno sent an empty file")
	}
	return nil
}
