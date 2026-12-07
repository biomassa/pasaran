package theme

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Theme files are themes that the user writes, or that another program writes for them:
// each themes/NAME.toml in the config directory is the theme NAME. A program that makes
// color schemes (a desktop shell, a wallpaper tool) can fill such a file from a template
// and then send pasaran SIGUSR2, so that the new colors show at once.

// themeFile is the content of a theme file. Only background, foreground and accent must
// be set; the other colors come from them or from the default colors.
type themeFile struct {
	Background string `toml:"background"`
	Foreground string `toml:"foreground"`
	Accent     string `toml:"accent"`    // the title of the focused pane, headings, the cursor in the theme picker
	Border     string `toml:"border"`    // pane borders
	Selection  string `toml:"selection"` // the selected row, mixed with the background
	Success    string `toml:"success"`   // strings in code blocks
	Dimmed     string `toml:"dimmed"`    // secondary text
	Error      string `toml:"error"`     // errors
}

// fileTheme is a theme read from a theme file. Its name is never the name of a built-in
// theme, so it never gets a Chroma style (see chromaStyles).
type fileTheme struct {
	palette
	path string
}

var (
	// fileThemes are the themes read from theme files, sorted by file name.
	fileThemes []fileTheme
	// themeDir is the directory of the theme files, from LoadFiles. Rescan reads it
	// again, so that it finds the files that were added or fixed after the start.
	themeDir string
	// loadErr is the error of LoadFiles, for the TUI to show when it starts.
	loadErr error
)

// LoadFiles reads the theme files (*.toml) in dir. A missing dir is no error. A file
// that can't be read, or that has the name of a built-in theme, gives an error, and the
// other files are still read.
func LoadFiles(dir string) error {
	themeDir, fileThemes = dir, nil
	loadErr = Rescan()
	return loadErr
}

// LoadErr returns the error of LoadFiles.
func LoadErr() error { return loadErr }

// Rescan reads the theme files in the directory of LoadFiles again. A file that can't
// be read keeps the colors that it had: a tool may be in the middle of writing it. A file
// that is gone drops its theme.
func Rescan() error {
	if themeDir == "" {
		return nil // LoadFiles was not called
	}
	entries, err := os.ReadDir(themeDir)
	if errors.Is(err, fs.ErrNotExist) {
		fileThemes = nil
		return nil
	}
	if err != nil {
		return err
	}
	var themes []fileTheme
	var errs []error
	for _, e := range entries {
		// Editors keep lock and backup files next to the file, as ".#name.toml".
		if !strings.HasSuffix(e.Name(), ".toml") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		path := filepath.Join(themeDir, e.Name())
		p, err := readThemeFile(path)
		if err != nil {
			errs = append(errs, err)
			if old := findFileTheme(strings.TrimSuffix(e.Name(), ".toml")); old != nil {
				themes = append(themes, *old)
			}
			continue
		}
		if p.name == defaultTheme || slices.ContainsFunc(palettes, func(b palette) bool { return b.name == p.name }) {
			errs = append(errs, fmt.Errorf("theme file %s: %q is the name of a built-in theme", path, p.name))
			continue
		}
		themes = append(themes, p)
	}
	fileThemes = themes
	return errors.Join(errs...)
}

// readThemeFile reads one theme file. The file name without ".toml" is the theme name.
func readThemeFile(path string) (fileTheme, error) {
	st, err := os.Stat(path)
	if err != nil {
		return fileTheme{}, err
	}
	if !st.Mode().IsRegular() {
		return fileTheme{}, fmt.Errorf("theme file %s: not a file", path)
	}
	var f themeFile
	md, err := toml.DecodeFile(path, &f)
	if err != nil {
		return fileTheme{}, fmt.Errorf("theme file %s: %w", path, err)
	}
	if keys := md.Undecoded(); len(keys) > 0 {
		return fileTheme{}, fmt.Errorf("theme file %s: unknown key %q", path, keys[0].String())
	}
	for _, v := range []struct{ key, hex string }{{"background", f.Background}, {"foreground", f.Foreground}, {"accent", f.Accent}} {
		if v.hex == "" {
			return fileTheme{}, fmt.Errorf("theme file %s: %s is missing", path, v.key)
		}
	}
	// The required colors must be good before Mix uses them.
	for _, h := range []string{f.Background, f.Foreground, f.Accent} {
		if !isHex(h) {
			return fileTheme{}, fmt.Errorf("theme file %s: %q is not a #RRGGBB color", path, h)
		}
	}
	def := func(h, d string) string {
		if h == "" {
			return d
		}
		return h
	}
	p := fileTheme{palette: palette{
		name:     strings.TrimSuffix(filepath.Base(path), ".toml"),
		bg:       f.Background,
		fg:       f.Foreground,
		border:   def(f.Border, Mix(f.Foreground, f.Background, 0.7)),
		focus:    f.Accent,
		selected: def(f.Selection, f.Accent),
		good:     def(f.Success, "#25B84C"),
		dimmed:   def(f.Dimmed, Mix(f.Foreground, f.Background, 0.55)),
		errorHex: def(f.Error, "#FF7066"),
	}, path: path}
	for _, h := range []string{p.border, p.selected, p.good, p.dimmed, p.errorHex} {
		if !isHex(h) {
			return fileTheme{}, fmt.Errorf("theme file %s: %q is not a #RRGGBB color", path, h)
		}
	}
	return p, nil
}

// isHex reports whether h is a "#RRGGBB" color.
func isHex(h string) bool {
	if len(h) != 7 || h[0] != '#' {
		return false
	}
	for _, r := range strings.ToLower(h[1:]) {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

// allPalettes returns the built-in palettes and then the file themes.
func allPalettes() []palette {
	all := slices.Clip(palettes)
	for _, f := range fileThemes {
		all = append(all, f.palette)
	}
	return all
}

// findFileTheme returns the file theme name, or nil.
func findFileTheme(name string) *fileTheme {
	for i := range fileThemes {
		if fileThemes[i].name == name {
			return &fileThemes[i]
		}
	}
	return nil
}

// IsFile reports whether name is a theme from a theme file.
func IsFile(name string) bool { return findFileTheme(name) != nil }
