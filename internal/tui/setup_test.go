package tui

import (
	"charm.land/lipgloss/v2"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/biomassa/pasaran/internal/config"
)

// copyTree copies the files of src into dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		out := filepath.Join(dst, rel)
		if fi.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		f, err := os.Create(out)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(f, in)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// fixtureHome makes a home with ~/Dropbox/Apps/Joplin, a copy of the
// fixture sync folder (password test123).
func fixtureHome(t *testing.T) (home, target string) {
	t.Helper()
	home = t.TempDir()
	target = filepath.Join(home, "Dropbox", "Apps", "Joplin")
	copyTree(t, "../joplin/testdata/target", target)
	return home, target
}

func TestDropboxRoots(t *testing.T) {
	home := t.TempDir()
	if r := dropboxRoots(home); len(r) != 0 {
		t.Fatalf("roots %v", r)
	}
	biz := filepath.Join(home, "Work Box")
	os.MkdirAll(biz, 0o755)
	os.MkdirAll(filepath.Join(home, "Library", "CloudStorage", "Dropbox-Personal"), 0o755)
	os.MkdirAll(filepath.Join(home, "Dropbox"), 0o755)
	os.MkdirAll(filepath.Join(home, ".dropbox"), 0o755)
	os.WriteFile(filepath.Join(home, ".dropbox", "info.json"),
		[]byte(`{"business":{"path":"`+biz+`"}}`), 0o644)
	got := dropboxRoots(home)
	want := []string{biz, filepath.Join(home, "Library", "CloudStorage", "Dropbox-Personal"), filepath.Join(home, "Dropbox")}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("roots %v", got)
	}
}

func TestFindAndCheckTargets(t *testing.T) {
	home, target := fixtureHome(t)
	os.MkdirAll(filepath.Join(home, "Dropbox", "Apps", "Other"), 0o755)
	got := findTargets(cloud{name: "Dropbox", root: filepath.Join(home, "Dropbox")})
	if len(got) != 1 || got[0] != target {
		t.Fatalf("targets %v", got)
	}
	if e := checkTarget(target); e != "" {
		t.Fatal(e)
	}
	other := filepath.Join(home, "Dropbox", "Apps", "Other")
	if e := checkTarget(other); e != "not a Joplin sync folder: "+other {
		t.Fatal(e)
	}
	newer := filepath.Join(home, "newer")
	os.MkdirAll(newer, 0o755)
	os.WriteFile(filepath.Join(newer, "info.json"), []byte(`{"version":3,"appMinVersion":"9.0.0"}`), 0o644)
	if e := checkTarget(newer); e != "this folder needs a newer Joplin (9.0.0)" {
		t.Fatal(e)
	}
}

