package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"aimusicmaker/internal/platform"
)

// stubMediaKeys swaps the OS watcher for one that records what it was asked
// to do, so no test ever registers the producer's real media keys. *startErr
// is what each registration answers, and can be changed between calls. It
// returns a function that presses a key, as the OS would.
func stubMediaKeys(t *testing.T, startErr *error) (starts, stops *int, press func(platform.MediaKey)) {
	t.Helper()
	starts, stops = new(int), new(int)
	var handler func(platform.MediaKey)
	original := watchMediaKeys
	watchMediaKeys = func(on func(platform.MediaKey)) (func(), error) {
		*starts++
		handler = on
		var err error
		if startErr != nil {
			err = *startErr
		}
		return func() { *stops++ }, err
	}
	t.Cleanup(func() { watchMediaKeys = original })
	return starts, stops, func(k platform.MediaKey) { handler(k) }
}

// fakeSession stands in for the OS media controls.
type fakeSession struct {
	mu      sync.Mutex
	updates []platform.MediaInfo
	closed  int
	press   func(platform.MediaKey)
}

func (s *fakeSession) Update(info platform.MediaInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates = append(s.updates, info)
}

func (s *fakeSession) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed++
}

func (s *fakeSession) last() platform.MediaInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.updates) == 0 {
		return platform.MediaInfo{State: -1}
	}
	return s.updates[len(s.updates)-1]
}

// stubMediaSession swaps the OS media controls for fakes, one per opening.
// *openErr, when set, is what an opening answers.
func stubMediaSession(t *testing.T, openErr *error) (opened *[]*fakeSession) {
	t.Helper()
	opened = new([]*fakeSession)
	original := openMediaSession
	openMediaSession = func(on func(platform.MediaKey)) (platform.MediaSession, error) {
		if openErr != nil && *openErr != nil {
			return nil, *openErr
		}
		s := &fakeSession{press: on}
		*opened = append(*opened, s)
		return s, nil
	}
	t.Cleanup(func() { openMediaSession = original })
	return opened
}

// recordEmits catches what the window would be sent.
func recordEmits(t *testing.T) *[]platform.MediaKey {
	t.Helper()
	sent := new([]platform.MediaKey)
	original := emitMediaKey
	emitMediaKey = func(_ *App, key platform.MediaKey) { *sent = append(*sent, key) }
	t.Cleanup(func() { emitMediaKey = original })
	return sent
}

// TestMediaKeysHeldWhileOpen: the window takes the keys and joins the OS
// media controls when its player comes up, whatever is queued, and lets both
// go when it closes. The #101 version held the keys only while something was
// queued, so with an empty queue the keyboard's and the media flyout's Play
// went to whatever else was open — and a double press could not bring the
// window back.
func TestMediaKeysHeldWhileOpen(t *testing.T) {
	a := newTestApp(t)
	starts, stops, press := stubMediaKeys(t, nil)
	sessions := stubMediaSession(t, nil)
	recordEmits(t)

	if err := a.SetMediaKeys(true); err != nil {
		t.Fatal(err)
	}
	// The window says so again each time it comes to the front; nothing is
	// taken twice.
	if err := a.SetMediaKeys(true); err != nil {
		t.Fatal(err)
	}
	if *starts != 1 || len(*sessions) != 1 {
		t.Fatalf("keys registered %d times, sessions opened %d times; want once each", *starts, len(*sessions))
	}
	// Nothing reported yet: the session is told nothing is playing, which
	// switches the OS controls off rather than showing an empty entry.
	if got := (*sessions)[0].last(); got.State != platform.MediaStopped {
		t.Fatalf("new session state = %v, want stopped", got.State)
	}

	// A press with no window behind it must not panic on the missing context.
	press(platform.MediaPlayPause)

	if err := a.SetMediaKeys(false); err != nil {
		t.Fatal(err)
	}
	if err := a.SetMediaKeys(false); err != nil {
		t.Fatal(err)
	}
	if *stops != 1 || (*sessions)[0].closed != 1 {
		t.Fatalf("released %d times, session closed %d times; want once each", *stops, (*sessions)[0].closed)
	}

	// A window opened again takes both back.
	if err := a.SetMediaKeys(true); err != nil {
		t.Fatal(err)
	}
	if *starts != 2 || len(*sessions) != 2 {
		t.Fatalf("not taken again: %d registrations, %d sessions", *starts, len(*sessions))
	}

	// Closing the app lets them go even if the window never said so.
	a.shutdown(nil)
	if *stops != 2 || (*sessions)[1].closed != 1 {
		t.Fatalf("shutdown left them held: %d releases, closed %d", *stops, (*sessions)[1].closed)
	}
}

