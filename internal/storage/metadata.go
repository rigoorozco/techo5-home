// Package storage stores app labels separately from Matter credentials.
package storage

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Metadata struct {
	Name     string `json:"name,omitempty"`
	Room     string `json:"room,omitempty"`
	Favorite bool   `json:"favorite,omitempty"`
}
type Data map[string]Metadata
type Store struct{ dir string }

func Open(dir string) (*Store, Data, error) {
	if !filepath.IsAbs(dir) {
		return nil, nil, errors.New("absolute application state directory required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, nil, errors.New("application metadata directory must be private (0700)")
	}
	s := &Store{dir: dir}
	data := Data{}
	path := filepath.Join(dir, "metadata.json")
	existing, statErr := os.Lstat(path)
	if statErr == nil && (!existing.Mode().IsRegular() || existing.Mode().Perm()&0077 != 0) {
		return nil, nil, errors.New("metadata file must be a private regular file")
	}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return s, data, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return nil, nil, errors.New("metadata too large")
	}
	var versioned struct {
		Version   int  `json:"version"`
		Endpoints Data `json:"endpoints"`
	}
	if json.Unmarshal(raw, &versioned) != nil || versioned.Version != 1 || versioned.Endpoints == nil {
		return nil, nil, errors.New("invalid metadata; original file preserved")
	}
	for _, m := range versioned.Endpoints {
		if !ValidText(m.Name) || !ValidText(m.Room) {
			return nil, nil, errors.New("invalid metadata text")
		}
	}
	return s, versioned.Endpoints, nil
}
func ValidText(s string) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > 30 {
		return false
	}
	marks := 0
	for _, r := range s {
		if unicode.Is(unicode.M, r) {
			marks++
			if marks > 4 {
				return false
			}
		} else {
			marks = 0
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}
func Clean(s string) string { return strings.TrimSpace(s) }

// Save atomically replaces only metadata.json; it never opens backend storage.
func (s *Store) Save(data Data) error {
	for _, m := range data {
		if !ValidText(m.Name) || !ValidText(m.Room) {
			return errors.New("name/room must be at most 30 printable characters")
		}
	}
	raw, err := json.MarshalIndent(struct {
		Version   int  `json:"version"`
		Endpoints Data `json:"endpoints"`
	}{1, data}, "", "  ")
	if err != nil {
		return err
	}
	if len(raw) > 1<<20 {
		return errors.New("metadata too large")
	}
	f, err := os.CreateTemp(s.dir, ".metadata-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), filepath.Join(s.dir, "metadata.json")); err != nil {
		return err
	}
	d, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
