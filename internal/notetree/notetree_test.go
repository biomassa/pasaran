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
		out = append(out, r.n.key)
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
