package tui

import (
	"errors"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/biomassa/pasaran/internal/joplin/item"
	"github.com/biomassa/pasaran/internal/markdown"
)

// placedImage is an image row that the terminal shows: the image id and the width in cells.
type placedImage struct {
	id   uint32
	cols int
}

// imagePath returns the file of an image reference. A relative path starts at the directory
// of the document. A remote URL gives ok=false. The tilde is not special.
func (m *Model) imagePath(ref string) (string, bool) {
	l := strings.ToLower(ref)
	if ref == "" || strings.HasPrefix(l, "http:") || strings.HasPrefix(l, "https:") || strings.HasPrefix(l, "data:") {
		return "", false
	}
	ref = unescape(ref)
	if filepath.IsAbs(ref) {
		return filepath.Clean(ref), true
	}
	dir := "."
	if m.doc.abs != "" {
		dir = filepath.Dir(m.doc.abs)
	}
	return filepath.Join(dir, ref), true
}

// maxImageRows is the largest height of an image: the setting, or the pane in the viewer.
func (m *Model) maxImageRows() int {
	if m.doc.image {
		return m.textH()
	}
	return m.cfg.ImageMaxRows
}

// imageSize is the LayoutOpts.ImageSize function. It starts the load of an image that is
// not decoded yet, one time per file.
func (m *Model) imageSize(ref markdown.ImageRef) (cols, rows int, ok bool) {
	img := m.opts.Images
	if img == nil {
		return 0, 0, false
	}
	key, ok := m.imgKey(ref.Path)
	if !ok {
		return 0, 0, false
	}
	return m.sizeOf(key)
}

// sizeOf returns the size of an image in cells. key is a file path or a resource key
// (see imgKey). The image loads in the background.
func (m *Model) sizeOf(key string) (cols, rows int, ok bool) {
	img := m.opts.Images
	cols, rows, ok = img.Size(key, m.bodyW(), m.maxImageRows())
	if !ok && !m.imgTried[key] {
		m.imgTried[key] = true
		m.cmd(m.loadImage(key))
	}
	return cols, rows, ok
}

// ---- Joplin resources ----

// resPrefix starts the image key of a Joplin resource: "res:<id>". The image of a
// resource is decrypted in memory only; it never goes to a file.
const resPrefix = "res:"

// The reasons why a resource image does not show.
var (
	errResMissing    = errors.New("no such resource")
	errNotDownloaded = errors.New("the resource is not downloaded yet")
	errResEncrypted  = errors.New("the resource is encrypted")
)

// resourceID returns the id of a Joplin link ":/<id>", or ok=false.
func resourceID(ref string) (string, bool) {
	id, ok := strings.CutPrefix(ref, ":/")
	if !ok {
		return "", false
	}
	id, _, _ = strings.Cut(id, "#")
	if len(id) != 32 {
		return "", false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return "", false
		}
	}
	return id, true
}

// imgKey returns the key of an image reference for the image cache: "res:<id>" for a
// Joplin resource in notes mode, else the file path. ok=false for a remote URL.
func (m *Model) imgKey(ref string) (string, bool) {
	if m.notesMode() {
		if id, ok := resourceID(ref); ok {
			return resPrefix + id, true
		}
	}
	return m.imagePath(ref)
}

// loadImage starts the load of an image: a file, or the blob of a resource.
func (m *Model) loadImage(key string) tea.Cmd {
	img := m.opts.Images
	id, ok := strings.CutPrefix(key, resPrefix)
	if !ok || !m.notesMode() {
		return img.Load(key)
	}
	repo := m.nb.Repo
	return img.LoadBytes(key, func() ([]byte, error) {
		repo.Mu.Lock()
		defer repo.Mu.Unlock()
		it := repo.Get(id)
		switch {
		case it == nil || it.Type() != item.TypeResource:
			return nil, errResMissing
		case it.Encrypted():
			return nil, errResEncrypted
		case !repo.HasBlob(id):
			return nil, errNotDownloaded
		}
		return repo.Blob(id)
	})
}

