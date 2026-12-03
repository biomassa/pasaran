package tui

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/biomassa/pasaran/internal/buffer"
)

// doc is one open document: a note, the image viewer of a resource, or the empty pane.
type doc struct {
	buf   *buffer.Buffer // the text, with LF line ends and without the final line end
	image bool           // the image viewer of a resource: the pane shows the picture
	// editRow and editCol are the cursor of the last edit session. View mode moves the
	// buffer cursor for the search, so the edit position needs its own place.
	editRow, editCol int
	// The view starts at line top, at row sub of the rows of its unit (see relayout). off
	// is a scroll request in rows that relayout carries out, and toEnd asks for the end.
	top, sub, off int
	toEnd         bool

	// A Joplin note: noteID is its id, or "" for a new note that has no
	// text yet and goes into the notebook newIn.
	noteID, newIn, noteTitle string
	readonly                 bool   // a locked or undecrypted note
	roLabel                  string // why it is read-only, for the pane title
	// resID is the Joplin resource of the image viewer (image is true); its title is
	// in noteTitle.
	resID string
}

// isNote reports whether the document is a Joplin note.
func (d *doc) isNote() bool { return d.noteID != "" || d.newIn != "" }

// imageExt lists the file extensions of the images that the ctrl+p picker shows.
var imageExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

func isImage(path string) bool { return imageExt[strings.ToLower(filepath.Ext(path))] }

// title returns the title of the note or the resource, "" for the empty pane.
func (d *doc) title() string {
	if d.resID != "" {
		return d.noteTitle
	}
	if d.isNote() {
		if d.noteTitle == "" {
			return "(untitled)"
		}
		return d.noteTitle
	}
	return ""
}

// blankDoc returns the empty pane: no note open.
func blankDoc() *doc { return &doc{buf: buffer.New("")} }

// errText makes a short text of a file system error.
func errText(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}
