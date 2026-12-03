// Package remote is the sync target: a directory in Joplin's sync layout,
// usually the Joplin app folder inside a Dropbox folder that the Dropbox
// daemon keeps in sync.
package remote

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ErrNotFound is returned when a path does not exist.
var ErrNotFound = errors.New("remote: not found")

// Stat describes one entry of a directory listing.
type Stat struct {
	Path    string // slash separated, relative to the target root
	IsDir   bool
	Size    int64
	ModTime time.Time
}

// Dir is a sync target in a local directory.
type Dir struct {
	root string
}

// NewDir returns the target at root, which must exist.
func NewDir(root string) (*Dir, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("remote: %s is not a directory", root)
	}
	return &Dir{root: root}, nil
}

// Root returns the directory of the target.
func (d *Dir) Root() string { return d.root }

// full maps a relative slash path to a file path, refusing paths that leave
// the root.
func (d *Dir) full(p string) (string, error) {
	if p == "" {
		return d.root, nil
	}
	if path.IsAbs(p) || strings.Contains(p, "\\") || slices.Contains(strings.Split(p, "/"), "..") {
		return "", fmt.Errorf("remote: invalid path %q", p)
	}
	return filepath.Join(d.root, filepath.FromSlash(path.Clean(p))), nil
}

// List returns the entries of a directory ("" for the root). A missing
// directory gives an empty list.
func (d *Dir) List(dir string) ([]Stat, error) {
	full, err := d.full(dir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(full)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]Stat, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue // removed while listing
			}
			return nil, err
		}
		out = append(out, Stat{
			Path:    path.Join(dir, e.Name()),
			IsDir:   e.IsDir(),
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
	}
	return out, nil
}

// Stat describes one path.
func (d *Dir) Stat(p string) (Stat, error) {
	full, err := d.full(p)
	if err != nil {
		return Stat{}, err
	}
	info, err := os.Stat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return Stat{}, ErrNotFound
	}
	if err != nil {
		return Stat{}, err
	}
	return Stat{Path: p, IsDir: info.IsDir(), Size: info.Size(), ModTime: info.ModTime()}, nil
}

// Get returns the content of a file.
func (d *Dir) Get(p string) ([]byte, error) {
	full, err := d.full(p)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(full)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	return b, err
}

// Exists reports whether a path exists.
func (d *Dir) Exists(p string) bool {
	full, err := d.full(p)
	if err != nil {
		return false
	}
	_, err = os.Stat(full)
	return err == nil
}

// Put writes a file in one atomic step: the data goes to a temporary file
// in the target's temp directory, which is then renamed over the path. Other
// readers, and the Dropbox daemon, never see a half written file.
func (d *Dir) Put(p string, data []byte) error {
	full, err := d.full(p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmpDir := filepath.Join(d.root, "temp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(tmpDir, ".pasaran-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, full); err != nil {
		return err
	}
	ok = true
	return nil
}

// Delete removes a file. A missing file is not an error.
func (d *Dir) Delete(p string) error {
	full, err := d.full(p)
	if err != nil {
		return err
	}
	err = os.Remove(full)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Mkdir makes a directory and its parents.
func (d *Dir) Mkdir(p string) error {
	full, err := d.full(p)
	if err != nil {
		return err
	}
	return os.MkdirAll(full, 0o755)
}