// imageNote is the LayoutOpts.ImageNote function: why a resource image does not show.
func (m *Model) imageNote(ref markdown.ImageRef) string {
	if m.opts.Images == nil {
		return ""
	}
	key, ok := m.imgKey(ref.Path)
	if !ok || !strings.HasPrefix(key, resPrefix) {
		return ""
	}
	switch err := m.imgErr[key]; {
	case err == nil:
		return ""
	case errors.Is(err, errNotDownloaded):
		return " (not downloaded yet)"
	case errors.Is(err, errResMissing):
		return " (missing)"
	}
	return " (cannot show)"
}

// refreshResources runs after a sync. A resource image loads again when its blob
// changed, or when it did not show: the sync may have fetched it. downloaded tells that
// the sync got items, for the images whose version is not known yet.
func (m *Model) refreshResources(downloaded bool) {
	defer m.lockRepo()()
	for k := range m.imgTried {
		id, ok := strings.CutPrefix(k, resPrefix)
		if !ok {
			continue
		}
		var ver int64
		if it := m.nb.Repo.Get(id); it != nil {
			ver = it.GetInt("blob_updated_time")
		}
		old, known := m.resVer[k]
		m.resVer[k] = ver
		_, failed := m.imgErr[k]
		if failed || old != ver || !known && downloaded {
			delete(m.imgTried, k) // an error stays until the new load reports
			if !failed && m.opts.Images != nil {
				m.opts.Images.Forget(k)
			}
		}
	}
}

// imageDocRows makes the rows of the image viewer: one image that fits the pane. Without
// graphics support, or while the image loads, it is one line of text.
func (m *Model) imageDocRows(tw, th int) []markdown.Row {
	d := m.doc
	name := "📷 " + d.title()
	key := d.abs
	if d.resID != "" {
		key = resPrefix + d.resID
	}
	if m.opts.Images != nil {
		if cols, rows, ok := m.sizeOf(key); ok && cols > 0 {
			ref := &markdown.ImageRef{Path: key}
			out := make([]markdown.Row, rows)
			for k := range out {
				out[k] = markdown.Row{Img: ref, ImgRow: k}
			}
			return out
		}
	}
	return []markdown.Row{{Pre: "  " + name}}
}

// placeImages finds the image rows in view and sends their images to the terminal. Place
// gives the transmit command one time per image and size.
func (m *Model) placeImages(tw, th int) {
	m.placed = nil
	img := m.opts.Images
	if img == nil {
		return
	}
	for i := 0; i < th && i < len(m.rows); i++ {
		r := m.rows[i]
		if r.Img == nil {
			continue
		}
		path := r.Img.Path
		if !m.doc.image || m.doc.resID == "" {
			var ok bool
			if path, ok = m.imgKey(path); !ok {
				continue
			}
		}
		cols, rows, ok := img.Size(path, markdown.BodyWidth(tw), m.maxImageRows())
		if !ok {
			continue
		}
		id, cmd := img.Place(path, cols, rows)
		m.cmd(m.afterFirstFrame(cmd))
		if id == 0 {
			continue
		}
		if m.placed == nil {
			m.placed = map[int]placedImage{}
		}
		m.placed[i] = placedImage{id, cols}
	}
}

// frameDelay is the time from the first View call until the first frame is surely on the
// screen. The renderer draws frames on a 60 Hz ticker.
const frameDelay = 100 * time.Millisecond

// afterFirstFrame makes an image transmit command wait until the first frame is on the
// screen. bubbletea writes a raw sequence at once, but it goes to the alternate screen only
// with the first frame. kitty keeps the images of the main screen and of the alternate
// screen apart, so an image that comes before the first frame does not show.
func (m *Model) afterFirstFrame(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	shown := m.shown
	return func() tea.Msg {
		for shown.Load() == 0 {
			time.Sleep(10 * time.Millisecond)
		}
		if d := time.Until(time.Unix(0, shown.Load()).Add(frameDelay)); d > 0 {
			time.Sleep(d)
		}
		return cmd()
	}
}