func TestUnlock(t *testing.T) {
	_, target := fixtureHome(t)
	data := t.TempDir()
	if _, err := Unlock(target, data, "nope", false); err == nil || err.Error() != "wrong password" {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(StoreDir(data, target)); err == nil {
		t.Fatal("a wrong password must not make a store")
	}
	n, err := Unlock(target, data, "test123", false)
	if err != nil {
		t.Fatal(err)
	}
	if n.Engine == nil || n.FolderMissing || n.Watch == nil {
		t.Fatalf("%+v", n)
	}
	if _, err := Unlock(target, data, "test123", false); err == nil || err.Error() != "another pasaran has this sync folder open" {
		t.Fatalf("got %v", err)
	}
	if _, err := n.Engine.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	n.Repo.Store().Close()

	// The store needs the same password, and works with the folder gone.
	if _, err := Unlock(target, data, "nope", false); err == nil || err.Error() != "wrong password" {
		t.Fatalf("got %v", err)
	}
	os.RemoveAll(target)
	n, err = Unlock(target, data, "test123", false)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Repo.Store().Close()
	if !n.FolderMissing || n.Engine != nil {
		t.Fatalf("%+v", n)
	}
	if len(n.Repo.All()) == 0 {
		t.Fatal("the local copy is empty")
	}
}

// drive sends key presses to the app and runs the commands it returns,
// except quit and the ones that block.
func drive(t *testing.T, a *App, keys ...string) {
	t.Helper()
	for _, k := range keys {
		var msg tea.Msg = keyOf(k)
		if len(k) > 1 && !strings.Contains(k, "+") && !isKeyName(k) {
			msg = nil
			for _, r := range k {
				a.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
		}
		if msg == nil {
			continue
		}
		_, cmd := a.Update(msg)
		if a.busy && cmd != nil {
			a.Update(cmd()) // the unlock
		}
	}
}

func isKeyName(s string) bool {
	switch s {
	case "enter", "esc", "tab", "backspace", "up", "down", "left", "right", "space":
		return true
	}
	return false
}

func TestNewEncryptedFolderFlow(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "Dropbox", "Apps"), 0o755)
	var saved string
	a := NewApp(AppOptions{
		Options:     Options{Config: config.Defaults()},
		DataDir:     t.TempDir(),
		Home:        home,
		SaveSyncDir: func(d string) error { saved = d; return nil },
	})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if a.scr != scrPicker || len(a.pickerRows()) != 3 {
		t.Fatalf("screen %v rows %v", a.scr, a.pickerRows())
	}
	drive(t, a, "down", "down", "enter", "Notes", "enter")
	want := filepath.Join(home, "Dropbox", "Apps", "Notes")
	if a.scr != scrEncrypt || saved != want {
		t.Fatalf("screen %v saved %q err %q", a.scr, saved, a.err)
	}
	drive(t, a, "y", "pw1", "enter", "pw2", "enter")
	if a.err != "the passwords differ" {
		t.Fatalf("err %q", a.err)
	}
	drive(t, a, "pw1", "enter", "pw1", "enter")
	if a.main == nil {
		t.Fatalf("not unlocked: %q", a.err)
	}
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !strings.Contains(a.View().Content, "no notebooks · A makes one") {
		t.Fatal("the notes view is not shown")
	}
	a.main.nb.Repo.Store().Close()
	raw, _ := os.ReadFile(filepath.Join(want, "info.json"))
	if !strings.Contains(string(raw), `"e2ee"`) || !strings.Contains(string(raw), "masterKeys") {
		t.Fatalf("info.json %s", raw)
	}
	if e := checkPassword(want, "pw1"); e != nil {
		t.Fatal(e)
	}
	if e := checkPassword(want, "pw2"); e == nil {
		t.Fatal("wrong password accepted")
	}
}

func TestPickExistingFolderFlow(t *testing.T) {
	home, target := fixtureHome(t)
	var saved string
	a := NewApp(AppOptions{
		Options:     Options{Config: config.Defaults()},
		DataDir:     t.TempDir(),
		Home:        home,
		SaveSyncDir: func(d string) error { saved = d; return nil },
	})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if r := a.pickerRows(); r[0] != "Joplin · Dropbox" {
		t.Fatalf("rows %v", r)
	}
	if !strings.Contains(a.View().Content, "found: Dropbox") {
		t.Fatal("no cloud header")
	}
	drive(t, a, "enter")
	if saved != target || a.scr != scrPassword {
		t.Fatalf("saved %q screen %v", saved, a.scr)
	}
	drive(t, a, "bad", "enter")
	if a.err != "wrong password" || a.main != nil {
		t.Fatalf("err %q", a.err)
	}
	drive(t, a, "test123", "enter")
	if a.main == nil {
		t.Fatalf("not unlocked: %q", a.err)
	}
	a.main.nb.Repo.Store().Close()
}

func TestMissingFolderFromConfig(t *testing.T) {
	home := t.TempDir()
	cfg := config.Defaults()
	cfg.SyncDir = filepath.Join(home, "gone")
	a := NewApp(AppOptions{Options: Options{Config: cfg}, DataDir: t.TempDir(), Home: home})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if a.scr != scrPassword || !strings.Contains(a.View().Content, "the sync folder is missing: ~/gone") {
		t.Fatal("no missing-folder warning")
	}
	drive(t, a, "x", "enter")
	if !strings.HasPrefix(a.err, "the sync folder is missing") {
		t.Fatalf("err %q", a.err)
	}
}

func TestNoCloudHeader(t *testing.T) {
	a := NewApp(AppOptions{Options: Options{Config: config.Defaults()}, DataDir: t.TempDir(), Home: t.TempDir()})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !strings.Contains(a.View().Content, "no cloud folder found") {
		t.Fatal("no header")
	}
}

