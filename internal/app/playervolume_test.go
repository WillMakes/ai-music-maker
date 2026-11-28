package app

import (
	"testing"
)

// TestPlayerVolumeDefaultsToFull: nothing saved is what the app played at
// before it had a slider.
func TestPlayerVolumeDefaultsToFull(t *testing.T) {
	a := newTestApp(t)
	if v := a.PlayerVolume(); v != 1 {
		t.Fatalf("PlayerVolume with nothing saved = %v, want 1", v)
	}
}

// TestPlayerVolumeIsRestoredAfterARestart: a level set in one session —
// with nothing playing, so before a take is ever loaded — is the speaker's
// level in the next, before anything plays there either.
func TestPlayerVolumeIsRestoredAfterARestart(t *testing.T) {
	a := newTestApp(t)
	got, err := a.PlayerSetVolume(0.4)
	if err != nil || got != 0.4 {
		t.Fatalf("PlayerSetVolume = %v, %v", got, err)
	}
	if v := a.PlayerVolume(); v != 0.4 {
		t.Fatalf("same session reads %v", v)
	}
	// A new App on the same database is what a restart is to the speaker:
	// a fresh engine, made on first use, reading what was saved.
	restarted := &App{store: a.store}
	if v := restarted.PlayerVolume(); v != 0.4 {
		t.Fatalf("after restart PlayerVolume = %v, want 0.4", v)
	}
}

// TestPlayerSetVolumeClampsWhatItSaves: an out-of-range level is applied
// and saved clamped, and the answer says what was applied.
func TestPlayerSetVolumeClampsWhatItSaves(t *testing.T) {
	a := newTestApp(t)
	if got, err := a.PlayerSetVolume(3); err != nil || got != 1 {
		t.Fatalf("PlayerSetVolume(3) = %v, %v", got, err)
	}
	if got, _ := a.PlayerSetVolume(-2); got != 0 {
		t.Fatalf("PlayerSetVolume(-2) = %v", got)
	}
	if raw, _ := a.store.setting(volumeSetting); raw != "0" {
		t.Fatalf("saved %q, want \"0\"", raw)
	}
}

// TestPlayerVolumeIgnoresAnUnreadableSetting: a hand-edited or damaged value
// plays at full rather than at silence or at an error.
func TestPlayerVolumeIgnoresAnUnreadableSetting(t *testing.T) {
	a := newTestApp(t)
	if err := a.store.setSetting(volumeSetting, "loud"); err != nil {
		t.Fatal(err)
	}
	if v := a.PlayerVolume(); v != 1 {
		t.Fatalf("PlayerVolume with %q saved = %v, want 1", "loud", v)
	}
	b := newTestApp(t)
	if err := b.store.setSetting(volumeSetting, "7"); err != nil {
		t.Fatal(err)
	}
	if v := b.PlayerVolume(); v != 1 {
		t.Fatalf("PlayerVolume with 7 saved = %v, want 1 (clamped)", v)
	}
}

// TestPlayerSetVolumeWithoutAStoreStillApplies: the speaker still changes —
// the producer hears what they asked for — and the error says it was not kept.
func TestPlayerSetVolumeWithoutAStoreStillApplies(t *testing.T) {
	a := &App{}
	got, err := a.PlayerSetVolume(0.5)
	if err != errNoStore || got != 0.5 {
		t.Fatalf("PlayerSetVolume with no store = %v, %v", got, err)
	}
	if v := a.PlayerVolume(); v != 0.5 {
		t.Fatalf("PlayerVolume = %v", v)
	}
}
