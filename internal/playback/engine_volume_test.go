package playback

import (
	"io"
	"math"
	"path/filepath"
	"sync"
	"testing"
)

// fakeOutput stands in for the device's player and remembers every gain it
// was given, in order.
type fakeOutput struct {
	mu      sync.Mutex
	playing bool
	closed  bool
	gains   []float64
}

func (f *fakeOutput) Play()                              { f.mu.Lock(); f.playing = true; f.mu.Unlock() }
func (f *fakeOutput) Pause()                             { f.mu.Lock(); f.playing = false; f.mu.Unlock() }
func (f *fakeOutput) IsPlaying() bool                    { f.mu.Lock(); defer f.mu.Unlock(); return f.playing }
func (f *fakeOutput) Seek(o int64, _ int) (int64, error) { return o, nil }
func (f *fakeOutput) Close() error                       { f.closed = true; return nil }
func (f *fakeOutput) BufferedSize() int                  { return 0 }
func (f *fakeOutput) Err() error                         { return nil }
func (f *fakeOutput) SetVolume(v float64)                { f.mu.Lock(); f.gains = append(f.gains, v); f.mu.Unlock() }
func (f *fakeOutput) lastGain() float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.gains) == 0 {
		return math.NaN()
	}
	return f.gains[len(f.gains)-1]
}

// fakeEngine is an engine whose every load makes a fakeOutput; outputs lists
// them in the order they were made.
func fakeEngine(t *testing.T) (*Engine, *[]*fakeOutput, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tone.wav")
	writeWAV(t, path, 44100, 2, 16, false, 440)
	var outputs []*fakeOutput
	e := New(nil)
	e.newOutput = func(io.Reader) (output, error) {
		o := &fakeOutput{}
		outputs = append(outputs, o)
		return o, nil
	}
	t.Cleanup(e.Close)
	return e, &outputs, path
}

func TestVolumeDefaultsToFull(t *testing.T) {
	e, outputs, path := fakeEngine(t)
	if v := e.Volume(); v != 1 {
		t.Fatalf("a new engine plays at %v, want 1", v)
	}
	if _, _, err := e.Load(path); err != nil {
		t.Fatal(err)
	}
	if g := (*outputs)[0].lastGain(); g != 1 {
		t.Fatalf("first take's gain %v, want 1", g)
	}
}

// Set before anything is loaded — the app just started, nothing has played —
// and the first take starts at that level, set before its first sample.
func TestVolumeSetWhileStoppedAppliesToTheNextLoad(t *testing.T) {
	e, outputs, path := fakeEngine(t)
	if got := e.SetVolume(0.5); got != 0.5 {
		t.Fatalf("SetVolume answered %v", got)
	}
	if _, _, err := e.Load(path); err != nil {
		t.Fatal(err)
	}
	o := (*outputs)[0]
	if len(o.gains) != 1 || o.gains[0] != 0.25 {
		t.Fatalf("gains before play %v, want exactly [0.25]", o.gains)
	}
	if err := e.Play(); err != nil {
		t.Fatal(err)
	}
	if g := o.lastGain(); g != 0.25 {
		t.Fatalf("playing at gain %v, want 0.25", g)
	}
}

func TestVolumeChangesTheTakeWhilePlaying(t *testing.T) {
	e, outputs, path := fakeEngine(t)
	if _, _, err := e.Load(path); err != nil {
		t.Fatal(err)
	}
	if err := e.Play(); err != nil {
		t.Fatal(err)
	}
	e.SetVolume(0.8)
	o := (*outputs)[0]
	if g := o.lastGain(); math.Abs(g-0.64) > 1e-9 {
		t.Fatalf("gain while playing %v, want 0.64", g)
	}
	if !o.IsPlaying() {
		t.Fatal("changing the volume stopped the take")
	}
}

// Paused, then changed, then resumed: the resume is at the new level, and
// the change itself did not start the take.
func TestVolumeSetWhilePausedHoldsOnResume(t *testing.T) {
	e, outputs, path := fakeEngine(t)
	if _, _, err := e.Load(path); err != nil {
		t.Fatal(err)
	}
	_ = e.Play()
	e.Pause()
	e.SetVolume(0.3)
	o := (*outputs)[0]
	if o.IsPlaying() {
		t.Fatal("setting the volume while paused started playback")
	}
	_ = e.Play()
	if g := o.lastGain(); math.Abs(g-0.09) > 1e-9 {
		t.Fatalf("resumed at gain %v, want 0.09", g)
	}
}

// Stop unloads the take; the level is the engine's and outlives it.
func TestVolumeSurvivesStopAndTheNextTake(t *testing.T) {
	e, outputs, path := fakeEngine(t)
	if _, _, err := e.Load(path); err != nil {
		t.Fatal(err)
	}
	_ = e.Play()
	e.Stop()
	e.SetVolume(0.6)
	if v := e.Volume(); v != 0.6 {
		t.Fatalf("volume after stop %v", v)
	}
	if _, _, err := e.Load(path); err != nil {
		t.Fatal(err)
	}
	if len(*outputs) != 2 {
		t.Fatalf("%d outputs made, want 2", len(*outputs))
	}
	if g := (*outputs)[1].lastGain(); math.Abs(g-0.36) > 1e-9 {
		t.Fatalf("next take's gain %v, want 0.36", g)
	}
	if g := (*outputs)[0].lastGain(); g != 1 {
		t.Fatalf("the unloaded take was touched after it closed: gain %v", g)
	}
}

func TestClampVolume(t *testing.T) {
	for in, want := range map[float64]float64{
		-1: 0, 0: 0, 0.42: 0.42, 1: 1, 1.5: 1, math.Inf(1): 1, math.NaN(): 0,
	} {
		if got := ClampVolume(in); got != want {
			t.Errorf("ClampVolume(%v) = %v, want %v", in, got, want)
		}
	}
}
