// Package syncer syncs the local notes with a Joplin sync target in a local
// directory, following Joplin's sync protocol (see docs/joplin-sync-spec.md).
//
// The order of one sync is that of Joplin: read info.json, apply local
// permanent deletes, upload local changes, then apply remote changes. Joplin
// has no locks between clients; the only guard against lost writes is the
// conflict check before each overwrite, done here as Joplin does it.
package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"

	"github.com/biomassa/pasaran/internal/joplin/e2ee"
	"github.com/biomassa/pasaran/internal/joplin/item"
	"github.com/biomassa/pasaran/internal/joplin/notes"
	"github.com/biomassa/pasaran/internal/joplin/remote"
)

var (
	// ErrIncompatible means the target needs a newer client.
	ErrIncompatible = errors.New("syncer: incompatible sync folder")
	// ErrNoTarget means the directory holds no sync target.
	ErrNoTarget = errors.New("syncer: the folder is not a Joplin sync folder")
	// ErrFailSafe means the target lost its info.json, or most of its items,
	// after earlier syncs. The sync stops so that nothing is deleted.
	ErrFailSafe = errors.New("syncer: the sync folder looks emptied; sync stopped to protect the notes")
	// ErrPassword means a master key does not open with the password.
	ErrPassword = errors.New("syncer: the master password does not open the encryption key")
)

const (
	infoPath     = "info.json"
	resourceDir  = ".resource"
	wipeFraction = 0.9
	wipeMinimum  = 10
)

// syncedTypes are the item types that Joplin syncs. Other types abort
// Joplin's sync, so they are skipped here, with a warning.
var syncedTypes = map[item.Type]bool{
	item.TypeNote: true, item.TypeFolder: true, item.TypeResource: true, item.TypeTag: true,
	item.TypeNoteTag: true, item.TypeMasterKey: true, item.TypeRevision: true,
}

// uploadTypes are the types this program changes, in upload order: parents
// before their children, resource blobs before the notes that link them.
var uploadTypes = []item.Type{item.TypeFolder, item.TypeResource, item.TypeNote}

// keepKeys are the properties that stay outside the encrypted envelope.
var keepKeys = map[string]bool{
	"id": true, "note_id": true, "tag_id": true, "parent_id": true, "share_id": true, "updated_time": true,
	"deleted_time": true, "type_": true, "is_locked": true, "extracted_resource_ids": true,
}

// conflictedCopy matches the names that cloud apps give to the conflicted copies of item
// files: the item id, more text, then ".md". Dropbox and Nextcloud write
// "ID (conflicted copy …).md", the Linux onedrive client "ID-HOST-safeBackup-0001.md".
// importConflictedCopies uses a file only if it is a note with that id.
var conflictedCopy = regexp.MustCompile(`(?i)^([0-9a-f]{32}).+\.md$`)

// Report sums up one sync.
type Report struct {
	Uploaded, Downloaded, DeletedRemote, DeletedLocal, Conflicts int
	Warnings                                                     []string
}

func (r *Report) warn(format string, a ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, a...))
}

// Engine syncs a repo with a target.
type Engine struct {
	Repo   *notes.Repo
	Remote *remote.Dir
	// Password is the master password, used to open master keys that
	// appear on the target.
	Password string

	keys *e2ee.Keys
	info *Info
	rep  *Report
}

func hash(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// Sync runs one sync. It holds the repo lock for the whole run.
func (e *Engine) Sync(ctx context.Context) (*Report, error) {
	e.Repo.Mu.Lock()
	defer e.Repo.Mu.Unlock()
	e.rep = &Report{}
	if err := e.readInfo(); err != nil {
		return e.rep, err
	}
	steps := []func(context.Context) error{e.deleteRemote, e.upload, e.delta, e.fetchBlobs, e.importConflictedCopies}
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return e.rep, err
		}
		err := step(ctx)
		if serr := e.Repo.SaveState(); err == nil {
			err = serr
		}
		if err != nil {
			return e.rep, err
		}
	}
	// Conflict copies made from Dropbox conflicted copies go up now rather
	// than at the next sync.
	if e.rep.Conflicts > 0 {
		if err := e.upload(ctx); err != nil {
			return e.rep, err
		}
	}
	e.Repo.State.LastSync = e.Repo.Now()
	return e.rep, e.Repo.SaveState()
}

