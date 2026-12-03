package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/biomassa/pasaran/internal/config"
	"github.com/biomassa/pasaran/internal/theme"
)

// A theme whose file was missing at the start comes back when a reload finds it.
func TestThemeReloadBringsBackWantedTheme(t *testing.T) {
	dir := t.TempDir()
	theme.LoadFiles(dir)
	t.Cleanup(func() { theme.LoadFiles(""); theme.Apply("default", true) })
	cfg := config.Defaults()
	cfg.Theme = "desk"
	theme.Apply(cfg.Theme, true)
	m := testModelOpts(t, "", 80, 20, func(o *Options) { o.Config = cfg })
	if theme.Current() != "default" {
		t.Fatal("a missing theme gives default")
	}
	os.WriteFile(filepath.Join(dir, "desk.toml"), []byte("background = \"#101820\"\nforeground = \"#e0e0e0\"\naccent = \"#ff8800\"\n"), 0o600)
	m.Update(ThemeReloadMsg{})
	if theme.Current() != "desk" || m.msg != "theme desk" {
		t.Fatalf("theme %q msg %q", theme.Current(), m.msg)
	}
	os.WriteFile(filepath.Join(dir, "desk.toml"), []byte("background = "), 0o600)
	m.Update(ThemeReloadMsg{})
	if theme.Current() != "desk" || !strings.HasPrefix(m.msg, "theme file ") || !m.msgErr {
		t.Fatalf("theme %q msg %q", theme.Current(), m.msg)
	}
	os.Remove(filepath.Join(dir, "desk.toml"))
	m.Update(ThemeReloadMsg{})
	if theme.Current() != "default" || m.msg != "theme desk not found, the theme is default" {
		t.Fatalf("theme %q msg %q", theme.Current(), m.msg)
	}
}
