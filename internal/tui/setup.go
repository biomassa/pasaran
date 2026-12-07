package tui

// The start screens of pasaran: the choice of the sync folder, a new sync
// folder, and the master password. When the notes are unlocked, the App
// hands over to the Model.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/fsnotify/fsnotify"

	"github.com/biomassa/pasaran/internal/config"
	"github.com/biomassa/pasaran/internal/joplin/e2ee"
	"github.com/biomassa/pasaran/internal/joplin/notes"
	"github.com/biomassa/pasaran/internal/joplin/remote"
	"github.com/biomassa/pasaran/internal/joplin/store"
	"github.com/biomassa/pasaran/internal/joplin/syncer"
	"github.com/biomassa/pasaran/internal/theme"
	"github.com/biomassa/pasaran/internal/ui"
)

// AppOptions are the options of the whole program.
type AppOptions struct {
	Options
	// PickFolder shows the folder picker even if the config has a folder.
	PickFolder bool
	// DataDir holds the local copies, one per sync folder.
	DataDir string
	// Home is the home directory, for the cloud folder search. Tests change it.
	Home string
	// SaveSyncDir saves the chosen folder; nil saves it in the config file.
	SaveSyncDir func(string) error
}

type screen int

const (
	scrPicker screen = iota
	scrCloud         // the cloud of a new sync folder
	scrPrompt
	scrEncrypt
	scrNewPassword
	scrPassword
)

type promptKind int

const (
	promptCloud promptKind = iota // other cloud folder
	promptPath
	promptNewName // a new folder in the Apps folder of a cloud
	promptNewTop  // a new folder at the top level of a cloud
)

// App is the program: the start screens, then the Model.
type App struct {
	o             AppOptions
	main          *Model
	width, height int

	scr      screen
	clouds   []cloud  // the cloud folders found, then the one typed at "other cloud folder…"
	other    *cloud   // the folder typed at "other cloud folder…"
	targets  []target // the sync folders in the clouds
	newCloud cloud    // the cloud of a new sync folder
	cur      int
	prompt   promptKind
	input    textinput.Model
	input2   textinput.Model // the repeat of a new password
	second   bool            // the repeat field has the focus
	syncDir  string
	newDir   bool // the folder was just made
	encrypt  bool
	err      string
	missing  bool // the sync folder of the config is gone
	busy     bool
}

type unlockedMsg struct {
	n   *Notes
	err error
}

// NewApp makes the program.
func NewApp(o AppOptions) *App {
	a := &App{o: o}
	a.input = newField()
	a.input2 = newField()
	dir := o.Config.SyncDir
	switch {
	case o.PickFolder || dir == "":
		a.openPicker()
	default:
		a.syncDir = dir
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			a.missing = true
		}
		a.openPassword()
	}
	return a
}

func newField() textinput.Model {
	ti := textinput.New()
	s := textinput.DefaultStyles(theme.Dark())
	s.Cursor.Blink = false
	ti.SetStyles(s)
	ti.SetVirtualCursor(true)
	ti.Prompt = ""
	return ti
}

// Cleanup returns what the command writes after the program ends.
func (a *App) Cleanup() string {
	if a.main != nil {
		return a.main.Cleanup()
	}
	return ""
}

// Init starts the program.
func (a *App) Init() tea.Cmd { return tea.RequestBackgroundColor }

// Update runs one message.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if a.main != nil {
		_, cmd := a.main.Update(msg)
		return a, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		if theme.Current() == "default" {
			theme.Apply("default", msg.IsDark())
			r, g, b, _ := msg.RGBA()
			theme.BaseBg = fmt.Sprintf("#%02X%02X%02X", r>>8, g>>8, b>>8)
		}
	case ThemeReloadMsg:
		// The start screens have no status line: the notes screen shows the errors.
		want := a.o.Config.Theme
		theme.Rescan()
		theme.Apply(want, theme.Dark())
	case unlockedMsg:
		a.busy = false
		if msg.err != nil {
			a.err = msg.err.Error()
			a.input.SetValue("")
			a.input2.SetValue("")
			a.second = false
			a.focusFields()
			return a, nil
		}
		return a, a.start(msg.n)
	case tea.KeyPressMsg:
		return a, a.key(msg)
	}
	return a, nil
}