func (e *Engine) everSynced() bool {
	for _, s := range e.Repo.State.Sync {
		if s.SyncTime > 0 {
			return true
		}
	}
	return false
}

// readInfo reads info.json, checks it and loads the master keys.
func (e *Engine) readInfo() error {
	raw, err := e.Remote.Get(infoPath)
	if errors.Is(err, remote.ErrNotFound) {
		if e.everSynced() {
			return ErrFailSafe
		}
		return ErrNoTarget
	}
	if err != nil {
		return err
	}
	in, err := ParseInfo(raw)
	if err != nil {
		return err
	}
	if err := in.CheckCanSync(); err != nil {
		return err
	}
	e.info = in
	e.Repo.State.SyncInfo = string(raw)
	return e.loadKeys()
}

func (e *Engine) loadKeys() error {
	st := &e.Repo.State
	for _, mk := range e.info.MasterKeys() {
		if _, ok := st.MasterKeys[mk.ID]; ok {
			continue
		}
		plain, err := e2ee.DecryptMasterKey(mk.EncryptionMethod, mk.Content, e.Password)
		if err != nil {
			if mk.ID == e.info.ActiveMasterKeyID() && e.info.E2EE() {
				return ErrPassword
			}
			e.rep.warn("master key %s does not open with the password", mk.ID)
			continue
		}
		st.MasterKeys[mk.ID] = plain
	}
	e.keys = e2ee.NewKeys()
	for id, plain := range st.MasterKeys {
		e.keys.Add(id, plain)
	}
	e.keys.ActiveID = e.info.ActiveMasterKeyID()
	return nil
}

// deleteRemote applies the local permanent deletes.
func (e *Engine) deleteRemote(ctx context.Context) error {
	st := &e.Repo.State
	for len(st.Deleted) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		d := st.Deleted[0]
		if err := e.Remote.Delete(item.SystemPath(d.ID)); err != nil {
			return err
		}
		if d.Type == item.TypeResource {
			if err := e.Remote.Delete(resourceDir + "/" + d.ID); err != nil {
				return err
			}
		}
		st.Deleted = st.Deleted[1:]
		e.rep.DeletedRemote++
	}
	return nil
}

func (e *Engine) uploadCandidates() []*item.Item {
	var out []*item.Item
	for _, t := range uploadTypes {
		var batch []*item.Item
		for _, it := range e.Repo.All() {
			if it.Type() != t || it.Encrypted() || notes.IsLocalOnlyConflict(it) || !e.Repo.NeedsUpload(it) {
				continue
			}
			batch = append(batch, it)
		}
		if t == item.TypeFolder {
			sortParentsFirst(batch)
		}
		out = append(out, batch...)
	}
	return out
}

// sortParentsFirst orders notebooks so that each comes after its parent.
func sortParentsFirst(folders []*item.Item) {
	byID := map[string]*item.Item{}
	for _, f := range folders {
		byID[f.ID()] = f
	}
	depth := func(f *item.Item) int {
		d := 0
		for p := f.ParentID(); p != "" && d < 100; d++ {
			pf := byID[p]
			if pf == nil {
				break
			}
			p = pf.ParentID()
		}
		return d
	}
	sort.SliceStable(folders, func(i, j int) bool { return depth(folders[i]) < depth(folders[j]) })
}

// upload sends the local changes.
func (e *Engine) upload(ctx context.Context) error {
	for _, it := range e.uploadCandidates() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.uploadOne(it); err != nil {
			return fmt.Errorf("syncer: upload %s: %w", it.ID(), err)
		}
	}
	return nil
}

