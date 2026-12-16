package object

import (
	"os"
	"strings"
	"testing"
)

func newTestStore(t *testing.T) *LocalStore {
	t.Helper()
	s, err := NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLocalStorePutGetDelete(t *testing.T) {
	s := newTestStore(t)
	content := "hello sift objects"

	n, err := s.Put("datasets/ds1/doc1/a.txt", strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	if n != int64(len(content)) {
		t.Errorf("Put returned size %d, want %d", n, len(content))
	}

	got, err := s.Get("datasets/ds1/doc1/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Errorf("Get = %q, want %q", got, content)
	}

	if err := s.Delete("datasets/ds1/doc1/a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("datasets/ds1/doc1/a.txt"); !os.IsNotExist(err) {
		t.Errorf("Get after delete: err = %v, want IsNotExist", err)
	}
}

func TestLocalStorePutOverwrites(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Put("x.txt", strings.NewReader("v1")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put("x.txt", strings.NewReader("v2")); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("x.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "v2" {
		t.Errorf("Get = %q, want v2", got)
	}
}

func TestLocalStoreDeleteMissingIsNotError(t *testing.T) {
	s := newTestStore(t)
	if err := s.Delete("missing.txt"); err != nil {
		t.Errorf("Delete of missing object: %v", err)
	}
}

func TestLocalStoreGetMissing(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Get("missing.txt"); err == nil {
		t.Fatal("expected error for missing object")
	}
}

func TestLocalStorePathEscapeRejected(t *testing.T) {
	s := newTestStore(t)
	for _, bad := range []string{"../escape.txt", "a/../../escape.txt"} {
		if _, err := s.Put(bad, strings.NewReader("x")); err == nil {
			t.Errorf("Put(%q) should be rejected", bad)
		}
		if _, err := s.Get(bad); err == nil {
			t.Errorf("Get(%q) should be rejected", bad)
		}
	}
	// nothing written outside the root
	entries, _ := os.ReadDir(s.root)
	for _, e := range entries {
		if e.Name() == "escape.txt" {
			t.Error("escape file was created")
		}
	}
}

var _ ObjectStore = (*LocalStore)(nil)