// start hands over to the Model.
func (a *App) start(n *Notes) tea.Cmd {
	o := a.o.Options
	o.Notes = n
	m, err := New(o)
	if err != nil {
		a.err = err.Error()
		return nil
	}
	a.main = m
	cmds := []tea.Cmd{m.Init()}
	if a.width > 0 {
		w, h := a.width, a.height
		cmds = append(cmds, func() tea.Msg { return tea.WindowSizeMsg{Width: w, Height: h} })
	}
	return tea.Batch(cmds...)
}

// View draws the screen.
func (a *App) View() tea.View {
	if a.main != nil {
		return a.main.View()
	}
	var v tea.View
	v.AltScreen = true
	v.WindowTitle = "pasaran"
	if bg := theme.Bg(); bg != "" {
		v.BackgroundColor = theme.C(bg)
	}
	if a.width == 0 {
		return v
	}
	title, lines, hint := a.content()
	w := min(64, max(30, a.width-4))
	inner := w - 2
	var body []string
	for _, l := range lines {
		body = append(body, " "+ui.Trunc(l, inner-2))
	}
	if a.err != "" {
		body = append(body, "", " "+theme.St(theme.Error).Render(ui.Trunc(a.err, inner-2)))
	}
	body = append(body, "", " "+theme.St(theme.Dim).Render(ui.Trunc(hint, inner-2)))
	h := len(body) + 2
	box := ui.Box(theme.St(theme.Fg(theme.Accent)).Bold(true).Render(title), ui.PadLines(append([]string{""}, body...), inner, h-1), w, theme.Fg(theme.Accent))
	x, y := max(0, (a.width-w)/2), max(0, (a.height-h)/2)
	bgLayer := lipgloss.NewLayer(strings.Repeat(strings.Repeat(" ", a.width)+"\n", max(0, a.height-1)) + strings.Repeat(" ", a.width))
	v.SetContent(lipgloss.NewCompositor(bgLayer, lipgloss.NewLayer(box).X(x).Y(y).Z(1)).Render())
	return v
}

func (a *App) content() (title string, lines []string, hint string) {
	text := theme.St(theme.Text)
	sel := lipgloss.NewStyle().Background(theme.C(theme.SelBg)).Foreground(theme.C(theme.Fg(theme.Accent))).Bold(true)
	switch a.scr {
	case scrPicker:
		title = "choose the Joplin sync folder"
		if len(a.clouds) > 0 {
			var names []string
			for _, c := range a.clouds {
				names = append(names, c.label(a.o.Home))
			}
			lines = append(lines, theme.St(theme.Muted).Render("found: "+strings.Join(names, ", ")), "")
		} else {
			lines = append(lines, theme.St(theme.Muted).Render("no cloud folder found"), "")
		}
		lines = append(lines, a.rowLines(a.pickerRows(), text, sel)...)
		hint = "enter choose · esc back · ctrl+q quit"
	case scrCloud:
		title = "choose the Joplin sync folder"
		lines = append(lines, text.Render("where should the new sync folder go?"), "")
		lines = append(lines, a.rowLines(a.cloudRows(), text, sel)...)
		hint = "enter choose · esc back · ctrl+q quit"
	case scrPrompt:
		title = "choose the Joplin sync folder"
		label := map[promptKind]string{
			promptCloud:   "cloud folder: ",
			promptPath:    "sync folder path: ",
			promptNewName: "name of the new folder in Apps/: ",
			promptNewTop:  "name of the new folder: ",
		}[a.prompt]
		lines = append(lines, text.Render(label)+a.input.View())
		hint = "enter choose · esc back · ctrl+q quit"
	case scrEncrypt:
		title = "choose the Joplin sync folder"
		lines = append(lines, text.Render("encrypt the new sync folder?  [y] yes  [n] no"))
		hint = "esc back · ctrl+q quit"
	case scrNewPassword:
		title = "pasaran"
		lines = append(lines,
			text.Render("new master password: ")+a.input.View(),
			text.Render("repeat the password: ")+a.input2.View())
		hint = "enter unlock · ctrl+q quit"
	case scrPassword:
		title = "pasaran"
		if a.missing {
			lines = append(lines, theme.St(theme.Warn).Render("the sync folder is missing: "+tildePath(a.syncDir, a.o.Home)), "")
		}
		lines = append(lines, text.Render("master password: ")+a.input.View())
		hint = "enter unlock · ctrl+q quit"
	}
	return
}

func tildePath(p, home string) string {
	if home != "" && (p == home || strings.HasPrefix(p, home+string(filepath.Separator))) {
		return "~" + p[len(home):]
	}
	return p
}

