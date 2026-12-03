package tui

// This file has the attachments of notes mode: Joplin links ":/<id>" to notes and
// resources, the image viewer of a resource, the open of a non-image resource with the
// system app, ctrl+p (attach a file), and the paste of an image from the clipboard.

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/biomassa/pasaran/internal/buffer"
	"github.com/biomassa/pasaran/internal/joplin/item"
	"github.com/biomassa/pasaran/internal/joplin/notes"
)

// followJoplinLink opens the target of a link ":/<id>": a note, the image viewer of an
// image resource, or another resource with the system app.
func (m *Model) followJoplinLink(id string) {
	unlock := m.lockRepo()
	it := m.nb.Repo.Get(id)
	var typ item.Type
	var title, mime string
	if it != nil {
		typ, title, mime = it.Type(), displayTitle(it), it.Get("mime")
	}
	unlock()
	switch {
	case typ == item.TypeNote:
		d, err := m.noteDoc(id)
		if err != nil {
			m.status(err.Error(), true)
			return
		}
		m.guard(func() {
			m.pushHistory()
			m.setDoc(d)
			m.focus = focusDoc
		})
	case typ == item.TypeResource && strings.HasPrefix(mime, "image/") && m.opts.Images != nil:
		d := &doc{image: true, resID: id, noteTitle: title, buf: buffer.New(""), exists: true}
		m.guard(func() {
			m.pushHistory()
			m.setDoc(d)
			m.focus = focusDoc
		})
	case typ == item.TypeResource:
		if err := m.openResource(id); err != nil {
			m.status("could not open "+title+": "+errText(err), true)
			return
		}
		m.status("opened "+title, false)
	default:
		m.status("no such note: "+id, true)
	}
}

// openResource writes the content of a resource to a file in the open directory and
// opens it with the system app. The file stays until pasaran quits.
func (m *Model) openResource(id string) error {
	unlock := m.lockRepo()
	it := m.nb.Repo.Get(id)
	var data []byte
	var err error
	switch {
	case it == nil:
		err = errResMissing
	case it.Encrypted():
		err = errResEncrypted
	case !m.nb.Repo.HasBlob(id):
		err = errNotDownloaded
	default:
		data, err = m.nb.Repo.Blob(id)
	}
	var name string
	if it != nil {
		name = resourceFileName(it)
	}
	unlock()
	if err != nil {
		return err
	}
	dir, err := m.openDirFor(id)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	open := m.opts.OpenURL
	if open == nil {
		open = openURL
	}
	return open(path)
}

// resourceFileName is the file name of a resource for the system app: its title without
// path parts, with the file extension of the resource if the title has none.
func resourceFileName(it *item.Item) string {
	name := strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 {
			return '_'
		}
		return r
	}, it.Title)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		name = it.ID()
	}
	if ext := it.Get("file_extension"); ext != "" && !strings.Contains(ext, "/") &&
		!strings.EqualFold(filepath.Ext(name), "."+ext) {
		name += "." + ext
	}
	return name
}

// openDirFor returns a new directory for one opened resource, inside the open
// directory of this run. Each open gets its own directory, so that a file name never
// overwrites a file that an app still has open.
func (m *Model) openDirFor(id string) (string, error) {
	if m.openDir == "" {
		base, err := openBase()
		if err != nil {
			return "", err
		}
		dir, err := os.MkdirTemp(base, "run-")
		if err != nil {
			return "", err
		}
		m.openDir = dir
	}
	return os.MkdirTemp(m.openDir, id[:min(8, len(id))]+"-")
}

