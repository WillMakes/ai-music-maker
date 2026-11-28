//go:build !windows

package platform

import "errors"

// OpenMediaSession has no hookup off Windows yet (MPNowPlayingInfoCenter on
// macOS, MPRIS on Linux); see WatchMediaKeys.
func OpenMediaSession(on func(MediaKey)) (MediaSession, error) {
	return nil, errors.New("the OS media controls are only joined on Windows")
}
