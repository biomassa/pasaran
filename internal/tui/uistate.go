package tui

// This file keeps what the user had open across restarts: the open note, its mode, the
// focus, the open notebooks of the tree, and the cursor and the scroll of each note. It
// is in the encrypted store of the sync folder, like the notes.

// notePos is the remembered place in a note: the edit cursor and the view anchor.
type notePos struct {
	Row int `json:"r,omitempty"`
	Col int `json:"c,omitempty"`
	Top int `json:"t,omitempty"`
	Sub int `json:"s,omitempty"`
}

// uiState is the UI state of the store.
type uiState struct {
	Open     string             `json:"open,omitempty"`
	Edit     bool               `json:"edit,omitempty"`
	FocusDoc bool               `json:"focus_doc,omitempty"`
	Expanded []string           `json:"expanded,omitempty"`
	Pos      map[string]notePos `json:"pos,omitempty"`
}

// rememberPos records the place of a note document.
func (m *Model) rememberPos(d *doc) {
	if d == nil || d.noteID == "" {
		return
	}
	row, col := d.editRow, d.editCol
	if d == m.doc && m.mode == modeEdit {
		row, col = d.buf.Row, d.buf.Col
	}
	m.notePos[d.noteID] = notePos{Row: row, Col: col, Top: d.top, Sub: d.sub}
}

// applyPos gives a new note document its remembered place.
func (m *Model) applyPos(d *doc) {
	if p, ok := m.notePos[d.noteID]; ok {
		n := len(d.buf.Lines)
		d.editRow = max(0, min(p.Row, n-1))
		d.editCol = max(0, p.Col)
		d.top, d.sub = max(0, min(p.Top, n-1)), max(0, p.Sub)
	}
}

// saveUI writes the UI state to the store. Notes that are gone lose their place.
func (m *Model) saveUI() {
	if !m.notesMode() {
		return
	}
	m.rememberPos(m.doc)
	st := uiState{
		Open:     m.doc.noteID,
		FocusDoc: m.focus == focusDoc,
		Expanded: m.nt.Expanded(),
		Pos:      m.notePos,
	}
	st.Edit = st.Open != "" && m.mode == modeEdit
	defer m.lockRepo()()
	for id := range m.notePos {
		if m.nb.Repo.Get(id) == nil {
			delete(m.notePos, id)
		}
	}
	if err := m.nb.Repo.Store().SaveUI(&st); err != nil {
		m.status("could not save the open note and the tree: "+err.Error(), true)
	}
}

// loadUI restores the UI state of the store at the start.
func (m *Model) loadUI() {
	var st uiState
	unlock := m.lockRepo()
	err := m.nb.Repo.Store().LoadUI(&st)
	unlock()
	if err != nil { // no state yet, or unreadable: start fresh
		return
	}
	if st.Pos != nil {
		m.notePos = st.Pos
	}
	m.nt.SetExpanded(st.Expanded)
	if st.Open != "" && m.itemTitle(st.Open) != "" {
		m.openNote(st.Open)
		if m.doc.noteID == st.Open && st.Edit {
			m.enterEdit(nil)
		}
	}
	m.focus = focusTree
	if st.FocusDoc && m.doc.noteID != "" {
		m.focus = focusDoc
	}
}