func (e *Engine) uploadOne(it *item.Item) error {
	id := it.ID()
	p := item.SystemPath(id)
	entry := e.Repo.State.Sync[id]
	synced := entry != nil && entry.SyncTime > 0

	if synced {
		raw, err := e.Remote.Get(p)
		if errors.Is(err, remote.ErrNotFound) {
			return e.conflictRemoteDeleted(it)
		}
		if err != nil {
			return err
		}
		rem, err := item.Parse(string(raw))
		if err != nil || rem.ID() != id {
			e.rep.warn("skipped %s: the remote copy is malformed", p)
			return nil
		}
		if rem.GetTime("updated_time") > entry.SyncTime {
			return e.conflict(it, rem, raw)
		}
	}

	if it.Type() == item.TypeResource {
		if !e.Repo.HasBlob(id) {
			e.rep.warn("not uploading attachment %s: its file is missing", id)
			return nil
		}
		blobTime := it.GetInt("blob_updated_time")
		if !synced || entry.Force || entry.BlobTime < blobTime {
			blob, err := e.Repo.Blob(id)
			if err != nil {
				return err
			}
			if e.info.E2EE() {
				enc, err := e.keys.EncryptBytes(blob)
				if err != nil {
					return err
				}
				blob = []byte(enc)
			}
			if err := e.Remote.Put(resourceDir+"/"+id, blob); err != nil {
				return err
			}
		}
	}

	content, err := e.serializeForSync(it)
	if err != nil {
		return err
	}
	if err := e.Remote.Put(p, []byte(content)); err != nil {
		return err
	}
	entry = e.Repo.Entry(id)
	entry.SyncTime = it.GetTime("updated_time")
	entry.Force = false
	if it.Type() == item.TypeResource {
		entry.BlobTime = it.GetInt("blob_updated_time")
	}
	e.recordRemote(entry, p, []byte(content))
	e.rep.Uploaded++
	return nil
}

// recordRemote remembers how the remote file looks now.
func (e *Engine) recordRemote(entry *notes.SyncEntry, p string, content []byte) {
	entry.RemoteHash = hash(content)
	entry.RemoteSize, entry.RemoteMtime = 0, 0
	if st, err := e.Remote.Stat(p); err == nil {
		entry.RemoteSize, entry.RemoteMtime = st.Size, st.ModTime.UnixNano()
	}
}

// serializeForSync returns the text to upload for an item.
func (e *Engine) serializeForSync(it *item.Item) (string, error) {
	plain := it.Clone()
	plain.Set("encryption_applied", "0")
	plain.Set("encryption_cipher_text", "")
	if !e.info.E2EE() {
		if plain.Type() == item.TypeResource {
			plain.Set("encryption_blob_encrypted", "0")
		}
		return plain.Serialize(), nil
	}
	if plain.Type() == item.TypeResource {
		plain.Set("encryption_blob_encrypted", "1")
	}
	cipher, err := e.keys.EncryptString(plain.Serialize())
	if err != nil {
		return "", err
	}
	env := &item.Item{}
	for _, p := range plain.Props {
		v := ""
		if keepKeys[p.Key] {
			v = p.Value
		}
		env.Props = append(env.Props, item.Prop{Key: p.Key, Value: v})
	}
	env.Set("encryption_applied", "1")
	env.Set("encryption_cipher_text", cipher)
	return env.Serialize(), nil
}

// decrypt returns the plaintext item of a remote item. ok is false if the
// item is encrypted with a key that is not loaded.
func (e *Engine) decrypt(rem *item.Item) (*item.Item, bool, error) {
	if !rem.Encrypted() {
		return rem, true, nil
	}
	text, err := e.keys.DecryptString(rem.Get("encryption_cipher_text"))
	if err != nil {
		e.rep.warn("cannot decrypt %s: %v", rem.ID(), err)
		return rem, false, nil
	}
	plain, err := item.Parse(text)
	if err != nil {
		return nil, false, err
	}
	if plain.ID() != rem.ID() {
		return nil, false, fmt.Errorf("decrypted item has id %s, want %s", plain.ID(), rem.ID())
	}
	// Joplin keeps the updated_time of the envelope.
	plain.Set("updated_time", rem.Get("updated_time"))
	plain.Set("encryption_applied", "0")
	plain.Set("encryption_cipher_text", "")
	return plain, true, nil
}