// TestCloudRoots checks the OneDrive and Nextcloud search, from their config files and from
// the usual folders.
func TestCloudRoots(t *testing.T) {
	home := t.TempDir()
	od := filepath.Join(home, "od")
	nc := filepath.Join(home, "nc")
	os.MkdirAll(od, 0o755)
	os.MkdirAll(nc, 0o755)
	os.MkdirAll(filepath.Join(home, ".config", "onedrive"), 0o755)
	os.WriteFile(filepath.Join(home, ".config", "onedrive", "config"), []byte("# x\nsync_dir = \"~/od\"\n"), 0o644)
	os.MkdirAll(filepath.Join(home, ".config", "Nextcloud"), 0o755)
	os.WriteFile(filepath.Join(home, ".config", "Nextcloud", "nextcloud.cfg"),
		[]byte("[Accounts]\n0\\Folders\\1\\localPath="+nc+"/\n0\\Folders\\1\\paused=false\n"), 0o644)
	if r := onedriveRoots(home); len(r) != 1 || r[0] != od {
		t.Fatalf("onedrive %v", r)
	}
	if r := nextcloudRoots(home); len(r) != 1 || r[0] != nc {
		t.Fatalf("nextcloud %v", r)
	}
	os.MkdirAll(filepath.Join(home, "OneDrive"), 0o755)
	os.MkdirAll(filepath.Join(home, "Nextcloud"), 0o755)
	if r := onedriveRoots(home); len(r) != 2 || r[1] != filepath.Join(home, "OneDrive") {
		t.Fatalf("onedrive %v", r)
	}
	if r := nextcloudRoots(home); len(r) != 2 || r[1] != filepath.Join(home, "Nextcloud") {
		t.Fatalf("nextcloud %v", r)
	}
}

// writeTarget makes a minimal sync folder: findTargets needs only info.json.
func writeTarget(t *testing.T, dir string) {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "info.json"), []byte(`{"version":3}`), 0o644)
}

func TestSeveralClouds(t *testing.T) {
	home := t.TempDir()
	writeTarget(t, filepath.Join(home, "Dropbox", "Apps", "Joplin"))
	writeTarget(t, filepath.Join(home, "OneDrive", "Apps", "Joplin"))
	writeTarget(t, filepath.Join(home, "Nextcloud", "Notes"))
	writeTarget(t, filepath.Join(home, "Nextcloud", "Apps", "NotThis")) // Nextcloud: top level only
	sync := filepath.Join(home, "Sync")
	writeTarget(t, filepath.Join(sync, "J"))
	var saved string
	a := NewApp(AppOptions{Options: Options{Config: config.Defaults()}, DataDir: t.TempDir(), Home: home,
		SaveSyncDir: func(d string) error { saved = d; return nil }})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	want := "Joplin · Dropbox|Joplin · OneDrive|Notes · Nextcloud|other cloud folder…|enter a path…|new sync folder…"
	if got := strings.Join(a.pickerRows(), "|"); got != want {
		t.Fatalf("rows %q", got)
	}
	if !strings.Contains(a.View().Content, "found: Dropbox, OneDrive, Nextcloud") {
		t.Fatal("header")
	}
	// other cloud folder…: its sync folders join the list, with the path as the label.
	drive(t, a, "down", "down", "down", "enter", "~/Sync", "enter")
	if got := a.pickerRows()[3]; got != "J · ~/Sync" {
		t.Fatalf("row %q", got)
	}
	if !strings.Contains(a.View().Content, "found: Dropbox, OneDrive, Nextcloud, ~/Sync") {
		t.Fatal("header with the typed folder")
	}
	// new sync folder…: the cloud list, then the name.
	a.cur = len(a.pickerRows()) - 1
	drive(t, a, "enter")
	if a.scr != scrCloud || strings.Join(a.cloudRows(), "|") != "Dropbox · ~/Dropbox/Apps|OneDrive · ~/OneDrive/Apps|Nextcloud · ~/Nextcloud|~/Sync|a path…" {
		t.Fatalf("screen %v rows %q", a.scr, a.cloudRows())
	}
	drive(t, a, "esc")
	if a.scr != scrPicker {
		t.Fatal("esc")
	}
	a.cur = len(a.pickerRows()) - 1
	drive(t, a, "enter", "down", "down", "enter")
	if !strings.Contains(a.View().Content, "name of the new folder: ") {
		t.Fatal("Nextcloud prompt")
	}
	drive(t, a, "New", "enter")
	if saved != filepath.Join(home, "Nextcloud", "New") || a.scr != scrEncrypt {
		t.Fatalf("saved %q err %q", saved, a.err)
	}
}