// ---- the folder picker ----

const (
	rowOtherCloud = "other cloud folder…"
	rowEnterPath  = "enter a path…"
	rowNewFolder  = "new sync folder…"
	rowAPath      = "a path…"
)

// cloud is a folder that a cloud app keeps in sync: Dropbox, OneDrive, Nextcloud, or a
// folder that the user typed.
type cloud struct {
	name string // "Dropbox", "OneDrive", "Nextcloud", or "" for a typed folder
	root string
	many bool // the cloud has more folders: the label shows the path
}

// label is the name of the cloud, with the path if the cloud has more folders, or the path
// of a typed folder.
func (c cloud) label(home string) string {
	switch {
	case c.name == "":
		return tildePath(c.root, home)
	case c.many:
		return c.name + " " + tildePath(c.root, home)
	}
	return c.name
}

// inApps reports whether the sync folders of the cloud are in its Apps folder, as Joplin
// makes them for Dropbox and OneDrive.
func (c cloud) inApps() bool { return c.name == "Dropbox" || c.name == "OneDrive" }

// target is a sync folder and its cloud.
type target struct {
	path  string
	cloud cloud
}

// rowLines draws the rows of a list, with the cursor row selected.
func (a *App) rowLines(rows []string, text, sel lipgloss.Style) []string {
	var lines []string
	for i, r := range rows {
		if i == a.cur {
			lines = append(lines, sel.Render(" ▸ "+r+" "))
		} else {
			lines = append(lines, text.Render("   "+r))
		}
	}
	return lines
}

func (a *App) pickerRows() []string {
	var rows []string
	for _, t := range a.targets {
		rows = append(rows, filepath.Base(t.path)+" · "+t.cloud.label(a.o.Home))
	}
	return append(rows, rowOtherCloud, rowEnterPath, rowNewFolder)
}

// cloudRows are the rows of the cloud list of a new sync folder.
func (a *App) cloudRows() []string {
	var rows []string
	for _, c := range a.clouds {
		where := tildePath(c.root, a.o.Home)
		if c.inApps() {
			where = tildePath(filepath.Join(c.root, "Apps"), a.o.Home)
		}
		if c.name == "" {
			rows = append(rows, where)
		} else {
			rows = append(rows, c.name+" · "+where)
		}
	}
	return append(rows, rowAPath)
}

func (a *App) openPicker() {
	a.scr, a.err, a.cur = scrPicker, "", 0
	a.clouds = findClouds(a.o.Home)
	if a.other != nil && !slices.ContainsFunc(a.clouds, func(c cloud) bool { return c.root == a.other.root }) {
		a.clouds = append(a.clouds, *a.other)
	}
	a.targets = nil
	for _, c := range a.clouds {
		for _, p := range findTargets(c) {
			a.targets = append(a.targets, target{p, c})
		}
	}
}

// newFolder starts "new sync folder…": the cloud list with two clouds or more, else the
// name prompt of the one cloud, else the path prompt.
func (a *App) newFolder() {
	switch len(a.clouds) {
	case 0:
		a.openPrompt(promptPath)
		a.newDir = true
	case 1:
		a.newIn(a.clouds[0])
	default:
		a.scr, a.err, a.cur = scrCloud, "", 0
	}
}

// newIn asks the name of a new sync folder in cloud c.
func (a *App) newIn(c cloud) {
	a.newCloud = c
	if c.inApps() {
		a.openPrompt(promptNewName)
	} else {
		a.openPrompt(promptNewTop)
	}
}

// findClouds finds the cloud folders: all the folders of Dropbox, OneDrive and Nextcloud.
func findClouds(home string) []cloud {
	var out []cloud
	seen := map[string]bool{}
	for _, f := range []struct {
		name  string
		roots func(string) []string
	}{{"Dropbox", dropboxRoots}, {"OneDrive", onedriveRoots}, {"Nextcloud", nextcloudRoots}} {
		var cs []cloud
		for _, r := range f.roots(home) {
			if k := realPath(r); !seen[k] {
				seen[k] = true
				cs = append(cs, cloud{name: f.name, root: r})
			}
		}
		for i := range cs {
			cs[i].many = len(cs) > 1
		}
		out = append(out, cs...)
	}
	return out
}

// realPath is the path with its symlinks resolved, to find two names of one folder.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// existingDirs returns the paths that are directories, in order. Two names of one folder
// (a symlink) count once.
func existingDirs(paths []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range paths {
		if p == "" || seen[realPath(p)] {
			continue
		}
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			seen[realPath(p)] = true
			out = append(out, p)
		}
	}
	return out
}

