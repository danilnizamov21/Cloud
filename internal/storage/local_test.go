package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"uuid"
)

func TestLocalNoOverwrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "storage")
	store, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewV4()
	if err := store.Save(id, strings.NewReader("original")); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(id, strings.NewReader("replacement")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected file exists error, got %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, id.String()))
	if err != nil || string(got) != "original" {
		t.Fatalf("stored data = %q, err = %v", got, err)
	}
}

func TestLocalRemovesIncompleteFile(t *testing.T) {
	dir := t.TempDir()
	store, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewV4()
	src := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(io.ErrUnexpectedEOF))
	if err := store.Save(id, src); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected read failure, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, id.String())); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected incomplete file to be removed, got %v", err)
	}
}
