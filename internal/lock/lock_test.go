package lock

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestTakeAllowsOneHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locks", "repos-api.lock")
	release, err := Take(path)
	if err != nil {
		t.Fatalf("Take() = %v (it creates the directory too)", err)
	}
	if _, err := Take(path); !errors.Is(err, ErrHeld) {
		t.Errorf("a second Take() = %v, want ErrHeld", err)
	}
	release()
	again, err := Take(path)
	if err != nil {
		t.Fatalf("Take() after release = %v", err)
	}
	again()
}

func TestHeldNeitherLocksNorCreates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	if Held(path) {
		t.Error("Held() = true for a lock file that doesn't exist")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("Held() created the lock file")
	}
	release, err := Take(path)
	if err != nil {
		t.Fatal(err)
	}
	if !Held(path) {
		t.Error("Held() = false while held")
	}
	release()
	if Held(path) {
		t.Error("Held() = true after release")
	}
	// Held only reads /proc/locks, so a Take right after it never meets a lock Held took.
	for i := 0; i < 100; i++ {
		Held(path)
		r, err := Take(path)
		if err != nil {
			t.Fatalf("Take() after Held() = %v", err)
		}
		r()
	}
}

// HeldOrUnknown gives what Held gives, and says when it cannot tell: Held reads a /proc/locks it cannot open as "not
// held", and HeldOrUnknown as not known.
func TestHeldOrUnknownAgreesWithHeld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	agree := func(when string, want bool) {
		t.Helper()
		held, known := HeldOrUnknown(path)
		if held != Held(path) || held != want || !known {
			t.Errorf("%s: HeldOrUnknown() = %t, %t and Held() = %t; want %t, true and %t", when, held, known, Held(path), want, want)
		}
	}
	agree("no lock file", false)
	release, err := Take(path)
	if err != nil {
		t.Fatal(err)
	}
	agree("held", true)
	release()
	agree("released", false)

	release, err = Take(path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	old := procLocks
	procLocks = filepath.Join(t.TempDir(), "no-locks")
	defer func() { procLocks = old }()
	if held, known := HeldOrUnknown(path); held || known {
		t.Errorf("HeldOrUnknown() with no /proc/locks = %t, %t; want false, false", held, known)
	}
	if Held(path) {
		t.Error("Held() with no /proc/locks = true; want false, as before")
	}
}
