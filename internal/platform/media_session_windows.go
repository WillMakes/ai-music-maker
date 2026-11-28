//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OpenMediaSession puts this app in Windows' own media controls — the media
// flyout beside the volume, the lock screen, a headset's buttons routed
// through the system — through SystemMediaTransportControls, and calls on for
// each button pressed there.
//
// The keyboard's keys are heard by WatchMediaKeys, which takes them before
// Windows sees them. The flyout's buttons never pass through a hotkey: Windows
// sends them to a media session, and until now this app had none — its sound
// is made by this process (#125), not by the webview, so the webview's Media
// Session never appeared either. With no session of its own, the flyout's
// Play button went to the browser or whatever else had played last.
//
// The session belongs to the app's main window, so it is opened once the
// window is up and lasts until Close; Windows drops it with the window anyway.
// It starts switched off, until Update says something is queued.
func OpenMediaSession(on func(MediaKey)) (MediaSession, error) {
	hwnd := mainWindow()
	if hwnd == 0 {
		return nil, errors.New("the media controls need the app's window, and it is not open")
	}
	s := &smtcSession{work: make(chan func()), done: make(chan struct{})}
	ready := make(chan error, 1)
	go s.run(hwnd, on, ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return s, nil
}

// smtcSession makes every call on one OS thread in the COM multithreaded
// apartment, the one the controls were fetched on.
type smtcSession struct {
	work chan func()
	done chan struct{}

	// mu guards closed, so an Update racing Close never sends on a closed
	// channel.
	mu     sync.Mutex
	closed bool

	// smtc is written on the session's thread before OpenMediaSession
	// returns, and read only by jobs on that thread.
	smtc unsafe.Pointer
}

func (s *smtcSession) run(hwnd uintptr, on func(MediaKey), ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(s.done)

	// S_FALSE (already initialised) and RPC_E_CHANGED_MODE (this thread was
	// set up otherwise) both leave the thread able to make the calls.
	if hr, _, _ := procRoInitialize.Call(1 /* RO_INIT_MULTITHREADED */); int32(hr) < 0 && uint32(hr) != 0x80010106 {
		ready <- hresultErr("RoInitialize", hr)
		return
	}
	smtc, err := smtcForWindow(hwnd)
	if err != nil {
		ready <- err
		return
	}
	defer comRelease(smtc)
	s.smtc = smtc

	handler := newButtonHandler(on)
	var token int64
	if hr := comCall(smtc, smtcAddButtonPressed, uintptr(unsafe.Pointer(handler)), uintptr(unsafe.Pointer(&token))); int32(hr) < 0 {
		ready <- hresultErr("listening to the media buttons", hr)
		return
	}
	for _, idx := range []int{smtcPutIsPlayEnabled, smtcPutIsPauseEnabled, smtcPutIsStopEnabled, smtcPutIsNextEnabled, smtcPutIsPreviousEnabled} {
		comCall(smtc, idx, 1)
	}
	comCall(smtc, smtcPutIsEnabled, 0)
	ready <- nil

	for job := range s.work {
		job()
	}

	comCall(smtc, smtcPutPlaybackStatus, 0 /* Closed */)
	comCall(smtc, smtcPutIsEnabled, 0)
	comCall(smtc, smtcRemoveButtonPressed, uintptr(token))
}

// Update shows what is playing, or switches the controls off when nothing is
// queued. A call after Close does nothing.
func (s *smtcSession) Update(info MediaInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	done := make(chan struct{})
	s.work <- func() {
		defer close(done)
		smtcUpdate(s.smtc, info)
	}
	<-done
}

// Close switches the controls off and lets the session go.
func (s *smtcSession) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	close(s.work)
	<-s.done
}

func smtcForWindow(hwnd uintptr) (unsafe.Pointer, error) {
	class, err := newHString("Windows.Media.SystemMediaTransportControls")
	if err != nil {
		return nil, err
	}
	defer deleteHString(class)

	var interop unsafe.Pointer
	if hr, _, _ := procRoGetActivationFactory.Call(class, uintptr(unsafe.Pointer(&iidSMTCInterop)), uintptr(unsafe.Pointer(&interop))); int32(hr) < 0 {
		return nil, hresultErr("the media controls' factory", hr)
	}
	defer comRelease(interop)

	var smtc unsafe.Pointer
	if hr := comCall(interop, 6 /* GetForWindow */, hwnd, uintptr(unsafe.Pointer(&iidSMTC)), uintptr(unsafe.Pointer(&smtc))); int32(hr) < 0 || smtc == nil {
		return nil, hresultErr("the media controls for this window", hr)
	}
	return smtc, nil
}

