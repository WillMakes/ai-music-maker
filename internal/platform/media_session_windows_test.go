//go:build windows

package platform

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestSMTCButtonKeys(t *testing.T) {
	want := map[int32]MediaKey{0: MediaPlay, 1: MediaPause, 2: MediaStop, 6: MediaNext, 7: MediaPrevious}
	for b := int32(0); b < 12; b++ {
		got, ok := smtcButtonKey(b)
		if w, has := want[b]; has != ok || got != w {
			t.Errorf("button %d -> %q %v, want %q %v", b, got, ok, w, has)
		}
	}
}

// TestLiveMediaSession opens a real window and a real session, then asks
// Windows' own session manager — what the media flyout uses — for it: that it
// is listed, shows the title and state given, and that its Pause and Next
// buttons reach the handler. It shows in the media flyout for a few seconds,
// so it runs only when asked: AIMM_LIVE_SMTC=1 go test ./internal/platform
// -run LiveMediaSession.
func TestLiveMediaSession(t *testing.T) {
	if os.Getenv("AIMM_LIVE_SMTC") != "1" {
		t.Skip("set AIMM_LIVE_SMTC=1 to put a test session in the real OS media controls")
	}
	closeWindow := openTestWindow(t)
	defer closeWindow()

	var mu sync.Mutex
	var pressed []MediaKey
	s, err := OpenMediaSession(func(k MediaKey) {
		mu.Lock()
		pressed = append(pressed, k)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Update(MediaInfo{State: MediaPlaying, Title: "AIMM live check", Artist: "Test Artist"})
	time.Sleep(500 * time.Millisecond)

	out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", sessionProbe).CombinedOutput()
	text := string(out)
	t.Log(text)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	for _, line := range []string{"TITLE=AIMM live check", "ARTIST=Test Artist", "STATUS=Playing", "PAUSE=True", "NEXT=True"} {
		if !strings.Contains(text, line) {
			t.Errorf("probe did not say %q", line)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(pressed)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	got := append([]MediaKey(nil), pressed...)
	mu.Unlock()
	if len(got) != 2 || got[0] != MediaPause || got[1] != MediaNext {
		t.Fatalf("handler got %v, want [pause next]", got)
	}

	// Nothing queued: switched off, so the flyout's buttons go elsewhere.
	s.Update(MediaInfo{State: MediaStopped})
	s.Close()
	s.Close()                                // twice is fine
	s.Update(MediaInfo{State: MediaPlaying}) // after Close: nothing
}

// sessionProbe finds this test's session in Windows' session manager, reads
// it and presses Pause then Next on it. Windows PowerShell 5.1, which can
// call WinRT; PowerShell 7 cannot.
const sessionProbe = `
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Runtime.WindowsRuntime
$asTask = ([System.WindowsRuntimeSystemExtensions].GetMethods() | ? { $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation` + "`" + `1' })[0]
function Await($op, $type) { $t = $asTask.MakeGenericMethod($type).Invoke($null, @($op)); $t.Wait(-1) | Out-Null; $t.Result }
$null = [Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager,Windows.Media.Control,ContentType=WindowsRuntime]
$mgr = Await ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager]::RequestAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager])
$s = $mgr.GetSessions() | ? { $_.SourceAppUserModelId -like '*platform.test*' } | select -First 1
if (-not $s) { 'NOSESSION'; $mgr.GetSessions() | % { 'SESSION=' + $_.SourceAppUserModelId }; exit 0 }
'APP=' + $s.SourceAppUserModelId
$p = Await ($s.TryGetMediaPropertiesAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionMediaProperties])
'TITLE=' + $p.Title
'ARTIST=' + $p.Artist
'STATUS=' + $s.GetPlaybackInfo().PlaybackStatus
'PAUSE=' + (Await ($s.TryPauseAsync()) ([bool]))
'NEXT=' + (Await ($s.TrySkipNextAsync()) ([bool]))
`

// openTestWindow makes a visible top-level window on a thread of its own,
// pumping its messages until the returned func closes it.
func openTestWindow(t *testing.T) func() {
	t.Helper()
	ready := make(chan uintptr)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		class, _ := windows.UTF16PtrFromString("STATIC")
		title, _ := windows.UTF16PtrFromString("AIMM media session test")
		const wsOverlappedWindow, wsVisible = 0x00CF0000, 0x10000000
		hwnd, _, _ := user32.NewProc("CreateWindowExW").Call(0,
			uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
			wsOverlappedWindow|wsVisible, 100, 100, 300, 120, 0, 0, 0, 0)
		ready <- hwnd
		if hwnd == 0 {
			return
		}
		var m winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			user32.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&m)))
			user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
		}
		user32.NewProc("DestroyWindow").Call(hwnd)
	}()
	hwnd := <-ready
	if hwnd == 0 {
		t.Fatal("could not make a test window")
	}
	// GetWindowThreadProcessId answers the window's thread.
	tid, _, _ := procGetWindowThreadProcessId.Call(hwnd, 0)
	return func() { procPostThreadMessageW.Call(tid, wmQuit, 0, 0) }
}
