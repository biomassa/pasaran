package notes

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/biomassa/pasaran/internal/joplin/item"
	"github.com/biomassa/pasaran/internal/joplin/store"
)

func newRepo(t *testing.T) (*Repo, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "s")
	st, err := store.Create(dir, "pw")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Open(st)
	if err != nil {
		t.Fatal(err)
	}
	clock := int64(1_800_000_000_000)
	r.Now = func() int64 { return clock }
	return r, dir
}

func TestCreateEditReload(t *testing.T) {
	r, dir := newRepo(t)
	f, err := r.CreateFolder("", "Top")
	if err != nil {
		t.Fatal(err)
	}
	sub, _ := r.CreateFolder(f.ID(), "Sub")
	n, err := r.CreateNote(sub.ID(), "Title\nwith newline", "body")
	if err != nil {
		t.Fatal(err)
	}
	if n.Title != "Title with newline" {
		t.Fatalf("title %q", n.Title)
	}
	before := r.Get(n.ID()).GetTime("updated_time")
	if err := r.UpdateNote(n.ID(), "New", "new body"); err != nil {
		t.Fatal(err)
	}
	if r.Get(n.ID()).GetTime("updated_time") <= before {
		t.Fatal("updated_time must increase")
	}
	if !r.NeedsUpload(r.Get(n.ID())) {
		t.Fatal("new note must need upload")
	}

	r.Store().Close()
	st, err := store.Open(dir, "pw")
	if err != nil {
		t.Fatal(err)
	}
	r2, err := Open(st)
	if err != nil {
		t.Fatal(err)
	}
	got := r2.Get(n.ID())
	if got == nil || got.Title != "New" || got.Body != "new body" || got.ParentID() != sub.ID() {
		t.Fatalf("reloaded %+v", got)
	}
	if got.Get("source_application") != SourceApplication || got.Type() != item.TypeNote {
		t.Fatal("fields")
	}
}

func TestMoveRules(t *testing.T) {
	r, _ := newRepo(t)
	a, _ := r.CreateFolder("", "A")
	b, _ := r.CreateFolder(a.ID(), "B")
	n, _ := r.CreateNote(a.ID(), "n", "")
	if err := r.Move(a.ID(), b.ID()); err == nil {
		t.Fatal("moving a notebook into its child must fail")
	}
	if err := r.Move(n.ID(), ""); err == nil {
		t.Fatal("a note needs a notebook")
	}
	if err := r.Move(n.ID(), b.ID()); err != nil || r.Get(n.ID()).ParentID() != b.ID() {
		t.Fatal(err)
	}
}

func TestTrashRestoreDeleteForever(t *testing.T) {
	r, _ := newRepo(t)
	a, _ := r.CreateFolder("", "A")
	b, _ := r.CreateFolder(a.ID(), "B")
	n, _ := r.CreateNote(b.ID(), "n", "")
	if err := r.Trash(a.ID()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a.ID(), b.ID(), n.ID()} {
		if r.Get(id).GetInt("deleted_time") == 0 {
			t.Fatalf("%s not trashed", id)
		}
	}
	if err := r.Restore(n.ID()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a.ID(), b.ID(), n.ID()} {
		if r.Get(id).GetInt("deleted_time") != 0 {
			t.Fatalf("%s not restored", id)
		}
	}
	r.Entry(n.ID()).SyncTime = 5 // pretend it was synced
	if err := r.DeleteForever(a.ID()); err != nil {
		t.Fatal(err)
	}
	if r.Get(a.ID()) != nil || r.Get(n.ID()) != nil {
		t.Fatal("items remain")
	}
	if len(r.State.Deleted) != 1 || r.State.Deleted[0].ID != n.ID() {
		t.Fatalf("deleted %+v", r.State.Deleted)
	}
}

func TestLockedNoteIsReadOnly(t *testing.T) {
	r, _ := newRepo(t)
	f, _ := r.CreateFolder("", "A")
	n, _ := r.CreateNote(f.ID(), "n", "")
	c := n.Clone()
	c.Set("is_locked", "1")
	r.Put(c)
	if err := r.UpdateNote(n.ID(), "x", "y"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("got %v", err)
	}
}