// storeRemote saves a remote item locally, as Joplin's createLocal and
// updateLocal do.
func (e *Engine) storeRemote(rem *item.Item, p string, raw []byte) error {
	plain, _, err := e.decrypt(rem)
	if err != nil {
		return err
	}
	if !plain.Encrypted() {
		if plain.Has("user_updated_time") && plain.Get("user_updated_time") == "" {
			plain.Set("user_updated_time", plain.Get("updated_time"))
		}
		if plain.Has("user_created_time") && plain.Get("user_created_time") == "" {
			plain.Set("user_created_time", plain.Get("created_time"))
		}
	}
	if err := e.Repo.Put(plain); err != nil {
		return err
	}
	entry := e.Repo.Entry(plain.ID())
	entry.SyncTime = min(rem.GetTime("updated_time"), e.Repo.Now())
	entry.Force = false
	e.recordRemote(entry, p, raw)
	return nil
}

// conflict handles a local change whose remote copy changed too.
func (e *Engine) conflict(local, rem *item.Item, raw []byte) error {
	p := item.SystemPath(local.ID())
	if local.Type() != item.TypeNote {
		// Notebooks and attachments: the remote copy wins.
		return e.storeRemote(rem, p, raw)
	}
	remPlain, ok, err := e.decrypt(rem)
	if err != nil {
		return err
	}
	if local.Get("is_conflict") == "1" {
		// A conflict copy is uploaded anyway if it is newer.
		if local.GetTime("updated_time") > rem.GetTime("updated_time") {
			e.Repo.Entry(local.ID()).SyncTime = rem.GetTime("updated_time")
			return e.uploadOne(local)
		}
		return e.storeRemote(rem, p, raw)
	}
	if ok && remPlain.Title == local.Title && remPlain.Body == local.Body {
		// Only other fields differ: take the remote copy, no conflict copy.
		return e.storeRemote(rem, p, raw)
	}
	if _, err := e.Repo.ConflictCopy(local, local.ID()); err != nil {
		return err
	}
	e.rep.Conflicts++
	return e.storeRemote(rem, p, raw)
}

// conflictRemoteDeleted handles a local change to an item that was deleted
// remotely.
func (e *Engine) conflictRemoteDeleted(local *item.Item) error {
	if local.Type() == item.TypeNote {
		if _, err := e.Repo.ConflictCopy(local, ""); err != nil {
			return err
		}
		e.rep.Conflicts++
	}
	e.rep.DeletedLocal++
	return e.Repo.Remove(local.ID())
}

// delta applies the remote changes.
func (e *Engine) delta(ctx context.Context) error {
	stats, err := e.Remote.List("")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, s := range stats {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := path.Base(s.Path)
		if s.IsDir || !item.IsSystemPath(name) {
			continue
		}
		id := item.PathToID(name)
		seen[id] = true
		if err := e.deltaOne(id, s); err != nil {
			return fmt.Errorf("syncer: %s: %w", name, err)
		}
	}
	// Joplin checks that info.json is still there after each delta page.
	if !e.Remote.Exists(infoPath) {
		return ErrFailSafe
	}
	return e.applyRemoteDeletes(seen)
}