func TestNarrowTreeKeepsSyncState(t *testing.T) {
	home, _ := fixtureHome(t)
	a := NewApp(AppOptions{Options: Options{Config: config.Defaults()}, DataDir: t.TempDir(), Home: home, SaveSyncDir: func(string) error { return nil }})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	drive(t, a, "enter", "test123", "enter")
	defer a.main.nb.Repo.Store().Close()
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	a.main.nt.SetSort("updated", true)
	a.main.nt.Extra = "synced 12:52"
	if v := a.View().Content; !strings.Contains(v, "synced 12:52") || strings.Contains(v, "updated ↓") {
		t.Fatal("the narrow label must keep the sync state")
	}
}

func TestNotesPaneGap(t *testing.T) {
	home, _ := fixtureHome(t)
	a := NewApp(AppOptions{Options: Options{Config: config.Defaults()}, DataDir: t.TempDir(), Home: home, SaveSyncDir: func(string) error { return nil }})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	drive(t, a, "enter", "test123", "enter")
	m := a.main
	defer m.nb.Repo.Store().Close()
	rep, err := m.nb.Engine.Sync(t.Context())
	a.Update(syncDoneMsg{rep, err})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	m.openNote(m.nt.Current()) // a notebook: no note
	m.nt.Expand(m.nt.Current())
	m.refreshTree()
	// Click the third row: Top, Child, Hello note.
	a.Update(tea.MouseClickMsg{X: 3, Y: 1 + 1 + 2, Button: tea.MouseLeft})
	if it := m.nb.Repo.Get(m.nt.Current()); it == nil || it.Title != "Hello note" {
		t.Fatalf("clicked %q", m.nt.Current())
	}
	m.openNote(m.nt.Current())
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	lines := screenLines(a.main)
	if strings.Trim(lines[1], " │") != "" || !strings.Contains(lines[2], "Top") {
		t.Fatalf("tree rows:\n%s", strings.Join(lines[:8], "\n"))
	}
	if !strings.Contains(lines[2], "Hello note") {
		t.Fatalf("note text must start on row 2:\n%s", strings.Join(lines[:8], "\n"))
	}
}

func TestRepeatedTitleHidden(t *testing.T) {
	home, _ := fixtureHome(t)
	a := NewApp(AppOptions{Options: Options{Config: config.Defaults()}, DataDir: t.TempDir(), Home: home, SaveSyncDir: func(string) error { return nil }})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	drive(t, a, "enter", "test123", "enter")
	m := a.main
	defer m.nb.Repo.Store().Close()
	rep, err := m.nb.Engine.Sync(t.Context())
	a.Update(syncDoneMsg{rep, err})
	var nb string
	for _, it := range m.nb.Repo.All() {
		if it.Title == "Top" {
			nb = it.ID()
		}
	}
	m.nb.Repo.Mu.Lock()
	n, err := m.nb.Repo.CreateNote(nb, "linker", "linker\n\n## links / names sources")
	m.nb.Repo.Mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	m.openNote(n.ID())
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	lines := screenLines(m)
	if !strings.Contains(lines[0], " linker ") {
		t.Fatalf("the border must show the title: %q", lines[0])
	}
	count := 0
	for _, l := range lines[1 : len(lines)-1] { // the border and the status line name the note
		count += strings.Count(l, "linker")
	}
	if count != 1 {
		t.Fatalf("title shows %d times:\n%s", count, strings.Join(lines[:8], "\n"))
	}
	m.enterEdit(nil)
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	lines = screenLines(m)
	count = 0
	for _, l := range lines[1 : len(lines)-1] {
		count += strings.Count(l, "linker")
	}
	if count != 1 || !strings.Contains(lines[0], " linker · saved ") {
		t.Fatalf("edit mode:\n%s", strings.Join(lines[:8], "\n"))
	}
	// The cursor skips the hidden lines 2 and 3, down and up.
	b := m.doc.buf
	for _, want := range []int{1, 4} {
		drive(t, a, "down")
		if b.Row != want {
			t.Fatalf("down: row %d, want %d", b.Row, want)
		}
	}
	drive(t, a, "up")
	if b.Row != 1 {
		t.Fatalf("up: row %d, want 1", b.Row)
	}
}

