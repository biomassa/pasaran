package theme

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeTheme(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func resetFiles(t *testing.T) {
	t.Cleanup(func() {
		fileThemes, loadErr, themeDir = nil, nil, ""
		Apply(defaultTheme, true)
	})
}

func TestLoadFiles(t *testing.T) {
	resetFiles(t)
	dir := t.TempDir()
	writeTheme(t, filepath.Join(dir, "desk.toml"), "background = \"#101820\"\nforeground = \"#e0e0e0\"\naccent = \"#ff8800\"\n")
	writeTheme(t, filepath.Join(dir, ".#desk.toml"), "junk")
	if err := LoadFiles(dir); err != nil {
		t.Fatal(err)
	}
	if n := Names(); n[len(n)-1] != "desk" || Label("desk") != "desk (file)" || !IsFile("desk") {
		t.Fatalf("names %v", n)
	}
	Apply("desk", true)
	if Current() != "desk" || Bg() != "#101820" || Accent != "#ff8800" || chromaStyle != "" {
		t.Fatal("colors")
	}
}

func TestExampleFileLoads(t *testing.T) {
	resetFiles(t)
	dir := t.TempDir()
	raw, err := os.ReadFile("../../docs/themes/everforest-dark.toml")
	if err != nil {
		t.Fatal(err)
	}
	writeTheme(t, filepath.Join(dir, "everforest-dark.toml"), string(raw))
	if err := LoadFiles(dir); err != nil || !slices.Contains(Names(), "everforest-dark") {
		t.Fatal(err)
	}
}

func TestFileErrors(t *testing.T) {
	resetFiles(t)
	dir := t.TempDir()
	cases := map[string]string{
		"nord.toml":    "background = \"#000000\"\nforeground = \"#ffffff\"\naccent = \"#ff0000\"\n",
		"nobg.toml":    "foreground = \"#ffffff\"\naccent = \"#ff0000\"\n",
		"badhex.toml":  "background = \"#00\"\nforeground = \"#ffffff\"\naccent = \"#ff0000\"\n",
		"unknown.toml": "background = \"#000000\"\nforeground = \"#ffffff\"\naccent = \"#ff0000\"\ncolour = \"#000000\"\n",
		"syntax.toml":  "background = ",
	}
	for name, body := range cases {
		writeTheme(t, filepath.Join(dir, name), body)
	}
	err := LoadFiles(dir)
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{`"nord" is the name of a built-in theme`, "background is missing", `"#00" is not a #RRGGBB color`, `unknown key "colour"`, "syntax.toml"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	if len(fileThemes) != 0 {
		t.Fatal("broken files gave themes")
	}
}

func TestRescanKeepsBrokenAndDropsGone(t *testing.T) {
	resetFiles(t)
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.toml"), filepath.Join(dir, "b.toml")
	good := "background = \"#101010\"\nforeground = \"#eeeeee\"\naccent = \"#00ff00\"\n"
	writeTheme(t, a, good)
	writeTheme(t, b, good)
	if err := LoadFiles(dir); err != nil {
		t.Fatal(err)
	}
	writeTheme(t, a, "background = ")
	os.Remove(b)
	if err := Rescan(); err == nil {
		t.Fatal("no error")
	}
	if !IsFile("a") || IsFile("b") || findFileTheme("a").focus != "#00ff00" {
		t.Fatal("rescan")
	}
}
