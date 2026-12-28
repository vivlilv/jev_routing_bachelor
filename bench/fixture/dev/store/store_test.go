package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPutGet(t *testing.T) {
	s := newStore(t)
	if err := s.Put("abc123", []byte("result")); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("abc123")
	if err != nil || string(got) != "result" {
		t.Fatalf("Get = %q, %v", got, err)
	}
}

func TestGetMissing(t *testing.T) {
	if _, err := newStore(t).Get("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestPathStaysInDataDir(t *testing.T) {
	s := newStore(t)
	p, err := s.Path("abc123")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(s.Dir(), "abc123"); p != want {
		t.Errorf("Path = %q, want %q", p, want)
	}
}

func TestPathRejectsEmptyAndParent(t *testing.T) {
	s := newStore(t)
	for _, id := range []string{"", "../outside", "../../outside"} {
		if _, err := s.Path(id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("Path(%q) err = %v, want ErrInvalidID", id, err)
		}
	}
}

func TestRemove(t *testing.T) {
	s := newStore(t)
	s.Put("abc", []byte("x"))
	if err := s.Remove("abc"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("abc"); err != nil {
		t.Errorf("second remove: %v", err)
	}
	if _, err := s.Get("abc"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after remove: err = %v", err)
	}
}