// TestMediaKeysPartlyHeld: another player can already hold one of the keys.
// The ones that registered still work, the producer is told once which key is
// not theirs, and later calls try for it again until it is free.
func TestMediaKeysPartlyHeld(t *testing.T) {
	a := newTestApp(t)
	held := errors.New("another program holds the Play/Pause media key")
	startErr := held
	starts, stops, _ := stubMediaKeys(t, &startErr)
	stubMediaSession(t, nil)

	if err := a.SetMediaKeys(true); !errors.Is(err, held) {
		t.Fatalf("err = %v, want the held-key error", err)
	}
	// Tried again, but the same refusal is not reported on every focus.
	if err := a.SetMediaKeys(true); err != nil {
		t.Fatalf("a second call repeated the error: %v", err)
	}
	if *starts != 2 || *stops != 1 {
		t.Fatalf("starts=%d stops=%d; want the partial hold retried once", *starts, *stops)
	}

	// The other program lets go: the next call gets every key and stops
	// trying.
	startErr = nil
	if err := a.SetMediaKeys(true); err != nil {
		t.Fatal(err)
	}
	if err := a.SetMediaKeys(true); err != nil {
		t.Fatal(err)
	}
	if *starts != 3 {
		t.Fatalf("starts=%d; want no more registrations once all keys are held", *starts)
	}
	a.shutdown(nil)
	if *stops != 3 {
		t.Fatalf("shutdown did not release the keys: %d", *stops)
	}
}

// TestMediaSessionUnavailable: no OS media controls (no window yet, an old
// Windows) leaves the keyboard's keys working and says nothing to the window;
// a later call tries again.
func TestMediaSessionUnavailable(t *testing.T) {
	a := newTestApp(t)
	starts, _, _ := stubMediaKeys(t, nil)
	openErr := errors.New("no window")
	sessions := stubMediaSession(t, &openErr)

	if err := a.SetMediaKeys(true); err != nil {
		t.Fatalf("a missing media session reached the window: %v", err)
	}
	if *starts != 1 || len(*sessions) != 0 {
		t.Fatalf("starts=%d sessions=%d", *starts, len(*sessions))
	}
	openErr = nil
	if err := a.SetMediaKeys(true); err != nil {
		t.Fatal(err)
	}
	if len(*sessions) != 1 {
		t.Fatal("the session was not tried again")
	}
}

// TestMediaSessionFollowsThePlayer: the OS media controls show what the
// player reports, and their buttons reach the player as Play and Pause —
// never counted as the keyboard's double press.
func TestMediaSessionFollowsThePlayer(t *testing.T) {
	a := newTestApp(t)
	stubMediaKeys(t, nil)
	sessions := stubMediaSession(t, nil)
	sent := recordEmits(t)
	toggles := stubToggle(t)

	// Reported before the window took the controls: shown as soon as it does.
	a.ReportNowPlaying(NowPlayingReport{State: "playing", Title: "Neon Rain", ArtistName: "Vela"})
	if err := a.SetMediaKeys(true); err != nil {
		t.Fatal(err)
	}
	s := (*sessions)[0]
	if got := s.last(); got.State != platform.MediaPlaying || got.Title != "Neon Rain" || got.Artist != "Vela" {
		t.Fatalf("session shows %+v", got)
	}
	a.ReportNowPlaying(NowPlayingReport{State: "paused", Title: "Neon Rain", ArtistName: "Vela"})
	if got := s.last(); got.State != platform.MediaPaused {
		t.Fatalf("after a pause the session shows %+v", got)
	}
	a.ReportNowPlaying(NowPlayingReport{State: "stopped"})
	if got := s.last(); got.State != platform.MediaStopped {
		t.Fatalf("after the queue was cleared the session shows %+v", got)
	}

	s.press(platform.MediaPlay)
	s.press(platform.MediaPause)
	s.press(platform.MediaNext)
	s.press(platform.MediaPrevious)
	want := []platform.MediaKey{platform.MediaPlay, platform.MediaPause, platform.MediaNext, platform.MediaPrevious}
	if len(*sent) != len(want) {
		t.Fatalf("sent %v, want %v", *sent, want)
	}
	for i := range want {
		if (*sent)[i] != want[i] {
			t.Fatalf("sent %v, want %v", *sent, want)
		}
	}
	if *toggles != 0 {
		t.Fatal("the OS controls' Play then Pause toggled the window")
	}

	// Closed: a report after has nowhere to go and must not reach it.
	if err := a.SetMediaKeys(false); err != nil {
		t.Fatal(err)
	}
	n := len(s.updates)
	a.ReportNowPlaying(NowPlayingReport{State: "playing", Title: "x"})
	if len(s.updates) != n {
		t.Fatal("a closed session was still updated")
	}
}

