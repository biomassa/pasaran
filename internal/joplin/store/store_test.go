package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const id1 = "17f905e752e746f8ae6696c0e389649d"
const id2 = "0e1b51fa92a04813b79d3e9b199a1dc6"

func TestCreateOpenRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	s, err := Create(dir, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutItem(id1, "secret note body"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutBlob(id2, []byte{0, 1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveState(map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}

	if _, err := Open(dir, "wrong"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := Open(dir, "pw"); !errors.Is(err, ErrLocked) {
		t.Fatalf("second open while locked: %v", err)
	}
	s.Close()
	s2, err := Open(dir, "pw")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s2.GetItem(id1)
	if err != nil || got != "secret note body" {
		t.Fatalf("%q %v", got, err)
	}
	b, err := s2.GetBlob(id2)
	if err != nil || !bytes.Equal(b, []byte{0, 1, 2}) {
		t.Fatalf("%v %v", b, err)
	}
	var st map[string]int
	if err := s2.LoadState(&st); err != nil || st["a"] != 1 {
		t.Fatalf("%v %v", st, err)
	}
	ids, _ := s2.ItemIDs()
	if len(ids) != 1 || ids[0] != id1 {
		t.Fatal(ids)
	}
}

func TestNothingInPlaintextOnDisk(t *testing.T) {
	dir := t.TempDir()
	s, _ := Create(filepath.Join(dir, "s"), "pw")
	s.PutItem(id1, "VERY-SECRET-MARKER")
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if d.IsDir() {
			return nil
		}
		raw, _ := os.ReadFile(p)
		if strings.Contains(string(raw), "VERY-SECRET-MARKER") {
			t.Errorf("%s holds plaintext", p)
		}
		return nil
	})
}

func TestSwappedFileFails(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	s, _ := Create(dir, "pw")
	s.PutItem(id1, "one")
	s.PutItem(id2, "two")
	a, _ := os.ReadFile(filepath.Join(dir, "items", id1))
	os.WriteFile(filepath.Join(dir, "items", id2), a, 0o600)
	if _, err := s.GetItem(id2); err == nil {
		t.Fatal("a file copied to another name must not decrypt")
	}
}

func TestInvalidIDs(t *testing.T) {
	s, _ := Create(filepath.Join(t.TempDir(), "s"), "pw")
	if err := s.PutItem("../x", "a"); err == nil {
		t.Fatal("expected error")
	}
	if _, err := s.GetItem(id1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing item: %v", err)
	}
}
