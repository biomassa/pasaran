// Command pasaran is a Joplin notes client for the terminal.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/biomassa/pasaran/internal/config"
	"github.com/biomassa/pasaran/internal/keymap"
	"github.com/biomassa/pasaran/internal/keymap/vim"
	"github.com/biomassa/pasaran/internal/kitty"
	"github.com/biomassa/pasaran/internal/theme"
	"github.com/biomassa/pasaran/internal/tui"
	"github.com/biomassa/pasaran/internal/version"
)

// stopProf stops the profiles of a prof build. It is nil in a normal build.
var stopProf func()

func main() {
	code := run(os.Args[1:])
	if stopProf != nil {
		stopProf()
	}
	os.Exit(code)
}

// run does the work of the command and returns the exit code.
func run(args []string) int {
	// A soft limit: near it, the garbage collector works harder, before the system must
	// stop processes for lack of memory.
	debug.SetMemoryLimit(2 << 30)
	var usage bytes.Buffer
	fs := flag.NewFlagSet("pasaran", flag.ContinueOnError)
	fs.SetOutput(&usage)
	vimMode := fs.Bool("vim", false, "start with vim edit mode")
	themeName := fs.String("theme", "", "use theme `NAME` for this run")
	showVersion := fs.Bool("version", false, "print the version and exit")
	pickFolder := fs.Bool("pick-folder", false, "choose the Joplin sync folder again")
	fs.Usage = func() {
		fmt.Fprintln(&usage, "usage: pasaran [flags]")
		fs.PrintDefaults()
	}
	switch err := fs.Parse(args); err {
	case nil:
	case flag.ErrHelp:
		fmt.Print(usage.String())
		return 0
	default:
		fmt.Fprint(os.Stderr, usage.String())
		return 2
	}
	if *showVersion {
		fmt.Println("pasaran", version.String())
		return 0
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "pasaran: too many arguments")
		fs.Usage()
		fmt.Fprint(os.Stderr, usage.String())
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "pasaran: warning:", err)
	}
	// The theme files add themes to the built-in ones. A broken file doesn't stop the
	// start: the notes screen shows the error.
	var themeErr error
	if dir, err := config.ThemeDir(); err == nil {
		themeErr = theme.LoadFiles(dir)
	}
	if *themeName != "" {
		if !validTheme(*themeName) {
			fmt.Fprintf(os.Stderr, "pasaran: unknown theme %q\nthemes:\n  %s\n", *themeName, strings.Join(theme.Names(), "\n  "))
			if themeErr != nil {
				// The file of the theme can be there but broken, so say why it didn't load.
				fmt.Fprintln(os.Stderr, "pasaran:", themeErr)
			}
			return 2
		}
		cfg.Theme = *themeName
	}
	theme.Apply(cfg.Theme, true) // "default" follows the terminal: the model corrects it later

	opts := tui.Options{
		Config: cfg,
		Vim:    *vimMode,
		NewVim: func(tabWidth int) keymap.Keymap { return vim.New(tabWidth) },
	}
	progOpts := []tea.ProgramOption{tea.WithFPS(tui.FPS)}
	if kitty.Supported(cfg.Images) {
		w, h := kitty.CellSize()
		opts.Images = kitty.NewManager(w, h)
		// The image id is a color. A downsampled color would give another id.
		progOpts = append(progOpts, tea.WithColorProfile(colorprofile.TrueColor))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "pasaran:", err)
		return 1
	}
	m := tui.NewApp(tui.AppOptions{
		Options:    opts,
		PickFolder: *pickFolder,
		DataDir:    dataDir(home),
		Home:       home,
	})
	p := tea.NewProgram(m, progOpts...)
	reloadThemeOnSignal(p)
	_, err = p.Run()
	if s := m.Cleanup(); s != "" {
		os.Stdout.WriteString(s)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "pasaran:", err)
		return 1
	}
	return 0
}

// validTheme reports whether name is a theme name.
func validTheme(name string) bool {
	for _, n := range theme.Names() {
		if n == name {
			return true
		}
	}
	return false
}

// dataDir is where the local copies of the notes live.
func dataDir(home string) string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" && filepath.IsAbs(d) {
		return filepath.Join(d, "pasaran")
	}
	return filepath.Join(home, ".local", "share", "pasaran")
}
