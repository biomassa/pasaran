package syncer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/biomassa/pasaran/internal/joplin/item"
	"github.com/biomassa/pasaran/internal/joplin/notes"
	"github.com/biomassa/pasaran/internal/joplin/remote"
	"github.com/biomassa/pasaran/internal/joplin/store"
)

// The fixture target was written by the Joplin CLI with this password.
const fixturePassword = "test123"

func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		out := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func newEngineWithPassword(t *testing.T, target, password string) (*Engine, *notes.Repo) {
	t.Helper()
	st, err := store.Create(filepath.Join(t.TempDir(), "store"), password)
	if err != nil {
		t.Fatal(err)
	}
	r, err := notes.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	d, err := remote.NewDir(target)
	if err != nil {
		t.Fatal(err)
	}
	return &Engine{Repo: r, Remote: d, Password: password}, r
}

func newEngine(t *testing.T, target string) (*Engine, *notes.Repo) {
	return newEngineWithPassword(t, target, fixturePassword)
}

func fixtureTarget(t *testing.T) string {
	target := filepath.Join(t.TempDir(), "target")
	copyDir(t, "../testdata/target", target)
	return target
}

func mustSync(t *testing.T, e *Engine) *Report {
	t.Helper()
	rep, err := e.Sync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestReadFixture(t *testing.T) {
	e, r := newEngine(t, fixtureTarget(t))
	rep := mustSync(t, e)
	if rep.Downloaded != 6 || len(rep.Warnings) != 0 {
		t.Fatalf("%+v", rep)
	}
	n := findNote(t, r, "Hello note")
	if r.NeedsUpload(n) {
		t.Fatal("a downloaded note must not need upload")
	}
	// A second sync changes nothing.
	rep = mustSync(t, e)
	if rep.Downloaded+rep.Uploaded+rep.DeletedLocal != 0 {
		t.Fatalf("second sync: %+v", rep)
	}
}

func TestWrongPassword(t *testing.T) {
	e, _ := newEngineWithPassword(t, fixtureTarget(t), "nope")
	if _, err := e.Sync(context.Background()); !errors.Is(err, ErrPassword) {
		t.Fatalf("got %v", err)
	}
}

func TestTwoClients(t *testing.T) {
	target := fixtureTarget(t)
	a, ra := newEngine(t, target)
	b, rb := newEngine(t, target)
	mustSync(t, a)
	mustSync(t, b)

	n := findNote(t, ra, "Hello note")
	ra.UpdateNote(n.ID(), "Hello note", "from A")
	mustSync(t, a)
	mustSync(t, b)
	if got := rb.Get(n.ID()).Body; got != "from A" {
		t.Fatalf("B sees %q", got)
	}

	// Both edit: the second to sync gets a conflict copy.
	ra.UpdateNote(n.ID(), "Hello note", "A again")
	rb.UpdateNote(n.ID(), "Hello note", "B again")
	mustSync(t, a)
	rep := mustSync(t, b)
	if rep.Conflicts != 1 || rb.Get(n.ID()).Body != "A again" {
		t.Fatalf("%+v body %q", rep, rb.Get(n.ID()).Body)
	}
	mustSync(t, b) // uploads the conflict copy
	mustSync(t, a)
	conflicts := 0
	for _, it := range ra.All() {
		if it.Get("is_conflict") == "1" && it.Body == "B again" {
			conflicts++
		}
	}
	if conflicts != 1 {
		t.Fatal("A did not get B's conflict copy")
	}

	// Same title and body on both sides: no conflict copy.
	ra.UpdateNote(n.ID(), "Hello note", "same")
	rb.UpdateNote(n.ID(), "Hello note", "same")
	mustSync(t, a)
	if rep := mustSync(t, b); rep.Conflicts != 0 {
		t.Fatal("identical edits must not conflict")
	}

	// Trash and delete forever travel.
	f, _ := ra.CreateFolder("", "Doomed")
	x, _ := ra.CreateNote(f.ID(), "x", "y")
	mustSync(t, a)
	mustSync(t, b)
	if rb.Get(x.ID()) == nil {
		t.Fatal("B did not get the new note")
	}
	ra.Trash(f.ID())
	mustSync(t, a)
	mustSync(t, b)
	if rb.Get(x.ID()).GetInt("deleted_time") == 0 {
		t.Fatal("trash did not travel")
	}
	if err := ra.DeleteForever(f.ID()); err != nil {
		t.Fatal(err)
	}
	mustSync(t, a)
	mustSync(t, b)
	if rb.Get(x.ID()) != nil || rb.Get(f.ID()) != nil {
		t.Fatal("delete forever did not travel")
	}
}

func TestEditOfRemotelyDeletedNote(t *testing.T) {
	target := fixtureTarget(t)
	a, ra := newEngine(t, target)
	b, rb := newEngine(t, target)
	mustSync(t, a)
	mustSync(t, b)
	n := findNote(t, ra, "Child note")
	ra.DeleteForever(n.ID())
	mustSync(t, a)
	rb.UpdateNote(n.ID(), "Child note", "edited after delete")
	rep := mustSync(t, b)
	if rep.Conflicts != 1 || rb.Get(n.ID()) != nil {
		t.Fatalf("%+v", rep)
	}
	var c *item.Item
	for _, it := range rb.All() {
		if it.Get("is_conflict") == "1" {
			c = it
		}
	}
	if c == nil || c.Body != "edited after delete" || !notes.IsLocalOnlyConflict(c) {
		t.Fatal("expected a local conflict copy")
	}
}

func TestDropboxConflictedCopy(t *testing.T) {
	target := fixtureTarget(t)
	e, r := newEngine(t, target)
	mustSync(t, e)
	n := findNote(t, r, "Hello note")
	other := n.Clone()
	other.Body = "edit from the other laptop"
	content, err := e.serializeForSync(other)
	if err != nil {
		t.Fatal(err)
	}
	name := n.ID() + " (dingus's conflicted copy 2026-12-03).md"
	os.WriteFile(filepath.Join(target, name), []byte(content), 0o644)
	// A copy of a notebook is left alone with a warning.
	f := r.Get(n.ParentID())
	fname := f.ID() + " (conflicted copy).md"
	fc, _ := e.serializeForSync(f)
	os.WriteFile(filepath.Join(target, fname), []byte(fc), 0o644)

	rep := mustSync(t, e)
	if rep.Conflicts != 1 {
		t.Fatalf("%+v", rep)
	}
	if _, err := os.Stat(filepath.Join(target, name)); !os.IsNotExist(err) {
		t.Fatal("the conflicted copy must be deleted after import")
	}
	if _, err := os.Stat(filepath.Join(target, fname)); err != nil {
		t.Fatal("the notebook copy must be left alone")
	}
	if len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "not a note") {
		t.Fatalf("warnings %v", rep.Warnings)
	}
	found := false
	for _, it := range r.All() {
		if it.Get("is_conflict") == "1" && it.Body == "edit from the other laptop" && it.Get("conflict_original_id") == n.ID() {
			found = true
			if r.NeedsUpload(it) {
				t.Fatal("the imported copy should already be uploaded")
			}
		}
	}
	if !found {
		t.Fatal("no conflict note")
	}
}

