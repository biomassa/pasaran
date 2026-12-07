// Package notes is the local copy of the Joplin data: the items, their sync
// state and the master keys, kept in the encrypted store. It has the edit
// operations of the UI and the bookkeeping that the sync engine needs.
package notes

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/biomassa/pasaran/internal/joplin/item"
	"github.com/biomassa/pasaran/internal/joplin/store"
)

// SourceApplication is written into the items this program creates.
const SourceApplication = "net.cozic.joplin-cli"

// The field order of new items, as in Joplin's tables.
var (
	noteFields = []string{"id", "parent_id", "created_time", "updated_time", "is_conflict", "latitude",
		"longitude", "altitude", "author", "source_url", "is_todo", "todo_due", "todo_completed", "source",
		"source_application", "application_data", "order", "user_created_time", "user_updated_time",
		"encryption_cipher_text", "encryption_applied", "markup_language", "is_shared", "share_id",
		"conflict_original_id", "master_key_id", "user_data", "deleted_time", "is_locked",
		"extracted_resource_ids", "type_"}
	folderFields = []string{"id", "created_time", "updated_time", "user_created_time", "user_updated_time",
		"encryption_cipher_text", "encryption_applied", "parent_id", "is_shared", "share_id", "master_key_id",
		"icon", "user_data", "deleted_time", "type_"}
	resourceFields = []string{"id", "mime", "filename", "created_time", "updated_time", "user_created_time",
		"user_updated_time", "file_extension", "encryption_cipher_text", "encryption_applied",
		"encryption_blob_encrypted", "size", "is_shared", "share_id", "master_key_id", "user_data",
		"blob_updated_time", "ocr_text", "ocr_details", "ocr_status", "ocr_error", "ocr_driver_id", "is_locked",
		"type_"}
)

// SyncEntry is the sync state of one item.
type SyncEntry struct {
	// SyncTime is Joplin's sync_time: after an upload, the item's
	// updated_time; after a download, min(remote updated_time, now). Zero
	// means never synced.
	SyncTime int64 `json:"sync_time"`
	Force    bool  `json:"force,omitempty"`
	// What the remote file looked like when it was last read or written, so
	// that unchanged files are not read again.
	RemoteSize  int64  `json:"remote_size,omitempty"`
	RemoteMtime int64  `json:"remote_mtime,omitempty"`
	RemoteHash  string `json:"remote_hash,omitempty"`
	// BlobTime is the blob_updated_time of the blob that was last uploaded
	// or downloaded (resources only).
	BlobTime int64 `json:"blob_time,omitempty"`
}

// Deleted is a permanent local delete that the sync must apply remotely.
type Deleted struct {
	ID   string    `json:"id"`
	Type item.Type `json:"type"`
}

// State is the persistent state next to the items.
type State struct {
	SyncDir string `json:"sync_dir"`
	// MasterKeys holds the decrypted master keys (hex) by id.
	MasterKeys map[string]string     `json:"master_keys,omitempty"`
	Sync       map[string]*SyncEntry `json:"sync,omitempty"`
	Deleted    []Deleted             `json:"deleted,omitempty"`
	// SyncInfo is the last info.json read from the target, verbatim.
	SyncInfo string `json:"sync_info,omitempty"`
	LastSync int64  `json:"last_sync,omitempty"`
	// Unused holds the time (ms) when pasaran first saw that no note links a
	// resource, by resource id. CleanAttachments deletes the resource after a wait.
	Unused map[string]int64 `json:"unused,omitempty"`
}

// Repo is the local copy. Its methods do not lock: the UI and the sync
// engine hold Mu around every use.
type Repo struct {
	Mu    sync.Mutex
	st    *store.Store
	items map[string]*item.Item
	State State
	// Now returns the current time in milliseconds. Tests replace it.
	Now func() int64
	// lastNow makes timestamps strictly increase, so that two edits in the
	// same millisecond still look like two changes.
	lastNow int64
}