// openBase returns the directory for the opened resources: $XDG_RUNTIME_DIR/pasaran,
// which is in memory on Linux, or a pasaran directory of the user in the temp directory.
// It must be a directory of this user with mode 0700, not a symlink.
func openBase() (string, error) {
	var base string
	if rt := os.Getenv("XDG_RUNTIME_DIR"); rt != "" && filepath.IsAbs(rt) {
		base = filepath.Join(rt, "pasaran")
	} else {
		base = filepath.Join(os.TempDir(), fmt.Sprintf("pasaran-%d", os.Getuid()))
	}
	if err := os.Mkdir(base, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	st, err := os.Lstat(base)
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode().Perm() != 0o700 {
		return "", fmt.Errorf("%s is not a private folder", base)
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Getuid() {
		return "", fmt.Errorf("%s belongs to another user", base)
	}
	return base, nil
}

// removeOpenDir deletes the files that openResource wrote.
func (m *Model) removeOpenDir() {
	if m.openDir != "" {
		os.RemoveAll(m.openDir)
		m.openDir = ""
	}
}

// ---- attach ----

// isPDF reports whether a file name is a PDF file.
func isPDF(name string) bool { return strings.EqualFold(filepath.Ext(name), ".pdf") }

// attachFile stores a file as a new resource of the open note and puts the link below
// the cursor line.
func (m *Model) attachFile(path string) {
	m.attachDir = filepath.Dir(path)
	name := filepath.Base(path)
	data, err := os.ReadFile(path)
	if err != nil {
		m.status("could not attach "+name+": "+errText(err), true)
		return
	}
	if err := m.attachData(name, data); err != nil {
		m.status("could not attach "+name+": "+errText(err), true)
	}
}

// attachData stores data as a new resource named name and links it from the open note
// below the cursor line.
func (m *Model) attachData(name string, data []byte) error {
	unlock := m.lockRepo()
	res, err := m.nb.Repo.Attach(name, data)
	unlock()
	if err != nil {
		return err
	}
	m.insertBelow(notes.ResourceLink(res))
	m.status("attached "+name, false)
	return nil
}

// ---- paste an image ----

// clipImageMsg is an image from the clipboard. doc is the document of the paste.
type clipImageMsg struct {
	doc  *doc
	data []byte
	ext  string
	err  error
}

// clipTypes are the image types a paste takes, in the order of preference, with the
// file extension of each.
var clipTypes = []struct{ mime, ext string }{
	{"image/png", "png"}, {"image/jpeg", "jpg"}, {"image/gif", "gif"}, {"image/webp", "webp"},
}

// clipTimeout limits each run of a clipboard tool.
const clipTimeout = 3 * time.Second

// pasteImageCmd asks the system clipboard for an image. If it has none, or no clipboard
// tool is there, the text of the clipboard comes as for a plain paste.
func (m *Model) pasteImageCmd() tea.Cmd {
	d := m.doc
	return func() tea.Msg {
		data, ext, err := readClipImage()
		if err == nil && data == nil {
			return tea.ReadClipboard()
		}
		return clipImageMsg{doc: d, data: data, ext: ext, err: err}
	}
}

// pastedImage puts an image from the clipboard into the note it was pasted in, if that
// note is still open in edit mode.
func (m *Model) pastedImage(msg clipImageMsg) {
	if msg.doc != m.doc || m.mode != modeEdit {
		return
	}
	if msg.err != nil {
		m.status("could not paste the image: "+errText(msg.err), true)
		return
	}
	name := "pasted-" + time.Now().Format("2006-01-02-150405") + "." + msg.ext
	if err := m.attachData(name, msg.data); err != nil {
		m.status("could not paste the image: "+errText(err), true)
	}
}

// readClipImage reads an image from the system clipboard: with wl-paste on Wayland,
// xclip on X11, osascript on macOS. data is nil when the clipboard has no image or no
// tool can read it.
func readClipImage() (data []byte, ext string, err error) {
	run := func(name string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), clipTimeout)
		defer cancel()
		return exec.CommandContext(ctx, name, args...).Output()
	}
	pick := func(list []byte) (mime, ext string) {
		have := map[string]bool{}
		for _, l := range strings.Split(string(list), "\n") {
			have[strings.TrimSpace(l)] = true
		}
		for _, t := range clipTypes {
			if have[t.mime] {
				return t.mime, t.ext
			}
		}
		return "", ""
	}
	has := func(name string) bool { _, e := exec.LookPath(name); return e == nil }
	switch {
	case runtime.GOOS == "darwin":
		out, e := run("osascript", "-e", "the clipboard as «class PNGf»")
		if e != nil {
			return nil, "", nil // no PNG in the clipboard
		}
		return decodeAppleData(out)
	case os.Getenv("WAYLAND_DISPLAY") != "" && has("wl-paste"):
		list, e := run("wl-paste", "--list-types")
		if e != nil {
			return nil, "", nil // an empty clipboard
		}
		mime, ext := pick(list)
		if mime == "" {
			return nil, "", nil
		}
		data, err = run("wl-paste", "--no-newline", "--type", mime)
		return data, ext, err
	case os.Getenv("DISPLAY") != "" && has("xclip"):
		list, e := run("xclip", "-selection", "clipboard", "-t", "TARGETS", "-o")
		if e != nil {
			return nil, "", nil
		}
		mime, ext := pick(list)
		if mime == "" {
			return nil, "", nil
		}
		data, err = run("xclip", "-selection", "clipboard", "-t", mime, "-o")
		return data, ext, err
	}
	return nil, "", nil
}

// decodeAppleData decodes the osascript output «data PNGf89504E47…» to the bytes.
func decodeAppleData(out []byte) ([]byte, string, error) {
	s := strings.TrimSpace(string(out))
	s, ok := strings.CutPrefix(s, "«data PNGf")
	if !ok {
		return nil, "", nil
	}
	s = strings.TrimSuffix(s, "»")
	data, err := hex.DecodeString(s)
	if err != nil {
		return nil, "", err
	}
	return data, "png", nil
}