func TestAttach(t *testing.T) {
	r, _ := newRepo(t)
	res, err := r.Attach("/tmp/My [pic].PNG", []byte{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if res.Get("mime") != "image/png" || res.Get("file_extension") != "png" || res.GetInt("size") != 3 {
		t.Fatalf("%+v", res.Props)
	}
	if ResourceLink(res) != "![My pic.PNG](:/"+res.ID()+")" {
		t.Fatal(ResourceLink(res))
	}
	b, err := r.Blob(res.ID())
	if err != nil || len(b) != 3 {
		t.Fatal(err)
	}
}

func TestEditIsNewerThanSyncTime(t *testing.T) {
	r, _ := newRepo(t)
	f, _ := r.CreateFolder("", "A")
	n, _ := r.CreateNote(f.ID(), "n", "")
	// The last download came from a device whose clock is ahead.
	r.Entry(n.ID()).SyncTime = r.Now() + 60_000
	if err := r.UpdateNote(n.ID(), "n", "edit"); err != nil {
		t.Fatal(err)
	}
	if !r.NeedsUpload(r.Get(n.ID())) {
		t.Fatal("a local edit must always need upload")
	}
}

func TestCleanAttachments(t *testing.T) {
	r, _ := newRepo(t)
	clock := int64(1_800_000_000_000)
	r.Now = func() int64 { return clock }
	day := 24 * time.Hour
	f, _ := r.CreateFolder("", "A")
	used, _ := r.Attach("used.png", []byte("u"))
	trashed, _ := r.Attach("trashed.png", []byte("t"))
	gone, _ := r.Attach("gone.png", []byte("g"))
	again, _ := r.Attach("again.png", []byte("a"))
	r.CreateNote(f.ID(), "n", ResourceLink(used))
	tn, _ := r.CreateNote(f.ID(), "t", ResourceLink(trashed))
	r.Trash(tn.ID())
	r.Entry(gone.ID()).SyncTime = 5 // it is on the target: the delete must go up
	// The first run starts the clock of the unused ones.
	if n, err := r.CleanAttachments(10 * day); n != 0 || err != nil {
		t.Fatalf("first run: %d %v", n, err)
	}
	if len(r.State.Unused) != 2 {
		t.Fatalf("unused %v", r.State.Unused)
	}
	clock += (9 * day).Milliseconds()
	r.CreateNote(f.ID(), "late", "<img src=\":/"+again.ID()+"\">") // linked again
	if n, _ := r.CleanAttachments(10 * day); n != 0 {
		t.Fatalf("too early: %d", n)
	}
	clock += (day + time.Minute).Milliseconds() // the repo clock ran a few ms ahead
	if n, err := r.CleanAttachments(10 * day); n != 1 || err != nil {
		t.Fatalf("after the wait: %d %v", n, err)
	}
	if r.Get(gone.ID()) != nil || r.HasBlob(gone.ID()) {
		t.Fatal("the unused resource remains")
	}
	for _, it := range []*item.Item{used, trashed, again} {
		if r.Get(it.ID()) == nil {
			t.Fatalf("%s deleted", it.Title)
		}
	}
	if len(r.State.Deleted) != 1 || r.State.Deleted[0].ID != gone.ID() || len(r.State.Unused) != 0 {
		t.Fatalf("deleted %+v unused %v", r.State.Deleted, r.State.Unused)
	}
	// A note that cannot be decrypted can link anything: no cleanup.
	lost, _ := r.Attach("lost.png", []byte("l"))
	enc := tn.Clone()
	enc.Set("encryption_applied", "1")
	r.Put(enc)
	clock += (100 * day).Milliseconds()
	r.CleanAttachments(10 * day)
	clock += (100 * day).Milliseconds()
	if n, _ := r.CleanAttachments(10 * day); n != 0 || r.Get(lost.ID()) == nil {
		t.Fatal("cleaned with an encrypted note")
	}
}
