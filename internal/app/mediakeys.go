package app

import (
	"log"
	"time"

	"aimusicmaker/internal/platform"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// watchMediaKeys hears the keyboard's media keys (see platform.WatchMediaKeys).
// A variable so tests substitute one: a test that registered the real keys
// would take them from whatever the producer is listening to.
var watchMediaKeys = platform.WatchMediaKeys

// openMediaSession joins the OS media controls (see platform.OpenMediaSession).
// A variable for the same reason as watchMediaKeys.
var openMediaSession = platform.OpenMediaSession

// SetMediaKeys gives the player the media keys and the OS media controls for
// as long as the window is open: the window says true when its player comes
// up and again whenever it is brought back to the front, and false when it
// goes. Each press reaches the window as a "player:media-key" event carrying
// "playpause", "next", "previous" or "stop" from the keyboard, and "play" or
// "pause" too from the OS controls.
//
// Held for the whole time the app is open, not only while something is
// queued (#101 held them only then): the producer asked for AIMusicMaker's
// player to come first while it is open, and a double press (#113) has to be
// able to bring back a window whose queue is empty. Holding a key takes it
// from every other program, so a press with nothing queued does nothing —
// the player ignores it — rather than pausing something else.
//
// The keyboard's keys are system-wide hotkeys and win outright. The OS media
// controls (the media flyout, a headset's buttons) go to one media session,
// and Windows picks the one that played last, so the app's session is
// switched on while something is queued (see ReportNowPlaying) and becomes
// the one those buttons reach when it starts playing.
//
// A key another program holds cannot be taken. The rest are, the error names
// the one missing, and a later call tries for it again — so a key let go by
// the other program is picked up the next time the producer comes back to the
// window. The same error is returned once, not on every try.
func (a *App) SetMediaKeys(active bool) error {
	a.mediaKeysMu.Lock()
	defer a.mediaKeysMu.Unlock()

	if !active {
		if a.releaseMediaKeys != nil {
			a.releaseMediaKeys()
			a.releaseMediaKeys = nil
		}
		a.mediaKeysErr = ""
		if a.mediaSession != nil {
			a.mediaSession.Close()
			a.mediaSession = nil
		}
		a.mediaSessionErr = ""
		return nil
	}

	var err error
	if a.releaseMediaKeys == nil || a.mediaKeysErr != "" {
		if a.releaseMediaKeys != nil {
			a.releaseMediaKeys()
			a.releaseMediaKeys = nil
		}
		release, takeErr := watchMediaKeys(a.mediaKeyPressed)
		a.releaseMediaKeys = release
		msg := ""
		if takeErr != nil {
			msg = takeErr.Error()
		}
		if msg != "" && msg != a.mediaKeysErr {
			err = takeErr
		}
		a.mediaKeysErr = msg
	}

	if a.mediaSession == nil {
		session, openErr := openMediaSession(a.mediaButtonPressed)
		if openErr != nil {
			// Logged rather than shown: the keyboard's keys work without it,
			// and there is nothing in the window the producer could do.
			if openErr.Error() != a.mediaSessionErr {
				log.Printf("aimusicmaker: joining the OS media controls: %v", openErr)
			}
			a.mediaSessionErr = openErr.Error()
		} else {
			a.mediaSession = session
			a.mediaSessionErr = ""
			// The player may have reported before the session was open.
			session.Update(a.mediaInfo())
		}
	}
	return err
}

// Two Play/Pause presses at most doublePressGap apart are one double press
// (#113), which raises or puts away the window. Shorter than a double click's
// usual half second, so the pair has to be meant: a producer pausing and then
// changing their mind is slower than this, and still gets an ordinary pause
// and play.
const doublePressGap = 300 * time.Millisecond

// A press of the same key within keyChatter of the last is that press arriving
// twice — a worn switch, a headset that sends each button twice — not a second
// press, which no finger makes that fast. It is dropped.
const keyChatter = 40 * time.Millisecond

// mediaKeyNow, emitMediaKey and toggleWindowFromKey are variables so tests can
// drive the clock and see what the window was sent and asked for without a
// window to ask.
var (
	mediaKeyNow                      = time.Now
	emitMediaKey                     = func(a *App, key platform.MediaKey) { a.emit("player:media-key", string(key)) }
	toggleWindowFromKey func(a *App) = (*App).toggleWindow
)

// mediaKeyPressed passes each of the keyboard's presses to the player, and a
// second Play/Pause within doublePressGap of the first also raises or puts
// away the window (#113).
//
// The second press still reaches the player rather than being swallowed: the
// pair then toggles playback twice and leaves it where it was, which is what a
// producer reaching for the window expects. Holding the first press back to
// see whether a second follows would put that wait on every ordinary pause.
// A third quick press starts a new pair rather than toggling the window back,
// and any other key in between breaks a pair.
func (a *App) mediaKeyPressed(key platform.MediaKey) {
	now := mediaKeyNow()
	a.mediaPressMu.Lock()
	if key == a.lastMediaKey && !a.lastMediaKeyAt.IsZero() && now.Sub(a.lastMediaKeyAt) < keyChatter {
		a.mediaPressMu.Unlock()
		return
	}
	a.lastMediaKey, a.lastMediaKeyAt = key, now
	double := false
	if key == platform.MediaPlayPause {
		double = !a.lastPlayPause.IsZero() && now.Sub(a.lastPlayPause) <= doublePressGap
		if double {
			a.lastPlayPause = time.Time{}
		} else {
			a.lastPlayPause = now
		}
	} else {
		a.lastPlayPause = time.Time{}
	}
	a.mediaPressMu.Unlock()

	emitMediaKey(a, key)
	if double {
		toggleWindowFromKey(a)
	}
}

// mediaButtonPressed passes a press of the OS media controls to the player.
// Those say Play or Pause outright, and are not counted towards a double
// press: that is the keyboard key's.
func (a *App) mediaButtonPressed(key platform.MediaKey) {
	emitMediaKey(a, key)
}

// mediaInfo is the player's last report, as the OS media controls show it.
func (a *App) mediaInfo() platform.MediaInfo {
	a.nowPlaying.mu.Lock()
	r := a.nowPlaying.report
	a.nowPlaying.mu.Unlock()
	info := platform.MediaInfo{Title: r.Title, Artist: r.ArtistName, Album: r.AlbumName}
	switch r.State {
	case nowPlayingPlaying:
		info.State = platform.MediaPlaying
	case nowPlayingPaused:
		info.State = platform.MediaPaused
	default:
		info.State = platform.MediaStopped
	}
	return info
}

// updateMediaSession shows the player's last report in the OS media controls.
func (a *App) updateMediaSession() {
	a.mediaKeysMu.Lock()
	session := a.mediaSession
	a.mediaKeysMu.Unlock()
	if session != nil {
		session.Update(a.mediaInfo())
	}
}

// The window calls toggleWindow makes, as variables so a test can see which
// it chose without a window.
var (
	windowIsMinimised = func(a *App) bool { return wruntime.WindowIsMinimised(a.ctx) }
	windowInFront     = platform.InForeground
	minimiseWindow    = func(a *App) { wruntime.WindowMinimise(a.ctx) }
	showWindow        = (*App).ShowWindow
)

// toggleWindow brings the app to the front, or minimises it when it is
// already the window in front.
//
// Minimised, not hidden: a hidden window has no taskbar button, and a window
// put away by mistake should be one click from coming back.
func (a *App) toggleWindow() {
	if a.ctx == nil {
		return
	}
	if !windowIsMinimised(a) && windowInFront() {
		minimiseWindow(a)
		return
	}
	showWindow(a)
}