// globSorted returns the matches of a pattern, sorted.
func globSorted(pattern string) []string {
	m, _ := filepath.Glob(pattern)
	sort.Strings(m)
	return m
}

// dropboxRoots finds the Dropbox folders: from Dropbox's own info.json,
// then the usual places on Linux and macOS.
func dropboxRoots(home string) []string {
	var paths []string
	if raw, err := os.ReadFile(filepath.Join(home, ".dropbox", "info.json")); err == nil {
		var info map[string]struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(raw, &info) == nil {
			paths = append(paths, info["personal"].Path, info["business"].Path)
		}
	}
	paths = append(paths, globSorted(filepath.Join(home, "Library", "CloudStorage", "Dropbox*"))...)
	return existingDirs(append(paths, filepath.Join(home, "Dropbox")))
}

// onedriveRoots finds the OneDrive folders: the sync_dir of the Linux onedrive client, then
// the usual places on macOS and Linux.
func onedriveRoots(home string) []string {
	var paths []string
	if raw, err := os.ReadFile(filepath.Join(home, ".config", "onedrive", "config")); err == nil {
		for _, l := range strings.Split(string(raw), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
			if ok && strings.TrimSpace(k) == "sync_dir" {
				paths = append(paths, expandHome(strings.Trim(strings.TrimSpace(v), `"`), home))
			}
		}
	}
	paths = append(paths, globSorted(filepath.Join(home, "Library", "CloudStorage", "OneDrive*"))...)
	return existingDirs(append(paths, filepath.Join(home, "OneDrive")))
}

// nextcloudLocal matches a folder of nextcloud.cfg, such as 0\Folders\1\localPath=/home/u/Nextcloud/.
var nextcloudLocal = regexp.MustCompile(`^\d+\\Folders(?:WithPlaceholders)?\\\d+\\localPath=(.+)$`)

// nextcloudRoots finds the Nextcloud folders: from the config file of the Nextcloud desktop
// app on Linux and macOS, then the usual places.
func nextcloudRoots(home string) []string {
	var paths []string
	for _, cfg := range []string{
		filepath.Join(home, ".config", "Nextcloud", "nextcloud.cfg"),
		filepath.Join(home, "Library", "Preferences", "Nextcloud", "nextcloud.cfg"),
	} {
		raw, err := os.ReadFile(cfg)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(raw), "\n") {
			if m := nextcloudLocal.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
				paths = append(paths, filepath.Clean(m[1]))
			}
		}
	}
	paths = append(paths, globSorted(filepath.Join(home, "Library", "CloudStorage", "Nextcloud*"))...)
	return existingDirs(append(paths, filepath.Join(home, "Nextcloud")))
}

// findTargets lists the sync folders of a cloud: the folders that hold an info.json, in Apps
// for Dropbox and OneDrive, at the top level for Nextcloud, and in both places for a typed
// folder. A typed folder that is a sync folder itself is a target too.
func findTargets(c cloud) []string {
	var dirs []string
	if c.inApps() || c.name == "" {
		dirs = append(dirs, filepath.Join(c.root, "Apps"))
	}
	if !c.inApps() {
		dirs = append(dirs, c.root)
	}
	var out []string
	add := func(p string) {
		if _, err := os.Stat(filepath.Join(p, "info.json")); err == nil && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	if c.name == "" {
		add(c.root)
	}
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				add(filepath.Join(d, e.Name()))
			}
		}
	}
	return out
}

// checkTarget returns an error text if dir is not a sync folder this
// program can use.
func checkTarget(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "info.json"))
	if err != nil {
		return "not a Joplin sync folder: " + dir
	}
	in, err := syncer.ParseInfo(raw)
	if err != nil || in.Version() == 0 {
		return "not a Joplin sync folder: " + dir
	}
	if err := in.CheckCanSync(); err != nil {
		return "this folder needs a newer Joplin (" + in.AppMinVersion() + ")"
	}
	return ""
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

func (a *App) choose(dir string) tea.Cmd {
	if e := checkTarget(dir); e != "" {
		a.err = e
		return nil
	}
	if err := a.saveSyncDir(dir); err != nil {
		a.err = err.Error()
		return nil
	}
	a.syncDir, a.missing = dir, false
	a.openPassword()
	return nil
}