func TestNoteChipTitle(t *testing.T) {
	home, _ := fixtureHome(t)
	a := NewApp(AppOptions{Options: Options{Config: config.Defaults()}, DataDir: t.TempDir(), Home: home, SaveSyncDir: func(string) error { return nil }})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	drive(t, a, "enter", "test123", "enter")
	m := a.main
	defer m.nb.Repo.Store().Close()
	rep, err := m.nb.Engine.Sync(t.Context())
	a.Update(syncDoneMsg{rep, err})
	var nb string
	for _, it := range m.nb.Repo.All() {
		if it.Title == "Top" {
			nb = it.ID()
		}
	}
	m.nb.Repo.Mu.Lock()
	n, err := m.nb.Repo.CreateNote(nb, strings.Repeat("long title ", 10), "body")
	m.nb.Repo.Mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	m.openNote(n.ID())
	m.enterEdit(nil)
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	top := screenLines(m)[0]
	if !strings.Contains(top, "… · saved ") || lipgloss.Width(top) != 80 {
		t.Fatalf("long title: %q", top)
	}
	m.doc.buf.SetLine(0, []rune("# "))
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	if top := screenLines(m)[0]; !strings.Contains(top, " untitled · unsaved ") {
		t.Fatalf("empty title: %q", top)
	}
}

func TestAttachmentCleanupAtStart(t *testing.T) {
	home, _ := fixtureHome(t)
	a := NewApp(AppOptions{Options: Options{Config: config.Defaults()}, DataDir: t.TempDir(), Home: home, SaveSyncDir: func(string) error { return nil }})
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	drive(t, a, "enter", "test123", "enter")
	m := a.main
	defer m.nb.Repo.Store().Close()
	r := m.nb.Repo
	r.Mu.Lock()
	old, _ := r.Attach("old.png", []byte("o"))
	fresh, _ := r.Attach("fresh.png", []byte("f"))
	r.State.Unused = map[string]int64{old.ID(): r.Now() - (11 * 24 * time.Hour).Milliseconds()}
	r.Mu.Unlock()
	rep, err := m.nb.Engine.Sync(t.Context())
	a.Update(syncDoneMsg{rep, err})
	if r.Get(old.ID()) != nil || r.Get(fresh.ID()) == nil {
		t.Fatal("wrong attachments deleted")
	}
	if m.msg != "removed 1 unused attachment" {
		t.Fatalf("status %q", m.msg)
	}
	// The next sync deletes it on the target too.
	if _, err := m.nb.Engine.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{old.ID() + ".md", ".resource/" + old.ID()} {
		if m.nb.Engine.Remote.Exists(f) {
			t.Fatalf("%s is still on the target", f)
		}
	}
	if !m.nb.Engine.Remote.Exists(".resource/" + fresh.ID()) {
		t.Fatal("the used attachment is not on the target")
	}
	// Only once per start.
	r.State.Unused[fresh.ID()] = 1
	a.Update(syncDoneMsg{rep, err})
	if r.Get(fresh.ID()) == nil {
		t.Fatal("the cleanup ran twice")
	}
}

func TestTwoFoldersOfOneCloud(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, "Dropbox (Work)")
	writeTarget(t, filepath.Join(home, "Dropbox", "Apps", "Joplin"))
	writeTarget(t, filepath.Join(work, "Apps", "Joplin"))
	writeTarget(t, filepath.Join(home, "Nextcloud", "Notes"))
	os.MkdirAll(filepath.Join(home, ".dropbox"), 0o755)
	os.WriteFile(filepath.Join(home, ".dropbox", "info.json"), []byte(`{"business":{"path":"`+work+`"}}`), 0o644)
	os.Symlink(filepath.Join(home, "Nextcloud"), filepath.Join(home, "nc-link")) // not a second folder
	a := NewApp(AppOptions{Options: Options{Config: config.Defaults()}, DataDir: t.TempDir(), Home: home})
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	want := "Joplin · Dropbox ~/Dropbox (Work)|Joplin · Dropbox ~/Dropbox|Notes · Nextcloud"
	if got := strings.Join(a.pickerRows()[:3], "|"); got != want {
		t.Fatalf("rows %q", got)
	}
	if _, lines, _ := a.content(); !strings.Contains(lines[0], "found: Dropbox ~/Dropbox (Work), Dropbox ~/Dropbox, Nextcloud") {
		t.Fatalf("header %q", lines[0])
	}
	if got := strings.Join(a.cloudRows(), "|"); got != "Dropbox · ~/Dropbox (Work)/Apps|Dropbox · ~/Dropbox/Apps|Nextcloud · ~/Nextcloud|a path…" {
		t.Fatalf("cloud rows %q", got)
	}
}