// TestOtherCloudConflictFiles checks the conflict file names of Nextcloud and OneDrive, and
// that a file with an id prefix that is not a note with that id stays.
func TestOtherCloudConflictFiles(t *testing.T) {
	target := fixtureTarget(t)
	e, r := newEngine(t, target)
	mustSync(t, e)
	n := findNote(t, r, "Hello note")
	names := []string{
		n.ID() + " (conflicted copy dingus 2026-12-07 101010).md", // Nextcloud
		n.ID() + "-laptop-safeBackup-0001.md",                     // Linux onedrive client
		n.ID() + "-laptop.md",                                     // OneDrive, as reported
	}
	for i, name := range names {
		other := n.Clone()
		other.Body = fmt.Sprintf("edit %d", i)
		content, err := e.serializeForSync(other)
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(target, name), []byte(content), 0o644)
	}
	junk := n.ID() + "-notes.md"
	os.WriteFile(filepath.Join(target, junk), []byte("just text"), 0o644)

	rep := mustSync(t, e)
	if rep.Conflicts != 3 {
		t.Fatalf("%+v", rep)
	}
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(target, name)); !os.IsNotExist(err) {
			t.Fatalf("%s must be deleted after import", name)
		}
	}
	if _, err := os.Stat(filepath.Join(target, junk)); err != nil {
		t.Fatal("a file that is not a note must stay")
	}
	if len(rep.Warnings) != 1 || rep.Warnings[0] != "conflicted copy "+junk+": not a valid item, left alone" {
		t.Fatalf("warnings %v", rep.Warnings)
	}
	if got := r.Get(n.ID()).Body; got != n.Body {
		t.Fatalf("the note changed: %q", got)
	}
}

