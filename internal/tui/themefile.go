package tui

import (
	"fmt"
	"slices"

	"github.com/biomassa/pasaran/internal/theme"
)

// ThemeReloadMsg asks the TUI to read the theme files again. pasaran sends it on
// SIGUSR2, so a tool that writes a theme file can tell pasaran with
// "pkill -USR2 -x pasaran".
type ThemeReloadMsg struct{}

// errLine makes err fit the status line: errors.Join puts each error on its own line,
// and a second line breaks the layout of the screen.
func errLine(err error) string {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		if errs := j.Unwrap(); len(errs) > 1 {
			return fmt.Sprintf("%s (and %d more)", oneLine(errs[0].Error()), len(errs)-1)
		}
	}
	return oneLine(err.Error())
}

// setThemeErr shows the theme file error err in the status line.
func (m *Model) setThemeErr(err error) {
	m.themeErr = errLine(err)
	m.status(m.themeErr, true)
}

// reloadTheme reads the theme files again and shows the new colors. It also finds the
// theme files that were added, so the wanted theme comes back when its file was missing
// or broken at the start. A built-in theme stays as it is. With the picker open, the
// picker gets the new list, and the theme under the cursor shows again.
func (m *Model) reloadTheme() {
	err := theme.Rescan()
	if err == nil && m.msgErr && m.msg == m.themeErr {
		m.msg, m.msgErr = "", false // the files are good now: the old error goes
	}
	names := theme.Names()
	// The theme in use: the one that the picker goes back to, or the one on the screen.
	inUse := theme.Current()
	if m.themes != nil {
		inUse = m.themes.orig
	}
	want := inUse
	if m.wantTheme != "" && slices.Contains(names, m.wantTheme) {
		want = m.wantTheme
	}
	switch {
	case !slices.Contains(names, want):
		m.status("theme "+want+" not found, the theme is default", true)
		want = "default"
	case want != inUse:
		m.status("theme "+want, false) // the wanted theme is back
	}
	if err != nil {
		m.setThemeErr(err)
	}
	show := want
	if p := m.themes; p != nil {
		cur := p.names[p.cur]
		p.names, p.orig = names, want
		p.cur = slices.Index(names, cur)
		if p.cur < 0 {
			p.cur = slices.Index(names, want)
		}
		show = names[p.cur]
	}
	// A built-in theme has no new colors, so the screen stays.
	if show != theme.Current() || theme.IsFile(show) {
		m.previewTheme(show)
	}
}