func smtcUpdate(smtc unsafe.Pointer, info MediaInfo) {
	if info.State == MediaStopped {
		comCall(smtc, smtcPutPlaybackStatus, 2 /* Stopped */)
		comCall(smtc, smtcPutIsEnabled, 0)
		return
	}
	status := uintptr(4) // Paused
	if info.State == MediaPlaying {
		status = 3 // Playing
	}
	comCall(smtc, smtcPutIsEnabled, 1)
	comCall(smtc, smtcPutPlaybackStatus, status)

	var updater unsafe.Pointer
	if hr := comCall(smtc, smtcGetDisplayUpdater, uintptr(unsafe.Pointer(&updater))); int32(hr) < 0 || updater == nil {
		return
	}
	defer comRelease(updater)
	comCall(updater, updaterPutType, 1 /* Music */)
	var music unsafe.Pointer
	if hr := comCall(updater, updaterGetMusicProperties, uintptr(unsafe.Pointer(&music))); int32(hr) >= 0 && music != nil {
		putHString(music, musicPutTitle, info.Title)
		putHString(music, musicPutArtist, info.Artist)
		putHString(music, musicPutAlbumArtist, info.Artist)
		comRelease(music)
	}
	comCall(updater, updaterUpdate)
}

func putHString(obj unsafe.Pointer, idx int, s string) {
	h, err := newHString(s)
	if err != nil {
		return
	}
	defer deleteHString(h)
	comCall(obj, idx, h)
}

// The vtable slots used, counted after IUnknown's three and IInspectable's
// three. ISystemMediaTransportControls:
const (
	smtcPutPlaybackStatus    = 7
	smtcGetDisplayUpdater    = 8
	smtcPutIsEnabled         = 11
	smtcPutIsPlayEnabled     = 13
	smtcPutIsStopEnabled     = 15
	smtcPutIsPauseEnabled    = 17
	smtcPutIsPreviousEnabled = 25
	smtcPutIsNextEnabled     = 27
	smtcAddButtonPressed     = 32
	smtcRemoveButtonPressed  = 33
)

// ISystemMediaTransportControlsDisplayUpdater and IMusicDisplayProperties:
const (
	updaterPutType            = 7
	updaterGetMusicProperties = 12
	updaterUpdate             = 17

	musicPutTitle       = 7
	musicPutAlbumArtist = 9
	musicPutArtist      = 11
)

var (
	iidSMTCInterop = mustGUID("{ddb0472d-c911-4a1f-86d9-dc3d71a95f5a}") // ISystemMediaTransportControlsInterop
	iidSMTC        = mustGUID("{99fa3ff4-1742-42a6-902e-087d41f965ec}") // ISystemMediaTransportControls
	// TypedEventHandler<SystemMediaTransportControls, SystemMediaTransportControlsButtonPressedEventArgs>
	iidButtonHandler = mustGUID("{0557e996-7b23-5bae-aa81-ea0d671143a4}")
	iidUnknown       = mustGUID("{00000000-0000-0000-c000-000000000046}")
	iidAgile         = mustGUID("{94ea2b94-e9cc-49e0-c0ff-ee64ca8f5b90}")
)

func mustGUID(s string) windows.GUID {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic(err)
	}
	return g
}

// smtcButtonKey maps a SystemMediaTransportControlsButton to the player's word.
func smtcButtonKey(button int32) (MediaKey, bool) {
	switch button {
	case 0:
		return MediaPlay, true
	case 1:
		return MediaPause, true
	case 2:
		return MediaStop, true
	case 6:
		return MediaNext, true
	case 7:
		return MediaPrevious, true
	}
	return "", false
}

// buttonHandler is a COM object, made in Go, that Windows calls when one of
// its media buttons is pressed. Windows holds a pointer to it that the garbage
// collector cannot see, so each one made is kept in liveHandlers for the life
// of the process — one per opening of the window's player, a few bytes each.
type buttonHandler struct {
	vtbl *buttonHandlerVtbl
	refs int32
	on   func(MediaKey)
}

type buttonHandlerVtbl struct {
	queryInterface, addRef, release, invoke uintptr
}

var (
	handlersMu   sync.Mutex
	liveHandlers []*buttonHandler
	// One vtable for every handler: syscall.NewCallback's are never freed.
	handlerVtbl     *buttonHandlerVtbl
	handlerVtblOnce sync.Once
)