func TestFailSafe(t *testing.T) {
	target := fixtureTarget(t)
	e, r := newEngine(t, target)
	mustSync(t, e)
	os.Rename(filepath.Join(target, "info.json"), filepath.Join(target, "info.bak"))
	if _, err := e.Sync(context.Background()); !errors.Is(err, ErrFailSafe) {
		t.Fatalf("missing info.json: %v", err)
	}
	os.Rename(filepath.Join(target, "info.bak"), filepath.Join(target, "info.json"))

	// Make enough items, then remove almost all item files.
	f, _ := r.CreateFolder("", "Many")
	for i := 0; i < 12; i++ {
		r.CreateNote(f.ID(), "n", "")
	}
	mustSync(t, e)
	files, _ := filepath.Glob(filepath.Join(target, "*.md"))
	for _, p := range files[1:] {
		os.Remove(p)
	}
	if _, err := e.Sync(context.Background()); !errors.Is(err, ErrFailSafe) {
		t.Fatalf("wiped folder: %v", err)
	}
	if len(r.All()) < 12 {
		t.Fatal("notes were deleted")
	}
}

func TestRefusesNewerTarget(t *testing.T) {
	target := fixtureTarget(t)
	raw, _ := os.ReadFile(filepath.Join(target, "info.json"))
	os.WriteFile(filepath.Join(target, "info.json"), []byte(strings.Replace(string(raw), `"3.7.0"`, `"3.8.0"`, 1)), 0o644)
	e, _ := newEngine(t, target)
	if _, err := e.Sync(context.Background()); !errors.Is(err, ErrIncompatible) {
		t.Fatalf("got %v", err)
	}
}

func TestNewTargetAndEnableE2EE(t *testing.T) {
	target := t.TempDir()
	d, _ := remote.NewDir(target)
	if err := SetupTarget(d); err != nil {
		t.Fatal(err)
	}
	e, r := newEngineWithPassword(t, target, "pw")
	f, _ := r.CreateFolder("", "Plain")
	n, _ := r.CreateNote(f.ID(), "secret title", "secret body")
	res, _ := r.Attach("a.txt", []byte("secret blob"))
	mustSync(t, e)
	raw, _ := os.ReadFile(filepath.Join(target, n.ID()+".md"))
	if !strings.Contains(string(raw), "secret body") {
		t.Fatal("without E2EE the note is plain text")
	}

	if err := e.EnableE2EE(r.Now()); err != nil {
		t.Fatal(err)
	}
	if rep := mustSync(t, e); rep.Uploaded != 3 {
		t.Fatalf("enabling E2EE must upload everything again: %+v", rep)
	}
	for _, p := range []string{n.ID() + ".md", f.ID() + ".md", res.ID() + ".md", ".resource/" + res.ID()} {
		raw, _ := os.ReadFile(filepath.Join(target, p))
		if strings.Contains(string(raw), "secret") || !strings.Contains(string(raw), "JED01") {
			t.Fatalf("%s is not encrypted:\n%s", p, raw)
		}
	}

	// Another client with the password reads it all.
	e2, r2 := newEngineWithPassword(t, target, "pw")
	mustSync(t, e2)
	if got := r2.Get(n.ID()); got == nil || got.Body != "secret body" {
		t.Fatal("second client cannot read the note")
	}
	if b, err := r2.Blob(res.ID()); err != nil || string(b) != "secret blob" {
		t.Fatalf("second client cannot read the attachment: %v", err)
	}
}

func TestInfoKeepsUnknownKeys(t *testing.T) {
	raw := []byte("{\n\t\"version\": 3,\n\t\"future\": {\"x\": [1, 2]},\n\t\"e2ee\": {\"value\": false, \"updatedTime\": 0}\n}")
	in, err := ParseInfo(raw)
	if err != nil {
		t.Fatal(err)
	}
	in.set("e2ee", wrapped{Value: true, UpdatedTime: 5})
	out := string(in.Bytes())
	if !strings.Contains(out, `"future"`) || strings.Index(out, "future") > strings.Index(out, "e2ee") {
		t.Fatalf("unknown key lost or moved:\n%s", out)
	}
	if !in.E2EE() {
		t.Fatal("e2ee not set")
	}
}
