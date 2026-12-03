// Package store keeps the local copy of the notes encrypted at rest.
//
// Every file is sealed with AES-256-GCM under a key derived from the
// password with Argon2id. The file name is bound to the ciphertext as
// associated data, so a sealed file cannot be swapped for another one.
// Item ids, the number of files and their sizes are not hidden.
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"golang.org/x/crypto/argon2"
	"golang.org/x/sys/unix"
)

const (
	metaFile     = "meta.json"
	itemsDir     = "items"
	blobsDir     = "blobs"
	stateFile    = "state"
	uiFile       = "ui"
	checkFile    = "check"
	checkContent = "pasaran-store-v1"
	nonceSize    = 12
)

// ErrWrongPassword is returned when the password does not open the store.
var ErrWrongPassword = errors.New("store: wrong password")

// ErrNotFound is returned for missing items and blobs.
var ErrNotFound = errors.New("store: not found")

// ErrLocked is returned when another process has the store open.
var ErrLocked = errors.New("store: another pasaran has this store open")

// ErrNoStore is returned by Open when the directory holds no store.
var ErrNoStore = errors.New("store: no store in this directory")

var idPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

type kdfParams struct {
	Salt    []byte `json:"salt"`
	Time    uint32 `json:"time"`
	Memory  uint32 `json:"memory_kib"`
	Threads uint8  `json:"threads"`
}

type meta struct {
	Version int       `json:"version"`
	KDF     string    `json:"kdf"`
	Params  kdfParams `json:"params"`
}

// Store is an open, unlocked store.
type Store struct {
	dir  string
	aead cipher.AEAD
	lock *os.File
}

// lockDir takes an exclusive lock on the store directory, so that two
// processes never write one store.
func lockDir(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return f, nil
}

// Close releases the lock of the store.
func (s *Store) Close() error {
	if s.lock == nil {
		return nil
	}
	err := s.lock.Close()
	s.lock = nil
	return err
}

// Exists reports whether dir holds a store.
func Exists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, metaFile))
	return err == nil
}

func deriveAEAD(password string, p kdfParams) (cipher.AEAD, error) {
	key := argon2.IDKey([]byte(password), p.Salt, p.Time, p.Memory, p.Threads, 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Create makes a new store in dir, which must not hold one yet.
func Create(dir, password string) (*Store, error) {
	if Exists(dir) {
		return nil, fmt.Errorf("store: %s already holds a store", dir)
	}
	for _, d := range []string{dir, filepath.Join(dir, itemsDir), filepath.Join(dir, blobsDir)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	m := meta{Version: 1, KDF: "argon2id", Params: kdfParams{Salt: salt, Time: 3, Memory: 64 * 1024, Threads: 4}}
	aead, err := deriveAEAD(password, m.Params)
	if err != nil {
		return nil, err
	}
	lock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, aead: aead, lock: lock}
	if err := s.writeSealed(checkFile, []byte(checkContent)); err != nil {
		s.Close()
		return nil, err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	// meta.json is written last: a store without it does not exist.
	if err := writeAtomic(filepath.Join(dir, metaFile), raw); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Open unlocks the store in dir.
func Open(dir, password string) (*Store, error) {
	raw, err := os.ReadFile(filepath.Join(dir, metaFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoStore
	}
	if err != nil {
		return nil, err
	}
	var m meta
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("store: invalid %s: %w", metaFile, err)
	}
	if m.Version != 1 || m.KDF != "argon2id" {
		return nil, fmt.Errorf("store: unsupported store version %d (%s)", m.Version, m.KDF)
	}
	aead, err := deriveAEAD(password, m.Params)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, aead: aead}
	check, err := s.readSealed(checkFile)
	if err != nil || string(check) != checkContent {
		return nil, ErrWrongPassword
	}
	if s.lock, err = lockDir(dir); err != nil {
		return nil, err
	}
	return s, nil
}

// Dir returns the store directory.
func (s *Store) Dir() string { return s.dir }

func (s *Store) seal(name string, plain []byte) ([]byte, error) {
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, plain, []byte(name)), nil
}

func (s *Store) open(name string, data []byte) ([]byte, error) {
	if len(data) < nonceSize {
		return nil, fmt.Errorf("store: %s is truncated", name)
	}
	plain, err := s.aead.Open(nil, data[:nonceSize], data[nonceSize:], []byte(name))
	if err != nil {
		return nil, fmt.Errorf("store: cannot decrypt %s: %w", name, err)
	}
	return plain, nil
}

func (s *Store) writeSealed(name string, plain []byte) error {
	data, err := s.seal(name, plain)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, filepath.FromSlash(name)), data)
}

func (s *Store) readSealed(name string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, filepath.FromSlash(name)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.open(name, data)
}

func (s *Store) remove(name string) error {
	err := os.Remove(filepath.Join(s.dir, filepath.FromSlash(name)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func checkID(id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("store: invalid id %q", id)
	}
	return nil
}

// PutItem stores the serialized plaintext of an item.
func (s *Store) PutItem(id, content string) error {
	if err := checkID(id); err != nil {
		return err
	}
	return s.writeSealed(itemsDir+"/"+id, []byte(content))
}

// GetItem returns the serialized plaintext of an item.
func (s *Store) GetItem(id string) (string, error) {
	if err := checkID(id); err != nil {
		return "", err
	}
	b, err := s.readSealed(itemsDir + "/" + id)
	return string(b), err
}

// DeleteItem removes an item. Removing a missing item is not an error.
func (s *Store) DeleteItem(id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	return s.remove(itemsDir + "/" + id)
}

// ItemIDs returns the ids of all stored items, sorted.
func (s *Store) ItemIDs() ([]string, error) { return s.list(itemsDir) }

// PutBlob stores the content of a resource.
func (s *Store) PutBlob(id string, data []byte) error {
	if err := checkID(id); err != nil {
		return err
	}
	return s.writeSealed(blobsDir+"/"+id, data)
}

// GetBlob returns the content of a resource.
func (s *Store) GetBlob(id string) ([]byte, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	return s.readSealed(blobsDir + "/" + id)
}

// HasBlob reports whether the content of a resource is stored.
func (s *Store) HasBlob(id string) bool {
	if checkID(id) != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(s.dir, blobsDir, id))
	return err == nil
}

// DeleteBlob removes the content of a resource.
func (s *Store) DeleteBlob(id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	return s.remove(blobsDir + "/" + id)
}

// BlobIDs returns the ids of all stored blobs, sorted.
func (s *Store) BlobIDs() ([]string, error) { return s.list(blobsDir) }

func (s *Store) list(sub string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, sub))
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if !e.IsDir() && idPattern.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// SaveState stores v as JSON in the sealed state file.
func (s *Store) SaveState(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.writeSealed(stateFile, raw)
}

// LoadState reads the state file into v. It returns ErrNotFound if no state
// was saved yet.
func (s *Store) LoadState(v any) error {
	raw, err := s.readSealed(stateFile)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// SaveUI stores v as JSON in the sealed file of the UI state: what the user had open.
func (s *Store) SaveUI(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.writeSealed(uiFile, raw)
}

// LoadUI reads the UI state into v. It returns ErrNotFound if none was saved yet.
func (s *Store) LoadUI(v any) error {
	raw, err := s.readSealed(uiFile)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// writeAtomic writes data to a temporary file and renames it over path.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-*")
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
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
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
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}
