package item

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRoundTripFixtureFiles(t *testing.T) {
	files, _ := filepath.Glob("../testdata/target/*.md")
	if len(files) == 0 {
		t.Fatal("no fixtures")
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		it, err := Parse(string(raw))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if it.HasTitle {
			t.Errorf("%s: encrypted item should have no title line", f)
		}
		if !it.Encrypted() {
			t.Errorf("%s: expected an encrypted item", f)
		}
		if it.ID() != PathToID(f) {
			t.Errorf("%s: id %q", f, it.ID())
		}
		if got := it.Serialize(); got != string(raw) {
			t.Errorf("%s: round trip differs:\n%q\n%q", f, got, raw)
		}
	}
}

const plainNote = "Hello note\n\n[big.txt](:/0931859fc7234888a36d36c5832b1bf9)Line one\nLine two: with colon\n\nÜnïcödé\n\nid: 17f905e752e746f8ae6696c0e389649d\nparent_id: 0e1b51fa92a04813b79d3e9b199a1dc6\ncreated_time: 2026-12-03T09:57:43.351Z\nupdated_time: 2026-12-03T09:57:56.712Z\nsource_url: a\\nb\\\\nc\nencryption_applied: 0\ntype_: 1"

func TestParseNote(t *testing.T) {
	it, err := Parse(plainNote)
	if err != nil {
		t.Fatal(err)
	}
	if it.Title != "Hello note" || it.Type() != TypeNote {
		t.Fatalf("title %q type %d", it.Title, it.Type())
	}
	wantBody := "[big.txt](:/0931859fc7234888a36d36c5832b1bf9)Line one\nLine two: with colon\n\nÜnïcödé"
	if it.Body != wantBody {
		t.Fatalf("body %q", it.Body)
	}
	if it.GetTime("updated_time") != 1796291876712 {
		t.Fatalf("updated_time %d", it.GetTime("updated_time"))
	}
	if got := it.GetText("source_url"); got != "a\nb\\nc" {
		t.Fatalf("source_url %q", got)
	}
	if it.Serialize() != plainNote {
		t.Fatal("round trip differs")
	}
}

func TestEscapeRoundTrip(t *testing.T) {
	for _, s := range []string{"", "a\nb", `a\nb`, "a\r\nb", `\\n` + "\n"} {
		if got := Unescape(Escape(s)); got != s {
			t.Errorf("%q -> %q -> %q", s, Escape(s), got)
		}
	}
}

func TestEmptyTitleAndBody(t *testing.T) {
	it := &Item{HasTitle: true, Title: "", Body: "body\n", Props: []Prop{{"id", "17f905e752e746f8ae6696c0e389649d"}, {"type_", "1"}}}
	got, err := Parse(it.Serialize())
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "" || got.Body != "body\n" {
		t.Fatalf("title %q body %q", got.Title, got.Body)
	}
}

func TestTime(t *testing.T) {
	if FormatTime(0) != "" || ParseTime("") != 0 {
		t.Fatal("zero time")
	}
	if FormatTime(1796291876712) != "2026-12-03T09:57:56.712Z" {
		t.Fatal(FormatTime(1796291876712))
	}
}

func TestRejectsBadIDs(t *testing.T) {
	if _, err := Parse("x\n\nid: ../../etc\ntype_: 1"); err == nil {
		t.Fatal("expected error for bad id")
	}
	if _, err := Parse("x\n\nid: 17f905e752e746f8ae6696c0e389649d\nfile_extension: ../x\ntype_: 4"); err == nil {
		t.Fatal("expected error for bad extension")
	}
}
