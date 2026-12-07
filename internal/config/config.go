// Package config reads and writes the pasaran settings.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Config is the content of the config file.
type Config struct {
	Theme        string `toml:"theme"`          // the theme kept in the theme picker (T)
	DefaultMode  string `toml:"default_mode"`   // "conventional" or "vim"
	ImageMaxRows int    `toml:"image_max_rows"` // maximum image height in rows
	Images       string `toml:"images"`         // "auto", "on", or "off"
	TabWidth     int    `toml:"tab_width"`      // indent unit in spaces
	SidebarWidth int    `toml:"sidebar_width"`  // sidebar width in columns
	// SidebarSort is the sort mode of the sidebar: "title", "updated", or "created".
	SidebarSort string `toml:"sidebar_sort"`
	// SidebarSortDesc is the direction of the sort: true is descending.
	SidebarSortDesc bool `toml:"sidebar_sort_desc"`
	// AttachmentCleanupDays is how many days an attachment that no note links stays,
	// before pasaran deletes it at start. 0 turns the cleanup off.
	AttachmentCleanupDays int `toml:"attachment_cleanup_days"`
	// SyncDir is the Joplin sync folder, "" before the first start.
	SyncDir string `toml:"sync_dir"`
}

// Defaults returns the settings of a missing config file.
func Defaults() Config {
	return Config{
		Theme:        "default",
		DefaultMode:  "conventional",
		ImageMaxRows: 20,
		Images:       "auto",
		TabWidth:     4,
		SidebarWidth: 30,
		SidebarSort:  "title",

		AttachmentCleanupDays: 10,
	}
}

// validate replaces a bad value with its default.
func (c *Config) validate() {
	d := Defaults()
	if c.Theme == "" {
		c.Theme = d.Theme
	}
	if c.DefaultMode != "conventional" && c.DefaultMode != "vim" {
		c.DefaultMode = d.DefaultMode
	}
	if c.Images != "auto" && c.Images != "on" && c.Images != "off" {
		c.Images = d.Images
	}
	if c.ImageMaxRows < 1 {
		c.ImageMaxRows = d.ImageMaxRows
	}
	if c.TabWidth < 1 {
		c.TabWidth = d.TabWidth
	}
	switch c.SidebarSort {
	case "title", "updated", "created":
	default:
		c.SidebarSort, c.SidebarSortDesc = d.SidebarSort, d.SidebarSortDesc
	}
	if c.SidebarWidth < 1 {
		c.SidebarWidth = d.SidebarWidth
	}
	if c.AttachmentCleanupDays < 0 {
		c.AttachmentCleanupDays = d.AttachmentCleanupDays
	}
}

// Path returns the config file location (~/.config/pasaran/config.toml).
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pasaran", "config.toml"), nil
}

// ThemeDir returns the directory of the theme files.
func ThemeDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pasaran", "themes"), nil
}

// Load reads the config file. A missing file gives the defaults. A missing or bad key
// gives its default.
func Load() (Config, error) {
	c := Defaults()
	p, err := Path()
	if err != nil {
		return c, err
	}
	// Decoding into the defaults keeps the default of each key that the file does not set.
	if _, err := toml.DecodeFile(p, &c); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Defaults(), fmt.Errorf("reading %s: %w", p, err)
	}
	c.validate()
	return c, nil
}

// SaveTheme writes the theme into the config file and keeps the other keys.
func SaveTheme(name string) error { return saveKey("theme", name) }

// SaveSidebarWidth writes the sidebar width into the config file and keeps the other keys.
func SaveSidebarWidth(w int) error { return saveKey("sidebar_width", int64(w)) }

// SaveSidebarSort writes the sort mode and direction of the sidebar into the config file and
// keeps the other keys.
func SaveSidebarSort(mode string, desc bool) error {
	return saveKeys(map[string]any{"sidebar_sort": mode, "sidebar_sort_desc": desc})
}

// SaveSyncDir writes the sync folder into the config file and keeps the other keys.
func SaveSyncDir(dir string) error { return saveKey("sync_dir", dir) }

// saveKey writes one key.
func saveKey(key string, val any) error { return saveKeys(map[string]any{key: val}) }

// saveKeys reads the file as it is, sets the keys, and writes the file.
func saveKeys(kv map[string]any) error {
	p, err := Path()
	if err != nil {
		return err
	}
	m := map[string]any{}
	if _, err := toml.DecodeFile(p, &m); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading %s: %w", p, err)
	}
	for k, v := range kv {
		m[k] = v
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(m); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	// The file has no secrets, so it is readable by all.
	return os.WriteFile(p, buf.Bytes(), 0o644)
}