func stubToggle(t *testing.T) *int {
	t.Helper()
	toggles := new(int)
	original := toggleWindowFromKey
	toggleWindowFromKey = func(*App) { *toggles++ }
	t.Cleanup(func() { toggleWindowFromKey = original })
	return toggles
}

// keyClock drives mediaKeyPressed's clock; at moves it on by gap and presses.
func keyClock(t *testing.T, press func(platform.MediaKey)) func(gap time.Duration, key platform.MediaKey) {
	t.Helper()
	clock := time.Unix(1_000_000, 0)
	original := mediaKeyNow
	mediaKeyNow = func() time.Time { return clock }
	t.Cleanup(func() { mediaKeyNow = original })
	return func(gap time.Duration, key platform.MediaKey) {
		clock = clock.Add(gap)
		press(key)
	}
}

// TestDoublePlayPauseTogglesTheWindow is #113: two Play/Pause presses close
// together raise the app (or put it away), while every press still reaches
// the player, so the pair leaves playback where it was.
func TestDoublePlayPauseTogglesTheWindow(t *testing.T) {
	a := newTestApp(t)
	_, _, press := stubMediaKeys(t, nil)
	stubMediaSession(t, nil)
	sent := recordEmits(t)
	toggles := stubToggle(t)
	if err := a.SetMediaKeys(true); err != nil {
		t.Fatal(err)
	}
	at := keyClock(t, press)

	at(0, platform.MediaPlayPause)
	if *toggles != 0 {
		t.Fatal("a single press toggled the window")
	}
	at(200*time.Millisecond, platform.MediaPlayPause)
	if *toggles != 1 {
		t.Fatalf("a double press toggled the window %d times, want once", *toggles)
	}
	if len(*sent) != 2 {
		t.Fatalf("the player was sent %d presses, want both", len(*sent))
	}
	// A third quick press opens a new pair; it must not flip the window back.
	at(200*time.Millisecond, platform.MediaPlayPause)
	if *toggles != 1 {
		t.Fatal("a third quick press toggled the window again")
	}

	// Presses further apart are two ordinary pauses.
	at(time.Second, platform.MediaPlayPause)
	at(time.Second, platform.MediaPlayPause)
	if *toggles != 1 {
		t.Fatal("presses a second apart toggled the window")
	}

	// Only Play/Pause counts, and another key breaks a pair.
	at(time.Second, platform.MediaPlayPause)
	at(100*time.Millisecond, platform.MediaNext)
	at(100*time.Millisecond, platform.MediaPlayPause)
	if *toggles != 1 {
		t.Fatal("Play/Pause, Next, Play/Pause toggled the window")
	}
	at(100*time.Millisecond, platform.MediaPlayPause)
	if *toggles != 2 {
		t.Fatalf("toggles = %d after a second double press, want 2", *toggles)
	}
}