func (a *App) saveSyncDir(dir string) error {
	save := a.o.SaveSyncDir
	if save == nil {
		save = config.SaveSyncDir
	}
	return save(dir)
}

func (a *App) openPassword() {
	a.scr = scrPassword
	a.second = false
	a.input.EchoMode = textinput.EchoPassword
	a.input.SetValue("")
	a.focusFields()
}

func (a *App) focusFields() {
	if a.second {
		a.input.Blur()
		a.input2.Focus()
	} else {
		a.input.Focus()
		a.input2.Blur()
	}
}

func (a *App) openPrompt(k promptKind) {
	a.scr, a.prompt, a.err = scrPrompt, k, ""
	a.input.EchoMode = textinput.EchoNormal
	a.input.SetValue("")
	a.input.Focus()
}

func (a *App) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if k == "ctrl+q" || k == "ctrl+c" {
		return tea.Quit
	}
	if a.busy {
		return nil
	}
	switch a.scr {
	case scrPicker:
		rows := a.pickerRows()
		switch k {
		case "up":
			a.cur = max(0, a.cur-1)
		case "down":
			a.cur = min(len(rows)-1, a.cur+1)
		case "enter":
			a.err = ""
			switch r := rows[a.cur]; {
			case a.cur < len(a.targets):
				return a.choose(a.targets[a.cur].path)
			case r == rowOtherCloud:
				a.openPrompt(promptCloud)
			case r == rowEnterPath:
				a.openPrompt(promptPath)
			case r == rowNewFolder:
				a.newFolder()
			}
		case "esc":
			if a.syncDir != "" {
				a.openPassword()
			}
		}
	case scrCloud:
		rows := a.cloudRows()
		switch k {
		case "up":
			a.cur = max(0, a.cur-1)
		case "down":
			a.cur = min(len(rows)-1, a.cur+1)
		case "enter":
			if a.cur < len(a.clouds) {
				a.newIn(a.clouds[a.cur])
			} else {
				a.openPrompt(promptPath)
				a.newDir = true
			}
		case "esc":
			a.openPicker()
		}
	case scrPrompt:
		switch k {
		case "esc":
			a.newDir = false
			a.openPicker()
			return nil
		case "enter":
			return a.promptDone(strings.TrimSpace(a.input.Value()))
		}
		var cmd tea.Cmd
		a.input, cmd = a.input.Update(msg)
		return cmd
	case scrEncrypt:
		switch k {
		case "y", "n":
			a.encrypt = k == "y"
			a.scr, a.second = scrNewPassword, false
			a.input.EchoMode = textinput.EchoPassword
			a.input2.EchoMode = textinput.EchoPassword
			a.input.SetValue("")
			a.input2.SetValue("")
			a.focusFields()
		case "esc":
			a.openPicker()
		}
	case scrNewPassword:
		switch k {
		case "tab", "shift+tab", "up", "down":
			a.second = !a.second
			a.focusFields()
			return nil
		case "enter":
			if !a.second {
				a.second = true
				a.focusFields()
				return nil
			}
			if a.input.Value() != a.input2.Value() {
				a.err = "the passwords differ"
				a.input.SetValue("")
				a.input2.SetValue("")
				a.second = false
				a.focusFields()
				return nil
			}
			if a.input.Value() == "" {
				return nil
			}
			return a.unlock(a.input.Value())
		}
		var cmd tea.Cmd
		if a.second {
			a.input2, cmd = a.input2.Update(msg)
		} else {
			a.input, cmd = a.input.Update(msg)
		}
		return cmd
	case scrPassword:
		switch k {
		case "enter":
			if a.input.Value() == "" {
				return nil
			}
			return a.unlock(a.input.Value())
		}
		var cmd tea.Cmd
		a.input, cmd = a.input.Update(msg)
		return cmd
	}
	return nil
}

