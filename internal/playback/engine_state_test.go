package playback

import "testing"

// State answers on demand what a report would carry — what shutdown reads to
// save the position — and says plainly when nothing is loaded.
func TestStateAnswersWithoutAReport(t *testing.T) {
	e, _, path := fakeEngine(t)
	if s := e.State(); s.Loaded || s.Position != 0 {
		t.Fatalf("before a load: %+v", s)
	}
	gen, duration, err := e.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	s := e.State()
	if !s.Loaded || s.Generation != gen || s.Duration != duration || s.Playing {
		t.Fatalf("after a load: %+v (gen %d, duration %v)", s, gen, duration)
	}
	if err := e.Play(); err != nil {
		t.Fatal(err)
	}
	if s := e.State(); !s.Playing {
		t.Fatalf("after play: %+v", s)
	}
	e.Stop()
	if s := e.State(); s.Loaded {
		t.Fatalf("after stop: %+v", s)
	}
}