// Open loads the items and the state from an unlocked store.
func Open(st *store.Store) (*Repo, error) {
	r := &Repo{st: st, items: map[string]*item.Item{}, Now: func() int64 { return time.Now().UnixMilli() }}
	if err := st.LoadState(&r.State); err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if r.State.Sync == nil {
		r.State.Sync = map[string]*SyncEntry{}
	}
	if r.State.MasterKeys == nil {
		r.State.MasterKeys = map[string]string{}
	}
	ids, err := st.ItemIDs()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		raw, err := st.GetItem(id)
		if err != nil {
			return nil, err
		}
		it, err := item.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("notes: stored item %s: %w", id, err)
		}
		r.items[id] = it
	}
	return r, nil
}

// Store returns the underlying store.
func (r *Repo) Store() *store.Store { return r.st }

// SaveState writes the state to the store.
func (r *Repo) SaveState() error { return r.st.SaveState(&r.State) }

// now returns a timestamp later than every one it returned before.
func (r *Repo) now() int64 {
	t := r.Now()
	if t <= r.lastNow {
		t = r.lastNow + 1
	}
	r.lastNow = t
	return t
}

// NewID returns a new item id: 32 lowercase hex characters.
func NewID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Get returns an item, or nil. The caller must not change it; use Put.
func (r *Repo) Get(id string) *item.Item { return r.items[id] }

