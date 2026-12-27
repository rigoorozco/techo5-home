package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func private(t *testing.T) string { t.Helper(); p := filepath.Join(t.TempDir(), "metadata"); return p }
func TestRoundtripSeparateFabricAndAtomicModes(t *testing.T) {
	root := t.TempDir()
	fabric := filepath.Join(root, "fabric.json")
	os.WriteFile(fabric, []byte("do not modify"), 0600)
	dir := filepath.Join(root, "metadata")
	store, data, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	data["1/9007199254740993/2"] = Metadata{Name: "Desk", Room: "Study", Favorite: true}
	if err = store.Save(data); err != nil {
		t.Fatal(err)
	}
	_, read, err := Open(dir)
	if err != nil || read["1/9007199254740993/2"] != data["1/9007199254740993/2"] {
		t.Fatal(read, err)
	}
	info, _ := os.Stat(filepath.Join(dir, "metadata.json"))
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	raw, _ := os.ReadFile(fabric)
	if string(raw) != "do not modify" {
		t.Fatal("fabric modified")
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 1 {
		t.Fatal("temporary files retained")
	}
}
func TestRejectInvalidAndPreserveOriginal(t *testing.T) {
	dir := private(t)
	store, data, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.Save(data)
	original, _ := os.ReadFile(filepath.Join(dir, "metadata.json"))
	for _, name := range []string{strings.Repeat("X", 31), "bad\nname", "\u202ename"} {
		data["1/1/1"] = Metadata{Name: name}
		if store.Save(data) == nil {
			t.Fatal("accepted invalid metadata")
		}
	}
	after, _ := os.ReadFile(filepath.Join(dir, "metadata.json"))
	if string(after) != string(original) {
		t.Fatal("invalid save replaced original")
	}
	os.WriteFile(filepath.Join(dir, "metadata.json"), []byte("broken"), 0600)
	if _, _, err = Open(dir); err == nil {
		t.Fatal("silently reset corrupt metadata")
	}
	after, _ = os.ReadFile(filepath.Join(dir, "metadata.json"))
	if string(after) != "broken" {
		t.Fatal("corruption destroyed original")
	}
}
func TestRejectSymlinksAndPublicPermissions(t *testing.T) {
	dir := private(t)
	os.MkdirAll(dir, 0755)
	if _, _, err := Open(dir); err == nil {
		t.Fatal("public directory accepted")
	}
	os.Chmod(dir, 0700)
	os.Symlink(filepath.Join(t.TempDir(), "fabric"), filepath.Join(dir, "metadata.json"))
	if _, _, err := Open(dir); err == nil {
		t.Fatal("metadata symlink followed")
	}
}