func (e *Engine) deltaOne(id string, s remote.Stat) error {
	entry := e.Repo.State.Sync[id]
	if entry != nil && entry.RemoteHash != "" && entry.RemoteSize == s.Size && entry.RemoteMtime == s.ModTime.UnixNano() {
		return nil
	}
	raw, err := e.Remote.Get(s.Path)
	if errors.Is(err, remote.ErrNotFound) {
		return nil // removed while listing; the next sync sees the delete
	}
	if err != nil {
		return err
	}
	h := hash(raw)
	if entry != nil && entry.RemoteHash == h {
		entry.RemoteSize, entry.RemoteMtime = s.Size, s.ModTime.UnixNano()
		return nil
	}
	rem, err := item.Parse(string(raw))
	if err != nil || rem.ID() != id {
		e.rep.warn("skipped %s: malformed item", s.Path)
		return nil
	}
	t := rem.Type()
	if !syncedTypes[t] {
		e.rep.warn("skipped %s: unknown item type %d", s.Path, t)
		return nil
	}
	if t == item.TypeMasterKey {
		return e.legacyMasterKey(rem, entry, s, h)
	}
	local := e.Repo.Get(id)
	if local != nil && rem.GetTime("updated_time") <= local.GetTime("updated_time") {
		entry = e.Repo.Entry(id)
		entry.RemoteHash, entry.RemoteSize, entry.RemoteMtime = h, s.Size, s.ModTime.UnixNano()
		return nil
	}
	if local != nil && local.Get("is_locked") == "1" && rem.Get("is_locked") == "" && !rem.Encrypted() {
		// Joplin: a locked note that an old client saved without is_locked
		// keeps the local copy, which goes up again.
		e.Repo.Entry(id).Force = true
		return nil
	}
	if err := e.storeRemote(rem, s.Path, raw); err != nil {
		return err
	}
	e.rep.Downloaded++
	return nil
}

// legacyMasterKey adds a master key that came as an item (type 9), if it
// is new. Existing keys are never updated from items.
func (e *Engine) legacyMasterKey(rem *item.Item, entry *notes.SyncEntry, s remote.Stat, h string) error {
	id := rem.ID()
	if _, ok := e.Repo.State.MasterKeys[id]; !ok {
		m, _ := strconv.Atoi(rem.Get("encryption_method"))
		if plain, err := e2ee.DecryptMasterKey(e2ee.Method(m), rem.GetText("content"), e.Password); err == nil {
			e.Repo.State.MasterKeys[id] = plain
			e.keys.Add(id, plain)
		}
	}
	entry = e.Repo.Entry(id)
	entry.RemoteHash, entry.RemoteSize, entry.RemoteMtime = h, s.Size, s.ModTime.UnixNano()
	return nil
}

// applyRemoteDeletes deletes the local items whose remote file is gone.
func (e *Engine) applyRemoteDeletes(seen map[string]bool) error {
	var gone []string
	known := 0
	for id, s := range e.Repo.State.Sync {
		if s.RemoteHash == "" {
			continue // never seen on the target
		}
		known++
		if !seen[id] {
			gone = append(gone, id)
		}
	}
	if known >= wipeMinimum && float64(len(gone)) >= wipeFraction*float64(known) {
		return ErrFailSafe
	}
	sort.Strings(gone)
	var folders []string
	for _, id := range gone {
		it := e.Repo.Get(id)
		if it != nil && it.Type() == item.TypeFolder {
			folders = append(folders, id)
			continue
		}
		if it == nil {
			delete(e.Repo.State.Sync, id)
			continue
		}
		if err := e.Repo.Remove(id); err != nil {
			return err
		}
		e.rep.DeletedLocal++
	}
	// Notes left in a deleted notebook become conflicts, as in Joplin.
	for _, id := range folders {
		for _, c := range e.Repo.Children(id) {
			if c.Type() != item.TypeNote {
				continue
			}
			cc := c.Clone()
			cc.Set("is_conflict", "1")
			if err := e.Repo.Put(cc); err != nil {
				return err
			}
		}
		if err := e.Repo.Remove(id); err != nil {
			return err
		}
		e.rep.DeletedLocal++
	}
	return nil
}

// fetchBlobs downloads the attachments whose content is missing or old.
func (e *Engine) fetchBlobs(ctx context.Context) error {
	for _, it := range e.Repo.All() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if it.Type() != item.TypeResource || it.Encrypted() {
			continue
		}
		id := it.ID()
		entry := e.Repo.Entry(id)
		blobTime := it.GetInt("blob_updated_time")
		if e.Repo.HasBlob(id) && entry.BlobTime == blobTime {
			continue
		}
		if e.Repo.HasBlob(id) && e.Repo.NeedsUpload(it) {
			continue // a local blob that is waiting to go up
		}
		data, err := e.Remote.Get(resourceDir + "/" + id)
		if errors.Is(err, remote.ErrNotFound) {
			continue // not there yet; the Dropbox daemon may still be writing it
		}
		if err != nil {
			return err
		}
		if e2ee.IsEncrypted(string(data[:min(5, len(data))])) {
			data, err = e.keys.DecryptBytes(string(data))
			if err != nil {
				e.rep.warn("cannot decrypt attachment %s: %v", id, err)
				continue
			}
		}
		if err := e.Repo.PutBlob(id, data); err != nil {
			return err
		}
		entry.BlobTime = blobTime
	}
	return nil
}

