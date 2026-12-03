package tui

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/biomassa/pasaran/internal/config"
	"github.com/biomassa/pasaran/internal/joplin/item"
	"github.com/biomassa/pasaran/internal/kitty"
	"github.com/biomassa/pasaran/internal/markdown"
)

// notesApp unlocks the fixture, syncs it, and returns the app and its model.
func notesApp(t *testing.T, o Options) (*App, *Model) {
	t.Helper()
	home, _ := fixtureHome(t)
	o.Config = config.Defaults()
	a := NewApp(AppOptions{Options: o, DataDir: t.TempDir(), Home: home, SaveSyncDir: func(string) error { return nil }})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	drive(t, a, "enter", "test123", "enter")
	m := a.main
	t.Cleanup(func() { m.nb.Repo.Store().Close() })
	rep, err := m.nb.Engine.Sync(t.Context())
	a.Update(syncDoneMsg{rep, err})
	return a, m
}

// itemByTitle finds an item of the repo.
func itemByTitle(t *testing.T, m *Model, title string) *item.Item {
	t.Helper()
	defer m.lockRepo()()
	for _, it := range m.nb.Repo.All() {
		if it.Title == title {
			return it
		}
	}
	t.Fatalf("no item %q", title)
	return nil
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestResourceID(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef"
	for ref, want := range map[string]bool{
		":/" + id:                  true,
		":/" + id + "#heading":     true,
		id:                         false,
		":/" + id[:31]:             false,
		":/" + strings.ToUpper(id): false,
		"https://x/" + id:          false,
	} {
		if got, ok := resourceID(ref); ok != want || ok && got != id {
			t.Errorf("%q: %q %v", ref, got, ok)
		}
	}
}

func TestFollowNoteLinkAndBack(t *testing.T) {
	a, m := notesApp(t, Options{})
	top := itemByTitle(t, m, "Top")
	m.nb.Repo.Mu.Lock()
	b, _ := m.nb.Repo.CreateNote(top.ID(), "target", "body of b")
	trashed, _ := m.nb.Repo.CreateNote(top.ID(), "gone", "x")
	m.nb.Repo.Trash(trashed.ID())
	src, _ := m.nb.Repo.CreateNote(top.ID(), "source", "see [b](:/"+b.ID()+")")
	m.nb.Repo.Mu.Unlock()
	m.refreshTree()
	m.openNote(src.ID())
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 20})

	// ] selects the link, enter follows it, and the tree follows.
	a.Update(keyOf("]"))
	a.Update(keyOf("enter"))
	if m.doc.noteID != b.ID() || m.nt.Current() != b.ID() {
		t.Fatalf("open %q, tree %q", m.doc.noteID, m.nt.Current())
	}
	a.Update(keyOf("backspace"))
	if m.doc.noteID != src.ID() {
		t.Fatalf("back: %q", m.doc.noteID)
	}

	m.followLink(":/" + trashed.ID())
	if m.doc.noteID != trashed.ID() {
		t.Fatal("a note in Trash must open")
	}
	missing := strings.Repeat("ab", 16)
	m.followLink(":/" + missing)
	if m.msg != "no such note: "+missing || m.doc.noteID != trashed.ID() {
		t.Fatalf("%q", m.msg)
	}
}

func TestOpenResourceAndCleanup(t *testing.T) {
	rt := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", rt)
	var opened string
	_, m := notesApp(t, Options{OpenURL: func(p string) error { opened = p; return nil }})
	res := itemByTitle(t, m, "big.txt")
	m.followLink(":/" + res.ID())
	if m.msg != "opened big.txt" {
		t.Fatalf("status %q", m.msg)
	}
	if !strings.HasPrefix(opened, filepath.Join(rt, "pasaran")+string(filepath.Separator)) || filepath.Base(opened) != "big.txt" {
		t.Fatalf("opened %q", opened)
	}
	got, err := os.ReadFile(opened)
	want, _ := m.nb.Repo.Blob(res.ID())
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("file content: %v", err)
	}
	if st, _ := os.Stat(filepath.Join(rt, "pasaran")); st.Mode().Perm() != 0o700 {
		t.Fatalf("mode %v", st.Mode())
	}
	m.Cleanup()
	if _, err := os.Stat(opened); !os.IsNotExist(err) {
		t.Fatal("the file must go at exit")
	}
}

