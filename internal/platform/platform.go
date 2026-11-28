// Package platform holds the few things AIMusicMaker does differently on each
// operating system: running a console program without a window, finding a
// command installed after this process started, showing a file in the file
// manager, hearing the keyboard's media keys, and telling whether the app is
// the window in front. Each has a Windows file and a file for everything else.
package platform

// MediaKey is one of the keyboard's media keys. The values are what the
// player receives in its event, so they are words rather than key codes.
type MediaKey string

const (
	MediaPlayPause MediaKey = "playpause"
	MediaNext      MediaKey = "next"
	MediaPrevious  MediaKey = "previous"
	MediaStop      MediaKey = "stop"
	// Play and Pause come from the OS media controls (the Windows media
	// flyout, a headset routed through it), which say which one they mean
	// rather than toggling. The keyboard only ever sends MediaPlayPause.
	MediaPlay  MediaKey = "play"
	MediaPause MediaKey = "pause"
)

// MediaState is what the OS media controls are told the player is doing.
type MediaState int

const (
	// MediaStopped: nothing queued. The OS controls are switched off, so the
	// media flyout's buttons go to whatever else is playing.
	MediaStopped MediaState = iota
	MediaPlaying
	MediaPaused
)

// MediaInfo is what the OS media controls show.
type MediaInfo struct {
	State  MediaState
	Title  string
	Artist string
	Album  string
}

// MediaSession is this app's entry in the OS media controls (see
// OpenMediaSession). Update and Close are safe from any goroutine; Close is
// safe to call more than once.
type MediaSession interface {
	Update(MediaInfo)
	Close()
}