// All returns all items.
func (r *Repo) All() []*item.Item {
	out := make([]*item.Item, 0, len(r.items))
	for _, it := range r.items {
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// Put stores an item as it is, without changing its timestamps. The sync
// engine uses it for downloaded items.
func (r *Repo) Put(it *item.Item) error {
	id := it.ID()
	if err := r.st.PutItem(id, it.Serialize()); err != nil {
		return err
	}
	r.items[id] = it
	return nil
}

// Remove deletes an item locally without tracking the delete for sync.
func (r *Repo) Remove(id string) error {
	if err := r.st.DeleteItem(id); err != nil {
		return err
	}
	if err := r.st.DeleteBlob(id); err != nil {
		return err
	}
	delete(r.items, id)
	delete(r.State.Sync, id)
	return nil
}

// Entry returns the sync entry of an item, creating it if needed.
func (r *Repo) Entry(id string) *SyncEntry {
	e := r.State.Sync[id]
	if e == nil {
		e = &SyncEntry{}
		r.State.Sync[id] = e
	}
	return e
}

// touch sets the change timestamps of an item and stores it.
func (r *Repo) touch(it *item.Item) error {
	now := r.now()
	// A local change must look newer than the synced copy and the previous
	// version, or the sync would not upload it and a download could
	// overwrite it. Clocks of other devices can be ahead, and two changes
	// can fall in one millisecond.
	if e := r.State.Sync[it.ID()]; e != nil && now <= e.SyncTime {
		now = e.SyncTime + 1
	}
	if prev := it.GetTime("updated_time"); now <= prev {
		now = prev + 1
	}
	if now > r.lastNow {
		r.lastNow = now
	}
	it.SetTime("updated_time", now)
	if it.Has("user_updated_time") {
		it.SetTime("user_updated_time", now)
	}
	return r.Put(it)
}

// ErrReadOnly is returned for edits of items that this program must not
// change: locked notes and items it could not decrypt.
var ErrReadOnly = errors.New("notes: this item cannot be changed")

func (r *Repo) editable(id string, want item.Type) (*item.Item, error) {
	it := r.items[id]
	if it == nil {
		return nil, fmt.Errorf("notes: no item %s", id)
	}
	if it.Type() != want {
		return nil, fmt.Errorf("notes: item %s has type %d", id, it.Type())
	}
	if it.Encrypted() || it.Get("is_locked") == "1" {
		return nil, ErrReadOnly
	}
	return it.Clone(), nil
}

func newItem(fields []string, t item.Type, id string, now int64) *item.Item {
	it := &item.Item{HasTitle: true}
	for _, f := range fields {
		it.Props = append(it.Props, item.Prop{Key: f})
	}
	it.Set("id", id)
	it.Set("type_", fmt.Sprint(int(t)))
	for _, k := range []string{"created_time", "updated_time", "user_created_time", "user_updated_time"} {
		it.SetTime(k, now)
	}
	it.Set("encryption_applied", "0")
	it.Set("is_shared", "0")
	it.Set("deleted_time", "0")
	return it
}

// CreateNote makes a new note in a notebook.
func (r *Repo) CreateNote(parentID, title, body string) (*item.Item, error) {
	if parentID != "" {
		if p := r.items[parentID]; p == nil || p.Type() != item.TypeFolder {
			return nil, fmt.Errorf("notes: no notebook %s", parentID)
		}
	}
	now := r.now()
	it := newItem(noteFields, item.TypeNote, NewID(), now)
	it.Title = cleanTitle(title)
	it.Body = body
	it.Set("parent_id", parentID)
	for k, v := range map[string]string{
		"is_conflict": "0", "latitude": "0.00000000", "longitude": "0.00000000", "altitude": "0.0000",
		"is_todo": "0", "todo_due": "0", "todo_completed": "0", "source": "joplin",
		"source_application": SourceApplication, "markup_language": "1", "is_locked": "0",
	} {
		it.Set(k, v)
	}
	it.SetInt("order", now)
	return it, r.Put(it)
}

// CreateFolder makes a new notebook. parentID "" makes a top level notebook.
func (r *Repo) CreateFolder(parentID, title string) (*item.Item, error) {
	if parentID != "" {
		if p := r.items[parentID]; p == nil || p.Type() != item.TypeFolder {
			return nil, fmt.Errorf("notes: no notebook %s", parentID)
		}
	}
	it := newItem(folderFields, item.TypeFolder, NewID(), r.now())
	it.Title = cleanTitle(title)
	it.Set("parent_id", parentID)
	return it, r.Put(it)
}

// cleanTitle keeps a title on one line, as Joplin titles are.
func cleanTitle(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
}

// UpdateNote sets the title and body of a note. It does nothing if neither
// changed.
func (r *Repo) UpdateNote(id, title, body string) error {
	it, err := r.editable(id, item.TypeNote)
	if err != nil {
		return err
	}
	title = cleanTitle(title)
	if it.Title == title && it.Body == body {
		return nil
	}
	it.Title, it.Body = title, body
	it.HasTitle = true
	return r.touch(it)
}

// Rename sets the title of a note or notebook.
func (r *Repo) Rename(id, title string) error {
	cur := r.items[id]
	if cur == nil {
		return fmt.Errorf("notes: no item %s", id)
	}
	it, err := r.editable(id, cur.Type())
	if err != nil {
		return err
	}
	title = cleanTitle(title)
	if it.Title == title {
		return nil
	}
	it.Title = title
	it.HasTitle = true
	return r.touch(it)
}

// Move puts a note or notebook into another notebook ("" is the top level
// for notebooks).
func (r *Repo) Move(id, parentID string) error {
	cur := r.items[id]
	if cur == nil {
		return fmt.Errorf("notes: no item %s", id)
	}
	if cur.Type() == item.TypeNote && parentID == "" {
		return errors.New("notes: a note must be in a notebook")
	}
	if parentID != "" {
		p := r.items[parentID]
		if p == nil || p.Type() != item.TypeFolder {
			return fmt.Errorf("notes: no notebook %s", parentID)
		}
		for a := parentID; a != ""; a = r.parentOf(a) {
			if a == id {
				return errors.New("notes: cannot move a notebook into itself")
			}
		}
	}
	it, err := r.editable(id, cur.Type())
	if err != nil {
		return err
	}
	if it.ParentID() == parentID {
		return nil
	}
	it.Set("parent_id", parentID)
	return r.touch(it)
}

func (r *Repo) parentOf(id string) string {
	if it := r.items[id]; it != nil {
		return it.ParentID()
	}
	return ""
}

// Children returns the notes and notebooks directly in a notebook ("" for
// the top level), including trashed ones.
func (r *Repo) Children(parentID string) []*item.Item {
	var out []*item.Item
	for _, it := range r.items {
		t := it.Type()
		if (t == item.TypeNote || t == item.TypeFolder) && it.ParentID() == parentID {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// subtree returns id and everything below it.
func (r *Repo) subtree(id string) []*item.Item {
	var out []*item.Item
	var walk func(string)
	walk = func(id string) {
		it := r.items[id]
		if it == nil {
			return
		}
		out = append(out, it)
		if it.Type() == item.TypeFolder {
			for _, c := range r.Children(id) {
				walk(c.ID())
			}
		}
	}
	walk(id)
	return out
}

// Trash moves a note or notebook, with everything in it, to the trash.
func (r *Repo) Trash(id string) error {
	now := r.now()
	for _, it := range r.subtree(id) {
		if it.GetInt("deleted_time") != 0 || it.Encrypted() {
			continue
		}
		c := it.Clone()
		c.SetInt("deleted_time", now)
		if err := r.touch(c); err != nil {
			return err
		}
	}
	return nil
}

// Restore takes a note or notebook, with everything in it, out of the
// trash. A restored item whose notebook is gone, or still in the trash,
// goes back with its notebook restored too.
func (r *Repo) Restore(id string) error {
	// Restore the parents first, so the item has somewhere to go.
	for p := r.parentOf(id); p != ""; p = r.parentOf(p) {
		if pi := r.items[p]; pi != nil && pi.GetInt("deleted_time") != 0 {
			c := pi.Clone()
			c.SetInt("deleted_time", 0)
			if err := r.touch(c); err != nil {
				return err
			}
		}
	}
	for _, it := range r.subtree(id) {
		if it.GetInt("deleted_time") == 0 || it.Encrypted() {
			continue
		}
		c := it.Clone()
		c.SetInt("deleted_time", 0)
		if err := r.touch(c); err != nil {
			return err
		}
	}
	return nil
}

// DeleteForever removes a note or notebook, with everything in it, and
// records the deletes for the sync.
func (r *Repo) DeleteForever(id string) error {
	items := r.subtree(id)
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		iid := it.ID()
		e := r.State.Sync[iid]
		// Conflict copies whose original was deleted are never uploaded, and
		// items that never reached the target need no remote delete.
		if e != nil && e.SyncTime != 0 {
			r.State.Deleted = append(r.State.Deleted, Deleted{ID: iid, Type: it.Type()})
		}
		if err := r.Remove(iid); err != nil {
			return err
		}
	}
	return r.SaveState()
}

// Attach stores a file as a new resource and returns it. The caller links
// it from a note with ResourceLink.
func (r *Repo) Attach(name string, data []byte) (*item.Item, error) {
	now := r.now()
	id := NewID()
	it := newItem(resourceFields, item.TypeResource, id, now)
	it.Title = cleanTitle(filepath.Base(name))
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	if strings.ContainsAny(ext, `/\`) || strings.Contains(ext, "..") {
		ext = ""
	}
	mt := mime.TypeByExtension("." + ext)
	if mt == "" {
		mt = "application/octet-stream"
	}
	if i := strings.IndexByte(mt, ';'); i >= 0 {
		mt = mt[:i]
	}
	it.Set("mime", mt)
	it.Set("file_extension", ext)
	it.Set("encryption_blob_encrypted", "0")
	it.SetInt("size", int64(len(data)))
	it.SetInt("blob_updated_time", now)
	it.Set("ocr_status", "0")
	it.Set("is_locked", "0")
	if err := r.st.PutBlob(id, data); err != nil {
		return nil, err
	}
	return it, r.Put(it)
}

// anyID matches each text that looks like an item id.
var anyID = regexp.MustCompile(`(?i)[0-9a-f]{32}`)

// CleanAttachments deletes the resources that no note has linked for the wait, and
// records the deletes for the sync. A note in the Trash or a conflict note still links
// its resources. The clock of a resource starts when this function first sees it
// unused. It does nothing while a note or a notebook cannot be decrypted, because
// such a note can link any resource. It returns the number of deleted resources.
func (r *Repo) CleanAttachments(wait time.Duration) (int, error) {
	linked := map[string]bool{}
	var res []string
	for id, it := range r.items {
		switch it.Type() {
		case item.TypeNote, item.TypeFolder:
			if it.Encrypted() {
				return 0, nil
			}
			for _, m := range anyID.FindAllString(it.Title+"\n"+it.Body, -1) {
				linked[strings.ToLower(m)] = true
			}
		case item.TypeResource:
			res = append(res, id)
		}
	}
	if r.State.Unused == nil {
		r.State.Unused = map[string]int64{}
	}
	now, n := r.now(), 0
	keep := map[string]bool{}
	for _, id := range res {
		if linked[id] {
			continue
		}
		since, ok := r.State.Unused[id]
		if !ok {
			r.State.Unused[id] = now
			keep[id] = true
			continue
		}
		if now-since < wait.Milliseconds() {
			keep[id] = true
			continue
		}
		if e := r.State.Sync[id]; e != nil && e.SyncTime != 0 {
			r.State.Deleted = append(r.State.Deleted, Deleted{ID: id, Type: item.TypeResource})
		}
		if err := r.Remove(id); err != nil {
			r.SaveState()
			return n, err
		}
		n++
	}
	for id := range r.State.Unused {
		if !keep[id] {
			delete(r.State.Unused, id) // linked again, or gone
		}
	}
	return n, r.SaveState()
}

// ResourceLink returns the markdown that links a resource from a note.
func ResourceLink(res *item.Item) string {
	title := strings.NewReplacer("[", "", "]", "").Replace(res.Title)
	link := "[" + title + "](:/" + res.ID() + ")"
	if strings.HasPrefix(res.Get("mime"), "image/") {
		return "!" + link
	}
	return link
}

// Blob returns the content of a resource.
func (r *Repo) Blob(id string) ([]byte, error) { return r.st.GetBlob(id) }

// HasBlob reports whether the content of a resource is stored.
func (r *Repo) HasBlob(id string) bool { return r.st.HasBlob(id) }

// PutBlob stores the content of a resource.
func (r *Repo) PutBlob(id string, data []byte) error { return r.st.PutBlob(id, data) }

// NeedsUpload reports whether a local item has changes to upload.
func (r *Repo) NeedsUpload(it *item.Item) bool {
	e := r.State.Sync[it.ID()]
	return e == nil || e.SyncTime == 0 || e.Force || e.SyncTime < it.GetTime("updated_time")
}

// ConflictCopy saves a copy of a note as a conflict note: a new id,
// is_conflict=1 and conflict_original_id=originalID (which may be "" when
// the original was deleted), in the same notebook, with the timestamps of
// the copied note.
func (r *Repo) ConflictCopy(src *item.Item, originalID string) (*item.Item, error) {
	c := src.Clone()
	c.HasTitle = true
	c.Set("id", NewID())
	c.Set("is_conflict", "1")
	c.Set("conflict_original_id", originalID)
	c.Set("is_shared", "0")
	c.Set("share_id", "")
	return c, r.Put(c)
}

// IsLocalOnlyConflict reports whether a note is a conflict copy that is
// never uploaded: one whose original was deleted.
func IsLocalOnlyConflict(it *item.Item) bool {
	return it.Type() == item.TypeNote && it.Get("is_conflict") == "1" && it.Get("conflict_original_id") == ""
}
