package notetree

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func key(s string) tea.KeyPressMsg {
	switch s {
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "delete":
		return tea.KeyPressMsg{Code: tea.KeyDelete}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

func sample() []Entry {
	return []Entry{
		{ID: "a", Title: "Alpha", Notebook: true, Updated: 1},
		{ID: "b", ParentID: "a", Title: "Beta", Notebook: true, Updated: 2},
		{ID: "n1", ParentID: "a", Title: "Zed note", Updated: 3},
		{ID: "n2", ParentID: "b", Title: "Inner", Updated: 4},
		{ID: "t1", ParentID: "a", Title: "Gone", Deleted: true},
		{ID: "c1", ParentID: "a", Title: "Clash", Conflict: true},
	}
}

func rowTitles(t *Tree) []string {
	var out []string
	for _, r := range t.vis() {
		if !r.gap() { // the empty rows: see TestGaps
			out = append(out, r.n.key)
		}
	}
	return out
}

func TestCursorMovesToTopWhenFirstItemsArrive(t *testing.T) {
	tr := New()
	tr.SetEntries(nil)
	if tr.current().key != keyTrash {
		t.Fatal("an empty tree has the cursor on Trash")
	}
	tr.SetEntries(sample())
	if got := tr.Current(); got != "a" {
		t.Fatalf("cursor on %q", got)
	}
}

func TestStructure(t *testing.T) {
	tr := New()
	tr.SetEntries(sample())
	if got := strings.Join(rowTitles(tr), " "); got != "a conflicts trash" {
		t.Fatalf("rows %q", got)
	}
	tr.HandleKey(key("right"))
	// notebooks first, then notes by title
	if got := strings.Join(rowTitles(tr), " "); got != "a b n1 conflicts trash" {
		t.Fatalf("rows %q", got)
	}
}

func TestNewNoteAndTrashKeys(t *testing.T) {
	tr := New()
	tr.SetEntries(sample())
	tr.HandleKey(key("right"))
	tr.HandleKey(key("down")) // b
	tr.HandleKey(key("down")) // n1
	if a, _ := tr.HandleKey(key("a")); a.Kind != NewNote || a.ParentID != "a" {
		t.Fatalf("%+v", a)
	}
	if a, _ := tr.HandleKey(key("delete")); a.Kind != Trash || a.ID != "n1" {
		t.Fatalf("%+v", a)
	}
	tr.Select("t1")
	if a, _ := tr.HandleKey(key("a")); a.Kind != Error || a.Text != "cannot do that in Trash" {
		t.Fatalf("%+v", a)
	}
	if a, _ := tr.HandleKey(key("r")); a.Kind != Restore || a.ID != "t1" {
		t.Fatalf("%+v", a)
	}
}

// rowKeys lists the rows of the tree, with "" for an empty row.
func rowKeys(t *Tree) string {
	var out []string
	for _, r := range t.vis() {
		if r.gap() {
			out = append(out, "")
		} else {
			out = append(out, r.n.key)
		}
	}
	return strings.Join(out, ",")
}

func TestGaps(t *testing.T) {
	tr := New()
	tr.SetEntries([]Entry{
		{ID: "a", Title: "Alpha", Notebook: true},
		{ID: "n1", ParentID: "a", Title: "Note"},
		{ID: "b", Title: "Beta", Notebook: true},
	})
	tr.Expand("a")
	tr.View(30, 20, true)
	if got := rowKeys(tr); got != "a,n1,,b,,trash" {
		t.Fatalf("rows %q", got)
	}
	// The cursor jumps over an empty row, down and up.
	tr.Select("n1")
	tr.HandleKey(key("down"))
	if tr.Current() != "b" {
		t.Fatalf("down: %q", tr.Current())
	}
	tr.HandleKey(tea.KeyPressMsg{Code: tea.KeyUp})
	if tr.Current() != "n1" {
		t.Fatalf("up: %q", tr.Current())
	}
	// An empty row has no info, and a click on it does nothing.
	tr.View(30, 20, true)
	if _, ok := tr.InfoAt(2); ok || !tr.GapAt(2) || tr.RowAt(2) != "" {
		t.Fatal("the empty row has info")
	}
	tr.Click(2, false)
	if tr.Current() != "n1" {
		t.Fatalf("click on the gap: %q", tr.Current())
	}
	if tr.GapAt(1) || tr.GapAt(10) {
		t.Fatal("GapAt on an entry or below the rows")
	}
	// The filter keeps the empty rows between the top-level entries that match.
	tr.HandleKey(key("/"))
	for _, r := range "e" {
		tr.HandleKey(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if got := rowKeys(tr); got != "a,n1,,b" {
		t.Fatalf("filter rows %q", got)
	}
}
