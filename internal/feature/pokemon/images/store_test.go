package images

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestStore_PlaceholderAndAtomicSaveWithPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "images")
	s := Store{Dir: dir}
	if err := s.EnsurePlaceholder(); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsurePlaceholder(); err != nil { // idempotent
		t.Fatal(err)
	}
	p, err := os.ReadFile(filepath.Join(dir, "placeholder.png"))
	if err != nil || !bytes.Equal(p, placeholderPNG) {
		t.Fatal("placeholder not written")
	}
	if err := s.Save(7, []byte("art"), []byte("thumb")); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"artwork/7.png", "thumb/7.png", "placeholder.png"} {
		st, err := os.Stat(filepath.Join(dir, f))
		if err != nil || st.Mode().Perm() != 0o644 {
			t.Errorf("%s: %v %v", f, st, err)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "artwork"))
	if len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
	if err := (Store{Dir: filepath.Join(dir, "placeholder.png")}).Save(1, nil, nil); err == nil {
		t.Error("save into an impossible dir must fail")
	}
}

func TestStore_SilhouettesAndArtwork(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Artwork(7); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := s.EnsurePlaceholder(); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(7, []byte("art"), []byte("thumb")); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Artwork(7); err != nil || string(got) != "art" {
		t.Fatal(got, err)
	}
	if err := s.Save(8, bytes.Repeat([]byte{1}, maxImageBytes+1), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Artwork(8); err == nil {
		t.Fatal("read an oversized file")
	}

	if s.HasSilhouette("a.png") {
		t.Fatal("has")
	}
	if err := s.SaveSilhouette("a.png", []byte("x")); err != nil || !s.HasSilhouette("a.png") {
		t.Fatal(err)
	}
	// A name never leaves the quiz directory.
	if err := s.SaveSilhouette("../b.png", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "quiz", "b.png")); err != nil {
		t.Fatal(err)
	}
	for range 2 { // removing a missing file is fine
		if err := s.RemoveSilhouette("a.png"); err != nil || s.HasSilhouette("a.png") {
			t.Fatal(err)
		}
	}
	if err := (Store{Dir: filepath.Join(s.Dir, "placeholder.png")}).SaveSilhouette("a.png", nil); err == nil {
		t.Fatal("wrote under a file")
	}
}

func TestStore_CardImages(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if s.HasCard("0123456789abcdef.png") {
		t.Fatal("has")
	}
	if err := s.SaveCard("0123456789abcdef.png", []byte("x")); err != nil || !s.HasCard("0123456789abcdef.png") {
		t.Fatal(err)
	}
	// A name never leaves the cards directory, and the local server serves it.
	if err := s.SaveCard("../b.png", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "cards", "b.png")); err != nil {
		t.Fatal(err)
	}
	if !servable.MatchString("cards/0123456789abcdef.png") || servable.MatchString("cards/../placeholder.png") {
		t.Fatal("servable")
	}
	for range 2 { // removing a missing file is fine
		if err := s.RemoveCard("0123456789abcdef.png"); err != nil || s.HasCard("0123456789abcdef.png") {
			t.Fatal(err)
		}
	}
	if err := (Store{Dir: filepath.Join(s.Dir, "cards", "b.png")}).SaveCard("a.png", nil); err == nil {
		t.Fatal("wrote under a file")
	}
}
