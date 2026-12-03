package syncer

// This test syncs pasaran and the official Joplin CLI through one sync
// folder. It is slow and needs `joplin` in PATH, so it only runs with
// PASARAN_JOPLIN_IT=1.

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/biomassa/pasaran/internal/joplin/item"
	"github.com/biomassa/pasaran/internal/joplin/notes"
)

type joplinCLI struct {
	t       *testing.T
	profile string
}

func (j joplinCLI) run(args ...string) string {
	j.t.Helper()
	cmd := exec.Command("joplin", append([]string{"--profile", j.profile}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		j.t.Fatalf("joplin %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (j joplinCLI) sync() {
	j.t.Helper()
	j.run("sync")
	j.run("e2ee", "decrypt")
}

func findNote(t *testing.T, r *notes.Repo, title string) *item.Item {
	t.Helper()
	var found *item.Item
	for _, it := range r.All() {
		if it.Type() == item.TypeNote && it.Title == title && it.Get("is_conflict") != "1" {
			if found != nil {
				t.Fatalf("two notes titled %q", title)
			}
			found = it
		}
	}
	if found == nil {
		t.Fatalf("no note titled %q", title)
	}
	return found
}

func TestWithJoplinCLI(t *testing.T) {
	if os.Getenv("PASARAN_JOPLIN_IT") != "1" {
		t.Skip("set PASARAN_JOPLIN_IT=1 to run")
	}
	if _, err := exec.LookPath("joplin"); err != nil {
		t.Skip("joplin not in PATH")
	}
	ctx := context.Background()
	tmp := t.TempDir()
	target := filepath.Join(tmp, "target")
	copyDir(t, "../testdata/target", target)

	// 1. pasaran reads what Joplin wrote.
	e, r := newEngine(t, target)
	rep, err := e.Sync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Warnings) > 0 {
		t.Fatalf("warnings: %v", rep.Warnings)
	}
	hello := findNote(t, r, "Hello note")
	if !strings.Contains(hello.Body, "Ünïcödé 🎉 emoji") {
		t.Fatalf("body %q", hello.Body)
	}
	childNote := findNote(t, r, "Child note")
	child := r.Get(childNote.ParentID())
	if child == nil || child.Title != "Child" || r.Get(child.ParentID()).Title != "Top" {
		t.Fatal("nested notebooks are wrong")
	}
	pic, _ := os.ReadFile("../testdata/pic.png")
	foundPic := false
	for _, it := range r.All() {
		if it.Type() == item.TypeResource && it.Title == "pic.png" {
			b, err := r.Blob(it.ID())
			if err != nil || !bytes.Equal(b, pic) {
				t.Fatalf("pic.png blob: %v", err)
			}
			foundPic = true
		}
	}
	if !foundPic {
		t.Fatal("pic.png not downloaded")
	}

	// 2. pasaran writes: an edit, a new note with an attachment.
	r.Mu.Lock()
	if err := r.UpdateNote(hello.ID(), "Hello note", "edited by pasaran"); err != nil {
		t.Fatal(err)
	}
	res, err := r.Attach("dot.png", pic)
	if err != nil {
		t.Fatal(err)
	}
	newNote, err := r.CreateNote(child.ID(), "From pasaran", "see "+notes.ResourceLink(res))
	if err != nil {
		t.Fatal(err)
	}
	r.Mu.Unlock()
	if _, err := e.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(target, newNote.ID()+".md"))
	if strings.Contains(string(raw), "From pasaran") || !strings.Contains(string(raw), "JED01") {
		t.Fatal("uploaded note is not encrypted")
	}

	// 3. Joplin reads what pasaran wrote.
	j := joplinCLI{t, filepath.Join(tmp, "profile")}
	j.run("config", "sync.target", "2")
	j.run("config", "sync.2.path", target)
	j.run("config", "encryption.masterPassword", fixturePassword)
	j.sync()
	j.run("use", "Top")
	if out := j.run("cat", "Hello note"); !strings.Contains(out, "edited by pasaran") {
		t.Fatalf("Joplin sees: %s", out)
	}
	j.run("use", "Child")
	if out := j.run("cat", "From pasaran"); !strings.Contains(out, "see ") {
		t.Fatalf("Joplin sees: %s", out)
	}
	// The CLI fetches attachments only in its interactive mode, so let it
	// decrypt pasaran's encrypted blob directly.
	outDir := filepath.Join(tmp, "decrypted")
	os.MkdirAll(outDir, 0o755)
	j.run("e2ee", "decrypt-file", filepath.Join(target, ".resource", res.ID()), "-o", outDir)
	outs, _ := filepath.Glob(filepath.Join(outDir, res.ID()+".*.bin*"))
	if len(outs) != 1 {
		t.Fatalf("Joplin did not decrypt the attachment: %v", outs)
	}
	if b, _ := os.ReadFile(outs[0]); !bytes.Equal(b, pic) {
		t.Fatal("Joplin's decryption of the attachment differs")
	}

	// 4. Joplin edits, pasaran reads.
	j.run("use", "Top")
	j.run("set", "Hello note", "body", "edited by joplin")
	j.run("sync")
	if _, err := e.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.Get(hello.ID()).Body; got != "edited by joplin" {
		t.Fatalf("pasaran sees %q", got)
	}

	// 5. Both edit the same note: pasaran keeps its edit as a conflict copy.
	r.Mu.Lock()
	r.UpdateNote(hello.ID(), "Hello note", "pasaran side")
	r.Mu.Unlock()
	j.run("set", "Hello note", "body", "joplin side")
	j.run("sync")
	rep, err = e.Sync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Conflicts != 1 || r.Get(hello.ID()).Body != "joplin side" {
		t.Fatalf("conflicts %d, body %q", rep.Conflicts, r.Get(hello.ID()).Body)
	}
	var copyNote *item.Item
	for _, it := range r.All() {
		if it.Get("is_conflict") == "1" {
			copyNote = it
		}
	}
	if copyNote == nil || copyNote.Body != "pasaran side" || copyNote.Get("conflict_original_id") != hello.ID() {
		t.Fatalf("conflict copy %+v", copyNote)
	}
	// Joplin gets the conflict copy, which pasaran uploads like a note.
	if _, err := e.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	j.sync()
	if !strings.Contains(j.run("ls", "-l", "-a", "-t", "n", "Conflicts"), "Hello note") &&
		!fileHasID(target, copyNote.ID()) {
		t.Fatal("the conflict copy did not reach the sync folder")
	}

	// 6. pasaran trashes a note; Joplin no longer lists it.
	r.Mu.Lock()
	if err := r.Trash(childNote.ID()); err != nil {
		t.Fatal(err)
	}
	r.Mu.Unlock()
	if _, err := e.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	j.sync()
	j.run("use", "Child")
	if out := j.run("ls"); strings.Contains(out, "Child note") {
		t.Fatalf("Joplin still lists the trashed note: %s", out)
	}

	// 7. Joplin trashes a note, then deletes it for good; pasaran follows.
	j.run("rmnote", "-f", "From pasaran")
	j.run("sync")
	if _, err := e.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.Get(newNote.ID()); got == nil || got.GetInt("deleted_time") == 0 {
		t.Fatal("pasaran did not see the note go to the trash")
	}
	j.run("rmnote", "-f", "-p", newNote.ID())
	j.run("sync")
	if _, err := e.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if r.Get(newNote.ID()) != nil {
		t.Fatal("pasaran kept a note that Joplin deleted")
	}
}

func fileHasID(dir, id string) bool {
	_, err := os.Stat(filepath.Join(dir, id+".md"))
	return err == nil
}