func (a *App) promptDone(v string) tea.Cmd {
	if v == "" {
		return nil
	}
	home := a.o.Home
	switch {
	case a.prompt == promptCloud:
		p := expandHome(v, home)
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			a.err = "not a folder: " + v
			return nil
		}
		a.other = &cloud{root: filepath.Clean(p)}
		a.openPicker()
		return nil
	case a.prompt == promptPath && !a.newDir:
		return a.choose(expandHome(v, home))
	}
	// A new sync folder: a name in the Apps folder or at the top level of a cloud, or a
	// full path.
	p := expandHome(v, home)
	if a.prompt == promptNewName || a.prompt == promptNewTop {
		if strings.ContainsAny(v, `/\`) || v == "." || v == ".." {
			a.err = "not a folder name: " + v
			return nil
		}
		p = filepath.Join(a.newCloud.root, v)
		if a.prompt == promptNewName {
			p = filepath.Join(a.newCloud.root, "Apps", v)
		}
	}
	if entries, err := os.ReadDir(p); err == nil && len(entries) > 0 {
		a.err = "the folder is not empty: " + p
		return nil
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		a.err = err.Error()
		return nil
	}
	d, err := remote.NewDir(p)
	if err == nil {
		err = syncer.SetupTarget(d)
	}
	if err == nil {
		err = a.saveSyncDir(p)
	}
	if err != nil {
		a.err = err.Error()
		return nil
	}
	a.syncDir, a.newDir, a.missing = p, true, false
	a.scr, a.err = scrEncrypt, ""
	return nil
}

// unlock opens the notes in the background.
func (a *App) unlock(password string) tea.Cmd {
	a.busy, a.err = true, ""
	syncDir, dataDir, encrypt := a.syncDir, a.o.DataDir, a.newDir && a.encrypt
	return func() tea.Msg {
		n, err := Unlock(syncDir, dataDir, password, encrypt)
		return unlockedMsg{n, err}
	}
}

// StoreDir returns the directory of the local copy of a sync folder.
func StoreDir(dataDir, syncDir string) string {
	abs, err := filepath.Abs(syncDir)
	if err != nil {
		abs = syncDir
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(dataDir, "stores", hex.EncodeToString(sum[:8]))
}

// Unlock opens, or makes, the local copy of a sync folder with the master
// password. With encryptNew it also turns encryption on in the folder.
func Unlock(syncDir, dataDir, password string, encryptNew bool) (*Notes, error) {
	dir := StoreDir(dataDir, syncDir)
	_, statErr := os.Stat(syncDir)
	folderOK := statErr == nil
	var st *store.Store
	var err error
	if store.Exists(dir) {
		st, err = store.Open(dir, password)
	} else {
		if !folderOK {
			return nil, errors.New("the sync folder is missing: " + syncDir)
		}
		if err := checkPassword(syncDir, password); err != nil {
			return nil, err
		}
		st, err = store.Create(dir, password)
	}
	switch {
	case errors.Is(err, store.ErrWrongPassword):
		return nil, errors.New("wrong password")
	case errors.Is(err, store.ErrLocked):
		return nil, errors.New("another pasaran has this sync folder open")
	case err != nil:
		return nil, err
	}
	repo, err := notes.Open(st)
	if err != nil {
		st.Close()
		return nil, err
	}
	repo.State.SyncDir = syncDir
	n := &Notes{Repo: repo, FolderMissing: !folderOK}
	if folderOK {
		d, err := remote.NewDir(syncDir)
		if err != nil {
			st.Close()
			return nil, err
		}
		n.Engine = &syncer.Engine{Repo: repo, Remote: d, Password: password}
		if encryptNew {
			if err := n.Engine.EnableE2EE(time.Now().UnixMilli()); err != nil {
				st.Close()
				return nil, err
			}
		}
		n.Watch = watch(syncDir)
	}
	return n, nil
}

// checkPassword checks the password against the active master key of the
// sync folder, if it is encrypted.
func checkPassword(syncDir, password string) error {
	raw, err := os.ReadFile(filepath.Join(syncDir, "info.json"))
	if err != nil {
		return nil // a new folder: any password
	}
	in, err := syncer.ParseInfo(raw)
	if err != nil || !in.E2EE() {
		return nil
	}
	for _, mk := range in.MasterKeys() {
		if mk.ID == in.ActiveMasterKeyID() {
			if _, err := e2ee.DecryptMasterKey(mk.EncryptionMethod, mk.Content, password); err != nil {
				return errors.New("wrong password")
			}
		}
	}
	return nil
}

// watch reports the changes of the sync folder on a channel that holds at
// most one value, so that a burst of changes gives one value.
func watch(dir string) <-chan struct{} {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil
	}
	if err := w.Add(dir); err != nil {
		w.Close()
		return nil
	}
	ch := make(chan struct{}, 1)
	go func() {
		for {
			select {
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				name := filepath.Base(ev.Name)
				if !strings.HasSuffix(name, ".md") && name != "info.json" {
					continue // temp files and the like
				}
				select {
				case ch <- struct{}{}:
				default:
				}
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
			}
		}
	}()
	return ch
}