// TestDoublePressMustBeQuick: the producer asked for the pair to be a fast,
// deliberate one. At most 300ms apart toggles the window; a pause and a
// change of mind a little slower than that is two ordinary presses.
func TestDoublePressMustBeQuick(t *testing.T) {
	cases := []struct {
		gap    time.Duration
		toggle bool
	}{
		{80 * time.Millisecond, true},
		{150 * time.Millisecond, true},
		{doublePressGap, true},
		{doublePressGap + time.Millisecond, false},
		{350 * time.Millisecond, false},
		// The old 400ms window: no longer a double press.
		{400 * time.Millisecond, false},
		{700 * time.Millisecond, false},
	}
	for _, c := range cases {
		t.Run(c.gap.String(), func(t *testing.T) {
			a := newTestApp(t)
			_, _, press := stubMediaKeys(t, nil)
			stubMediaSession(t, nil)
			sent := recordEmits(t)
			toggles := stubToggle(t)
			if err := a.SetMediaKeys(true); err != nil {
				t.Fatal(err)
			}
			at := keyClock(t, press)
			at(0, platform.MediaPlayPause)
			at(c.gap, platform.MediaPlayPause)
			if got := *toggles == 1; got != c.toggle {
				t.Fatalf("presses %v apart: toggled=%v, want %v", c.gap, got, c.toggle)
			}
			// Either way, both presses are ordinary presses for the player.
			if len(*sent) != 2 {
				t.Fatalf("the player got %d presses, want 2", len(*sent))
			}
		})
	}
}

// TestMediaKeyChatterIsOnePress: one press that arrives twice within a few
// milliseconds is one press — not a pause and a play, and not a double press.
func TestMediaKeyChatterIsOnePress(t *testing.T) {
	a := newTestApp(t)
	_, _, press := stubMediaKeys(t, nil)
	stubMediaSession(t, nil)
	sent := recordEmits(t)
	toggles := stubToggle(t)
	if err := a.SetMediaKeys(true); err != nil {
		t.Fatal(err)
	}
	at := keyClock(t, press)

	at(0, platform.MediaPlayPause)
	at(15*time.Millisecond, platform.MediaPlayPause)
	if len(*sent) != 1 || *toggles != 0 {
		t.Fatalf("a doubled press: sent %d, toggles %d; want 1 and 0", len(*sent), *toggles)
	}
	// A real second press after it still makes the pair.
	at(150*time.Millisecond, platform.MediaPlayPause)
	if len(*sent) != 2 || *toggles != 1 {
		t.Fatalf("sent %d, toggles %d; want 2 and 1", len(*sent), *toggles)
	}
	// Different keys close together are both real.
	at(time.Second, platform.MediaNext)
	at(10*time.Millisecond, platform.MediaPrevious)
	if len(*sent) != 4 {
		t.Fatalf("Next then Previous: sent %d, want 4", len(*sent))
	}
	// Next pressed twice quickly, as a person does to skip two songs, is two.
	at(time.Second, platform.MediaNext)
	at(120*time.Millisecond, platform.MediaNext)
	if len(*sent) != 6 {
		t.Fatalf("Next twice: sent %d, want 6", len(*sent))
	}
}

// TestToggleWindow: a double press raises a window that is behind something
// or minimised, and minimises the one in front.
func TestToggleWindow(t *testing.T) {
	origMin, origFront, origMinimise, origShow := windowIsMinimised, windowInFront, minimiseWindow, showWindow
	t.Cleanup(func() {
		windowIsMinimised, windowInFront, minimiseWindow, showWindow = origMin, origFront, origMinimise, origShow
	})

	cases := []struct {
		name               string
		minimised, inFront bool
		want               string
	}{
		{"in front", false, true, "minimise"},
		{"behind another window", false, false, "show"},
		{"minimised", true, false, "show"},
		// Minimised yet reported in front (a focus that has not moved on yet):
		// raising is the safe answer, never a second minimise.
		{"minimised but focused", true, true, "show"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ""
			windowIsMinimised = func(*App) bool { return c.minimised }
			windowInFront = func() bool { return c.inFront }
			minimiseWindow = func(*App) { got = "minimise" }
			showWindow = func(*App) { got = "show" }
			a := &App{ctx: context.Background()}
			a.toggleWindow()
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}

	// No window (the MCP server, the CLI): nothing is asked of one.
	called := false
	showWindow = func(*App) { called = true }
	minimiseWindow = func(*App) { called = true }
	(&App{}).toggleWindow()
	if called {
		t.Fatal("toggleWindow reached for a window that is not there")
	}
}