func TestResourceImageInMemory(t *testing.T) {
	img := kitty.NewManager(8, 16)
	a, m := notesApp(t, Options{Images: img})
	pic := itemByTitle(t, m, "pic.png")
	key := resPrefix + pic.ID()
	if k, ok := m.imgKey(":/" + pic.ID()); !ok || k != key {
		t.Fatalf("key %q", k)
	}
	a.Update(m.loadImage(key)())
	if _, _, ok := img.Size(key, 40, 10); !ok {
		t.Fatalf("not loaded: %v", m.imgErr[key])
	}
	missing := strings.Repeat("cd", 16)
	a.Update(m.loadImage(resPrefix + missing)())
	if n := m.imageNote(markdown.ImageRef{Path: ":/" + missing}); n != " (missing)" {
		t.Fatalf("note %q", n)
	}
	if n := m.imageNote(markdown.ImageRef{Path: ":/" + pic.ID()}); n != "" {
		t.Fatalf("note %q", n)
	}

	// enter on the image opens the viewer; back returns.
	top := itemByTitle(t, m, "Top")
	m.nb.Repo.Mu.Lock()
	n, _ := m.nb.Repo.CreateNote(top.ID(), "with pic", "![pic.png](:/"+pic.ID()+")")
	m.nb.Repo.Mu.Unlock()
	m.refreshTree()
	m.openNote(n.ID())
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	a.Update(keyOf("]"))
	a.Update(keyOf("enter"))
	if !m.doc.image || m.doc.resID != pic.ID() {
		t.Fatal("no viewer")
	}
	a.Update(keyOf("backspace"))
	if m.doc.noteID != n.ID() {
		t.Fatal("back")
	}
}

func TestAttachAndPaste(t *testing.T) {
	a, m := notesApp(t, Options{})
	top := itemByTitle(t, m, "Top")
	m.nb.Repo.Mu.Lock()
	n, _ := m.nb.Repo.CreateNote(top.ID(), "n", "one")
	m.nb.Repo.Mu.Unlock()
	m.refreshTree()
	m.openNote(n.ID())
	m.enterEdit(&[2]int{2, 0})

	dir := t.TempDir()
	for _, f := range []string{"a.pdf", "b.png", "c.txt"} {
		os.WriteFile(filepath.Join(dir, f), pngBytes(t, 2, 2), 0o644)
	}
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	m.attachDir = dir
	m.openImagePicker()
	var names []string
	for _, e := range m.img.entries {
		names = append(names, e.name)
	}
	if strings.Join(names, ",") != "sub,a.pdf,b.png" {
		t.Fatalf("entries %v", names)
	}
	m.img.cur = 2 // a.pdf
	a.Update(keyOf("enter"))
	if m.img != nil || m.msg != "attached a.pdf" {
		t.Fatalf("status %q", m.msg)
	}
	line := string(m.doc.buf.Lines[3])
	if !strings.HasPrefix(line, "[a.pdf](:/") {
		t.Fatalf("line %q", line)
	}
	id, _ := resourceID(strings.TrimSuffix(strings.TrimPrefix(line, "[a.pdf]("), ")"))
	if it := m.nb.Repo.Get(id); it == nil || it.Get("mime") != "application/pdf" {
		t.Fatal("no resource")
	}

	a.Update(clipImageMsg{doc: m.doc, data: pngBytes(t, 3, 3), ext: "png"})
	line = string(m.doc.buf.Lines[3])
	if !strings.HasPrefix(line, "![pasted-") || !strings.Contains(line, ".png](:/") {
		t.Fatalf("line %q", line)
	}
	if !strings.HasPrefix(m.msg, "attached pasted-") {
		t.Fatalf("status %q", m.msg)
	}
}

func TestNotedRows(t *testing.T) {
	src := "x ![p](:/abc) y"
	refs := markdown.FindImages(src)
	rows := markdown.NotedRows(src, 60, map[int]string{refs[0].Start: " (missing)"})
	var b strings.Builder
	for _, c := range rows[0].Cells {
		b.WriteRune(c.R)
	}
	if b.String() != "x 📷 p (missing) y" {
		t.Fatalf("%q", b.String())
	}
}

func TestDecodeAppleData(t *testing.T) {
	d, ext, err := decodeAppleData([]byte("«data PNGf89504E47»\n"))
	if err != nil || ext != "png" || !bytes.Equal(d, []byte{0x89, 0x50, 0x4e, 0x47}) {
		t.Fatal(d, ext, err)
	}
}