func newButtonHandler(on func(MediaKey)) *buttonHandler {
	handlerVtblOnce.Do(func() {
		handlerVtbl = &buttonHandlerVtbl{
			queryInterface: syscall.NewCallback(handlerQueryInterface),
			addRef:         syscall.NewCallback(handlerAddRef),
			release:        syscall.NewCallback(handlerRelease),
			invoke:         syscall.NewCallback(handlerInvoke),
		}
	})
	h := &buttonHandler{vtbl: handlerVtbl, refs: 1, on: on}
	handlersMu.Lock()
	liveHandlers = append(liveHandlers, h)
	handlersMu.Unlock()
	return h
}

func handlerQueryInterface(h *buttonHandler, iid *windows.GUID, out *unsafe.Pointer) uintptr {
	if out == nil || iid == nil {
		return 0x80004003 // E_POINTER
	}
	switch *iid {
	case iidButtonHandler, iidUnknown, iidAgile:
		*out = unsafe.Pointer(h)
		handlerAddRef(h)
		return 0
	}
	*out = nil
	return 0x80004002 // E_NOINTERFACE
}

func handlerAddRef(h *buttonHandler) uintptr {
	handlersMu.Lock()
	defer handlersMu.Unlock()
	h.refs++
	return uintptr(h.refs)
}

func handlerRelease(h *buttonHandler) uintptr {
	handlersMu.Lock()
	defer handlersMu.Unlock()
	if h.refs > 0 {
		h.refs--
	}
	return uintptr(h.refs)
}

func handlerInvoke(h *buttonHandler, _ unsafe.Pointer, args unsafe.Pointer) uintptr {
	if args == nil {
		return 0
	}
	var button int32
	if hr := comCall(args, 6 /* get_Button */, uintptr(unsafe.Pointer(&button))); int32(hr) < 0 {
		return 0
	}
	if key, ok := smtcButtonKey(button); ok && h.on != nil {
		// Off Windows' thread at once: the player's answer comes back as an
		// Update, which must not wait behind the press that caused it.
		go h.on(key)
	}
	return 0
}

// mainWindow is this process's visible top-level window with no owner —
// Wails' main window, the only one this app has. Wails does not hand its
// handle out.
func mainWindow() uintptr {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumOnce.Do(func() { enumProc = syscall.NewCallback(enumMainWindow) })
	enumPid = uint32(os.Getpid())
	enumFound = 0
	procEnumWindows.Call(enumProc, 0)
	return enumFound
}

// EnumWindows' callback, made once (see handlerVtbl) and fed through these,
// which enumMu guards.
var (
	enumMu    sync.Mutex
	enumOnce  sync.Once
	enumProc  uintptr
	enumPid   uint32
	enumFound uintptr
)

func enumMainWindow(hwnd, _ uintptr) uintptr {
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != enumPid {
		return 1
	}
	if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
		return 1
	}
	if o, _, _ := procGetWindow.Call(hwnd, 4 /* GW_OWNER */); o != 0 {
		return 1
	}
	enumFound = hwnd
	return 0
}

// comCall calls slot idx of a COM object's vtable. uintptrescapes, as on
// windows.LazyProc.Call: an out-parameter passed as uintptr(unsafe.Pointer(&v))
// is moved to the heap, where a stack copy before the call cannot leave
// Windows writing to where it used to be.
//
//go:uintptrescapes
func comCall(obj unsafe.Pointer, idx int, args ...uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtbl, uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, args...)...)
	return r
}

func comRelease(obj unsafe.Pointer) {
	if obj != nil {
		comCall(obj, 2)
	}
}

func newHString(s string) (uintptr, error) {
	s = strings.ReplaceAll(s, "\x00", "")
	if s == "" {
		return 0, nil // the null HSTRING is the empty string
	}
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var h uintptr
	if hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h))); int32(hr) < 0 {
		return 0, hresultErr("WindowsCreateString", hr)
	}
	return h, nil
}

func deleteHString(h uintptr) {
	if h != 0 {
		procWindowsDeleteString.Call(h)
	}
}

func hresultErr(what string, hr uintptr) error {
	return fmt.Errorf("%s: HRESULT 0x%08X", what, uint32(hr))
}

var (
	combase                    = windows.NewLazySystemDLL("combase.dll")
	procRoInitialize           = combase.NewProc("RoInitialize")
	procRoGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString    = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString    = combase.NewProc("WindowsDeleteString")

	procEnumWindows     = user32.NewProc("EnumWindows")
	procIsWindowVisible = user32.NewProc("IsWindowVisible")
	procGetWindow       = user32.NewProc("GetWindow")
)
