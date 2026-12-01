package main

import "testing"

func TestVersionOrder(t *testing.T) {
	cases := []struct {
		a, b Version
		less bool
	}{
		{Version{1, 0}, Version{2, 0}, true},
		{Version{2, 0}, Version{1, 4}, false},
		{Version{3, 1}, Version{3, 2}, true}, // same counter: node id breaks the tie
		{Version{3, 2}, Version{3, 2}, false},
	}
	for _, c := range cases {
		if got := c.a.Less(c.b); got != c.less {
			t.Errorf("%v < %v = %v, want %v", c.a, c.b, got, c.less)
		}
	}
}

func TestStoreApplyIgnoresOlder(t *testing.T) {
	s := NewStore()
	e1, _ := s.NextWrite("k", "a", 0)
	e2, _ := s.NextWrite("k", "b", 0)
	if e2.Version.Counter != e1.Version.Counter+1 {
		t.Fatalf("versions %v, %v", e1.Version, e2.Version)
	}

	r := NewStore() // a replica receiving the two updates out of order
	if ok, _ := r.Apply("k", e2, 0); !ok {
		t.Fatal("newer entry not applied")
	}
	if ok, _ := r.Apply("k", e1, 0); ok {
		t.Fatal("older entry overwrote a newer one")
	}
	if got, _ := r.Get("k"); got != e2 {
		t.Fatalf("replica has %v, want %v", got, e2)
	}
	if ok, _ := r.Apply("k", e2, 0); ok {
		t.Fatal("duplicate delivery counted as applied")
	}
}

// A write made before a reset must not reappear when its replication message
// arrives after the reset.
func TestStoreResetFencesOldEpoch(t *testing.T) {
	s := NewStore()
	e, epoch := s.NextWrite("k", "before-reset", 0)
	s.Reset(epoch + 1)
	if ok, stale := s.Apply("k", e, epoch); ok || !stale {
		t.Fatalf("old-epoch write: applied=%v stale=%v, want refused", ok, stale)
	}
	if _, found := s.Get("k"); found {
		t.Fatal("old-epoch write reappeared after reset")
	}
	if ok, _ := s.Apply("k", e, epoch+1); !ok {
		t.Fatal("current-epoch write refused")
	}
	s.Reset(0) // an epoch never goes backwards
	if s.Epoch() != epoch+1 {
		t.Fatalf("epoch went backwards to %d", s.Epoch())
	}
}

func TestConfigValidate(t *testing.T) {
	for _, c := range []Config{{5, 0, 1}, {5, 1, 6}, {5, 6, 1}} {
		if c.validate() == nil {
			t.Errorf("%+v accepted", c)
		}
	}
	for _, c := range []Config{{5, 1, 5}, {5, 5, 1}, {5, 3, 3}} {
		if err := c.validate(); err != nil {
			t.Errorf("%+v rejected: %v", c, err)
		}
	}
}
