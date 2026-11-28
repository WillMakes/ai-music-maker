package app

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"aimusicmaker/internal/mcpclient"
)

// resetSunoGate puts the process-wide gate back after a test that taught it a
// lower limit, so the tests after it are not slowed by what this one learned.
func resetSunoGate(t *testing.T) {
	t.Cleanup(func() {
		sunoAccountGate.mu.Lock()
		sunoAccountGate.limit = sunoInFlightTracks
		sunoAccountGate.mu.Unlock()
	})
}

func retryAndWait(t *testing.T, app *App, albumID string, trackIDs ...string) SunoAlbumRun {
	t.Helper()
	if _, err := app.RetrySunoAlbumTracks(albumID, trackIDs); err != nil {
		t.Fatal(err)
	}
	return waitForRun(t, app, albumID)
}

func sameArgs(t *testing.T, a, b map[string]any) bool {
	t.Helper()
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// The producer's report: concurrency_limit_exceeded. The run stops sending at
// the refusal — no loop, no carrying on with the next track — marks what was
// not made as waiting, and a retry later sends exactly the refused call again.
func TestSunoRunStopsAtAFullAccountAndRetriesUnderTheSameKey(t *testing.T) {
	resetSunoGate(t)
	app := newTestApp(t)
	suno := newFakeSuno(t)
	suno.full, suno.fullAfter = true, 1
	withFakeSuno(t, suno)
	album, tracks := sunoAlbum(t, app, "Static", "Dial Tone", "Hold Music")

	if _, err := app.StartSunoAlbumRun(album.ID, SunoRunOptions{}); err != nil {
		t.Fatal(err)
	}
	run := waitForRun(t, app, album.ID)
	if n := suno.count("audio-create"); n != 2 {
		t.Fatalf("audio-create called %d times, want the first made, the second refused once, and nothing after", n)
	}
	if run.State != sunoRunWaiting || !strings.Contains(run.Error, "2 of 3 tracks were not sent") ||
		!strings.Contains(run.Error, "Retry") {
		t.Errorf("run = %s %q, want it waiting with the producer told to retry", run.State, run.Error)
	}
	if tr := run.Tracks[0]; tr.State != sunoTrackInLibrary {
		t.Errorf("first track = %+v, want it made", tr)
	}
	refused, held := run.Tracks[1], run.Tracks[2]
	if refused.State != sunoTrackWaiting || refused.Recovery != sunoRecoverRetry || refused.Error != sunoRefusedText {
		t.Errorf("refused track = %+v", refused)
	}
	if held.State != sunoTrackWaiting || held.Recovery != sunoRecoverRetry || held.Error != sunoNotSentText {
		t.Errorf("held-back track = %+v, want it marked not sent", held)
	}
	if suno.credits != 80 {
		t.Errorf("credits = %d, want only the made track paid for", suno.credits)
	}

	// The account has room again. The producer edits the refused track's
	// lyrics meanwhile; the retry is still the call Suno refused, under its
	// key, so nothing under that key can differ (Suno answers that with 409).
	if _, err := app.SaveTrack(func() Track { t2, _ := app.GetTrack(tracks[1].ID); t2.Lyrics = "edited"; return t2 }()); err != nil {
		t.Fatal(err)
	}
	suno.mu.Lock()
	suno.full = false
	refusedCall := suno.refused[0]
	suno.mu.Unlock()
	run = retryAndWait(t, app, album.ID)
	if run.State != "done" || run.Error != "" {
		t.Fatalf("retry = %s %q", run.State, run.Error)
	}
	if len(suno.created) != 3 {
		t.Fatalf("%d creations, want the made track not made again", len(suno.created))
	}
	if !sameArgs(t, suno.created[1], refusedCall) {
		t.Errorf("retry sent %v, want the refused call %v again", suno.created[1], refusedCall)
	}
	for i, track := range tracks {
		if got := suno.created[i]["idempotency_key"]; got != run.ID+":"+track.ID {
			t.Errorf("creation %d key = %v, want the run's key for the track", i+1, got)
		}
	}
	for _, tr := range run.Tracks {
		if tr.State != sunoTrackInLibrary || tr.Recovery != "" {
			t.Errorf("after retry: %+v", tr)
		}
	}
}

// A full account is not a rate limit: one call, no timer, no retry loop.
func TestSunoFullAccountIsNotRetriedLikeARateLimit(t *testing.T) {
	full := &mcpclient.ToolError{Tool: "audio-create",
		Text: `429 {"error":"too many songs in progress on your suno.com account, please retry later","code":"concurrency_limit_exceeded"}`}
	if sunoRateLimited(full) {
		t.Error("a full account was taken for a rate limit")
	}
	app := newTestApp(t)
	if err := app.sunoError(full); !errors.Is(err, errSunoAccountBusy) {
		t.Errorf("sunoError = %v, want the account-busy refusal", err)
	}
	if !sunoRateLimited(&mcpclient.ToolError{Tool: "audio-create", Text: `429 {"code":"rate_limited"}`}) {
		t.Error("an ordinary rate limit is no longer waited out")
	}
}

// Songs Suno named whose waiting failed are read back, never made again —
// not by Retry, and not by a new run that names the track.
func TestSunoRetryResumesKnownClipsWithoutCreating(t *testing.T) {
	resetSunoGate(t)
	app := newTestApp(t)
	suno := newFakeSuno(t)
	suno.waitFail = 1
	withFakeSuno(t, suno)
	album, tracks := sunoAlbum(t, app, "Static")

	if _, err := app.StartSunoAlbumRun(album.ID, SunoRunOptions{Download: true}); err != nil {
		t.Fatal(err)
	}
	run := waitForRun(t, app, album.ID)
	tr := run.Tracks[0]
	if tr.State != sunoTrackFailed || tr.Recovery != sunoRecoverResume || len(tr.Clips) != 2 {
		t.Fatalf("track = %+v, want it failed with its clips known and a resume", tr)
	}
	if _, err := app.StartSunoAlbumRun(album.ID, SunoRunOptions{TrackIDs: []string{tracks[0].ID}, Download: true}); err == nil ||
		!strings.Contains(err.Error(), "Check again") {
		t.Errorf("a new run for a track with songs in Suno: %v, want it pointed at Check again", err)
	}

	run = retryAndWait(t, app, album.ID)
	if n := suno.count("audio-create"); n != 1 {
		t.Errorf("audio-create called %d times, want the known clips read rather than made again", n)
	}
	if tr := run.Tracks[0]; tr.State != sunoTrackFiled || tr.Clips[0].FileID == "" {
		t.Errorf("after resume: %+v", tr)
	}
	if got, _ := app.GetTrack(tracks[0].ID); len(got.Files) != 2 {
		t.Errorf("%d takes, want the pair filed once", len(got.Files))
	}
	// A second Check again finds nothing to do: the takes are filed by clip.
	if _, err := app.RetrySunoAlbumTracks(album.ID, nil); err == nil {
		t.Error("a finished track was retried")
	}
}

// An answer that names no songs may still have made them. Recover replays the
// same key and arguments — the producer's edit since does not leak in — and
// gets back the songs that one call made, paid for once.
func TestSunoRecoverReplaysAnUnreadAnswer(t *testing.T) {
	resetSunoGate(t)
	app := newTestApp(t)
	suno := newFakeSuno(t)
	suno.garble = 1
	withFakeSuno(t, suno)
	album, tracks := sunoAlbum(t, app, "Static")

	if _, err := app.StartSunoAlbumRun(album.ID, SunoRunOptions{}); err != nil {
		t.Fatal(err)
	}
	run := waitForRun(t, app, album.ID)
	if tr := run.Tracks[0]; tr.State != sunoTrackFailed || tr.Recovery != sunoRecoverReplay {
		t.Fatalf("track = %+v, want a replay", tr)
	}
	if _, err := app.StartSunoAlbumRun(album.ID, SunoRunOptions{TrackIDs: []string{tracks[0].ID}}); err == nil {
		t.Error("a new run (new key) was allowed for a call that may have made songs")
	}
	edited, _ := app.GetTrack(tracks[0].ID)
	edited.Lyrics = "edited after the lost answer"
	if _, err := app.SaveTrack(edited); err != nil {
		t.Fatal(err)
	}

	run = retryAndWait(t, app, album.ID, tracks[0].ID)
	if tr := run.Tracks[0]; tr.State != sunoTrackInLibrary || len(tr.Clips) != 2 {
		t.Fatalf("after recover: %+v (run %s %q)", tr, run.State, run.Error)
	}
	if len(suno.created) != 1 || suno.credits != 80 {
		t.Errorf("%d creations, %d credits left; want the one call's songs, paid once", len(suno.created), suno.credits)
	}
	if n := suno.count("audio-create"); n != 2 {
		t.Errorf("audio-create called %d times, want the call and its replay", n)
	}
}

// Both songs failing in Suno is reported with its reason and nothing to press
// that would make another pair.
func TestSunoFailedPairOffersNoRemake(t *testing.T) {
	resetSunoGate(t)
	app := newTestApp(t)
	suno := newFakeSuno(t)
	suno.failClips = []string{"00000001-0000-4000-8000-000000000000", "00000002-0000-4000-8000-000000000000"}
	withFakeSuno(t, suno)
	album, tracks := sunoAlbum(t, app, "Static")

	if _, err := app.StartSunoAlbumRun(album.ID, SunoRunOptions{}); err != nil {
		t.Fatal(err)
	}
	run := waitForRun(t, app, album.ID)
	tr := run.Tracks[0]
	if tr.State != sunoTrackFailed || tr.Recovery != "" ||
		!strings.Contains(tr.Error, "content policy") || !strings.Contains(tr.Error, "new run") {
		t.Fatalf("track = %+v, want Suno's reason, the way on, and no recovery", tr)
	}
	if _, err := app.RetrySunoAlbumTracks(album.ID, nil); err == nil {
		t.Error("Retry all made a failed pair again")
	}
	if _, err := app.RetrySunoAlbumTracks(album.ID, []string{tracks[0].ID}); err == nil {
		t.Error("a press on the track made a failed pair again")
	}
	if n := suno.count("audio-create"); n != 1 {
		t.Errorf("audio-create called %d times", n)
	}
}

// Presses that race — a double click, the window and an agent — send a track
// once.
func TestSunoRetryPressesThatRaceSendOnce(t *testing.T) {
	resetSunoGate(t)
	app := newTestApp(t)
	suno := newFakeSuno(t)
	suno.full = true
	withFakeSuno(t, suno)
	album, _ := sunoAlbum(t, app, "Static")
	if _, err := app.StartSunoAlbumRun(album.ID, SunoRunOptions{}); err != nil {
		t.Fatal(err)
	}
	if run := waitForRun(t, app, album.ID); run.Tracks[0].State != sunoTrackWaiting {
		t.Fatalf("track = %+v", run.Tracks[0])
	}
	suno.mu.Lock()
	suno.full = false
	suno.mu.Unlock()

	var wg sync.WaitGroup
	var mu sync.Mutex
	started := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := app.RetrySunoAlbumTracks(album.ID, nil); err == nil {
				mu.Lock()
				started++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	run := waitForRun(t, app, album.ID)
	if started != 1 {
		t.Errorf("%d retries started, want one", started)
	}
	if len(suno.created) != 1 || run.Tracks[0].State != sunoTrackInLibrary {
		t.Errorf("%d creations, track %+v", len(suno.created), run.Tracks[0])
	}
	// Not even a replay under the same key: the refusal and one send.
	if n := suno.count("audio-create"); n != 2 {
		t.Errorf("audio-create called %d times", n)
	}
}

// The per-track guard holds across runs and albums, all or none.
func TestSunoTrackClaimIsExclusive(t *testing.T) {
	a := []sunoJob{{track: Track{ID: "trk_a", Name: "A"}}, {track: Track{ID: "trk_b", Name: "B"}}}
	b := []sunoJob{{track: Track{ID: "trk_c", Name: "C"}}, {track: Track{ID: "trk_b", Name: "B"}}}
	sunoRunsMu.Lock()
	if err := claimSunoTracks(a); err != nil {
		sunoRunsMu.Unlock()
		t.Fatal(err)
	}
	err := claimSunoTracks(b)
	cClaimed := sunoTracksInFlight["trk_c"]
	sunoRunsMu.Unlock()
	if err == nil || !strings.Contains(err.Error(), `"B"`) {
		t.Errorf("err = %v, want B named as in flight", err)
	}
	if cClaimed {
		t.Error("a refused claim held on to part of its tracks")
	}
	releaseSunoTracks(a)
	sunoRunsMu.Lock()
	err = claimSunoTracks(b)
	sunoRunsMu.Unlock()
	if err != nil {
		t.Errorf("after release: %v", err)
	}
	releaseSunoTracks(b)
}