// importConflictedCopies turns the Dropbox conflicted copies of notes into
// conflict notes, and deletes the copies.
func (e *Engine) importConflictedCopies(ctx context.Context) error {
	stats, err := e.Remote.List("")
	if err != nil {
		return err
	}
	for _, s := range stats {
		if err := ctx.Err(); err != nil {
			return err
		}
		m := conflictedCopy.FindStringSubmatch(path.Base(s.Path))
		if s.IsDir || m == nil {
			continue
		}
		raw, err := e.Remote.Get(s.Path)
		if err != nil {
			continue
		}
		rem, err := item.Parse(string(raw))
		if err != nil || rem.ID() != m[1] {
			e.rep.warn("conflicted copy %s: not a valid item, left alone", s.Path)
			continue
		}
		if rem.Type() != item.TypeNote {
			e.rep.warn("conflicted copy %s: not a note, left alone", s.Path)
			continue
		}
		plain, ok, err := e.decrypt(rem)
		if err != nil || !ok {
			e.rep.warn("conflicted copy %s: cannot decrypt, left alone", s.Path)
			continue
		}
		orig := e.Repo.Get(m[1])
		if orig == nil || orig.Title != plain.Title || orig.Body != plain.Body {
			// The original id is kept even if the original is gone, so the
			// copy is uploaded and no device loses the edit.
			if _, err := e.Repo.ConflictCopy(plain, m[1]); err != nil {
				return err
			}
			e.rep.Conflicts++
		}
		if err := e.Remote.Delete(s.Path); err != nil {
			return err
		}
	}
	return nil
}

// SetupTarget makes dir an empty version 3 Joplin sync target. dir must be
// empty or hold no info.json.
func SetupTarget(dir *remote.Dir) error {
	if dir.Exists(infoPath) || dir.Exists(".sync/version.txt") {
		return errors.New("syncer: the folder already is a sync folder")
	}
	for _, d := range []string{resourceDir, "locks", "temp", ".sync"} {
		if err := dir.Mkdir(d); err != nil {
			return err
		}
	}
	if err := dir.Put(".sync/version.txt", []byte("2")); err != nil {
		return err
	}
	return dir.Put(infoPath, NewInfo().Bytes())
}

// EnableE2EE makes a new master key under the password, writes it to
// info.json, turns encryption on and marks every item for upload, so the
// next sync uploads everything encrypted.
func (e *Engine) EnableE2EE(now int64) error {
	e.Repo.Mu.Lock()
	defer e.Repo.Mu.Unlock()
	raw, err := e.Remote.Get(infoPath)
	if err != nil {
		return err
	}
	in, err := ParseInfo(raw)
	if err != nil {
		return err
	}
	if err := in.CheckCanSync(); err != nil {
		return err
	}
	if in.E2EE() {
		return errors.New("syncer: encryption is already on")
	}
	plain, content, err := e2ee.NewMasterKeyContent(e.Password)
	if err != nil {
		return err
	}
	mk := e2ee.MasterKey{
		ID: notes.NewID(), CreatedTime: now, UpdatedTime: now, SourceApplication: notes.SourceApplication,
		EncryptionMethod: e2ee.KeyV1, Content: content,
	}
	if err := in.AddMasterKey(mk, now); err != nil {
		return err
	}
	if err := e.Remote.Put(infoPath, in.Bytes()); err != nil {
		return err
	}
	e.Repo.State.MasterKeys[mk.ID] = plain
	for _, s := range e.Repo.State.Sync {
		s.Force = true
	}
	e.Repo.State.SyncInfo = string(in.Bytes())
	return e.Repo.SaveState()
}
