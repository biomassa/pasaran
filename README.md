# pasaran

pasaran is a notes client for the terminal. It reads and writes the same sync folder as the Joplin apps, with end-to-end encryption.

![pasaran: the notebook tree and a note in view mode](docs/screenshot.png)

> This software was developed with the assistance of a LLM.

## Features

- **Joplin sync.** pasaran syncs with a Joplin sync folder on your disk. A cloud app, such as Dropbox, OneDrive, or Nextcloud, moves the files. pasaran and the Joplin apps can use the same folder.
- **End-to-end encryption (E2EE).** pasaran reads and writes encrypted notes, notebooks, and attachments. It can also make a new encrypted sync folder.
- **Encrypted local copy.** pasaran keeps its copy of your notes encrypted on the disk. One password unlocks the copy and the E2EE keys.
- **Notebook tree** with nested notebooks, a filter, a sort, Trash, and Conflicts.
- **View mode.** A note shows as formatted markdown: heading bars, lists, checkboxes, links, quotes, rules, code with syntax colors, and tables.
- **Edit mode with a live preview.** The line with the cursor shows its source. All other lines show formatted. pasaran saves by itself.
- **Conventional edit mode**, as in most text editors: arrow keys, `shift` selection, the system clipboard, undo and redo, format keys (bold, italic, link, checkbox), and find and replace.
- **Vim edit mode**: normal, insert, replace, visual, and visual line modes, with motions, operators, text objects, counts, registers, marks, macros, `.` repeat, and `:s`.
- `ctrl+g` changes between the two edit modes. `default_mode` in the config file or `--vim` sets the mode at the start.
- **Attachments.** Images show in the note in kitty and Ghostty. `ctrl+p` attaches a file, and `ctrl+v` attaches an image from the clipboard. Other attachments open in the default application of the system.
- **Search with `/`**, as in neovim: regular expressions, smartcase, incremental search, and highlights of all matches.
- **Mouse**: right-click menus, and drag to move a note or a notebook.
- **Color themes**, with a theme picker and your own theme files.

## Installation

### Install a release binary

Each [release](https://github.com/biomassa/pasaran/releases) has binaries for Linux and macOS (amd64 and arm64). You do not need Go for them.

The install script downloads the latest release for your system, checks its SHA256 digest, and installs `pasaran` in `~/.local/bin`:

```sh
curl -fsSL https://raw.githubusercontent.com/biomassa/pasaran/main/install.sh | bash
```

To install in a different directory, set `INSTALL_DIR`:

```sh
curl -fsSL https://raw.githubusercontent.com/biomassa/pasaran/main/install.sh | INSTALL_DIR=/usr/local/bin bash
```

If you prefer to read the script before you run it, download it, read it, and run it:

```sh
curl -fsSLO https://raw.githubusercontent.com/biomassa/pasaran/main/install.sh
less install.sh
bash install.sh
```

To install without the script, download the archive for your system, then extract `pasaran` to a directory in your `PATH`:

```sh
tar -xzf pasaran_0.1.0_linux_amd64.tar.gz
install pasaran_0.1.0_linux_amd64/pasaran ~/.local/bin/
```

On macOS, a binary that you download with a browser can get a quarantine flag. If macOS refuses to start it, remove the flag with `xattr -d com.apple.quarantine ~/.local/bin/pasaran`.

### Install Go

You need Go only for the options below. If you do not have Go, install it with the package manager of your system.

macOS ([Homebrew](https://brew.sh)):

```sh
brew install go
```

Debian and Ubuntu:

```sh
sudo apt install golang-go
```

Fedora, RHEL, and CentOS Stream:

```sh
sudo dnf install golang
```

Arch Linux and Manjaro:

```sh
sudo pacman -S go
```

openSUSE:

```sh
sudo zypper install go
```

Any Linux, with the official archive from [go.dev](https://go.dev/dl/) (use `arm64` in place of `amd64` on ARM):

```sh
curl -LO https://go.dev/dl/go1.27.1.linux-amd64.tar.gz
sudo rm -rf /usr/local/go
sudo tar -C /usr/local -xzf go1.27.1.linux-amd64.tar.gz
echo 'export PATH="$PATH:/usr/local/go/bin"' >> ~/.profile
```

Examine the version with `go version`. Some distributions have a Go version that is older than 1.27. Go 1.21 or later can download the necessary version itself. If `go install` fails because the version is too old, add `GOTOOLCHAIN=go1.27.1` before the command:

```sh
GOTOOLCHAIN=go1.27.1 go install -trimpath -ldflags="-s -w" github.com/biomassa/pasaran/cmd/pasaran@latest
```

### Install with Go

To install the latest release with Go:

```sh
go install -trimpath -ldflags="-s -w" github.com/biomassa/pasaran/cmd/pasaran@latest
```

The flags remove the debug data, as in the release binaries. The program is then smaller, and it works the same.

Go puts the binary in `$(go env GOPATH)/bin`, usually `~/go/bin`. Make sure that this directory is in your `PATH`:

```sh
echo 'export PATH="$PATH:$(go env GOPATH)/bin"' >> ~/.profile
```

To build from the source:

```sh
git clone https://github.com/biomassa/pasaran.git
cd pasaran
go build -trimpath -ldflags="-s -w" -o pasaran ./cmd/pasaran
```

## Start

Run `pasaran`. On the first start, choose the sync folder:

- pasaran finds your Dropbox, OneDrive, and Nextcloud folders and shows the Joplin sync folders in them. The name of the cloud follows the name of each sync folder.
- `other cloud folder…` looks for sync folders in a different folder. `enter a path…` takes a sync folder by its path.
- `new sync folder…` makes a new sync folder. If pasaran found two clouds or more, choose the cloud first. In Dropbox and OneDrive, the new folder goes in `Apps/`. In Nextcloud and in other folders, it goes at the top level. pasaran asks if it must encrypt the folder. Then it asks for a new master password.

Then type the master password. If the sync folder has E2EE, this is the master password of your Joplin apps. pasaran uses the same password for its local copy. pasaran asks for the password at each start.

On the first start, the tree is empty until the first sync is done.

| Flag | Action |
|---|---|
| `--pick-folder` | Choose the sync folder again. |
| `--vim` | Use vim mode for editing. |
| `--theme NAME` | Use the theme NAME for this run. |
| `--version` | Show the version. |
| `-h`, `--help` | Show the help. |

pasaran remembers the open note, its mode, the focus, the open notebooks, and the cursor position in each note. The next start shows them again.

## Sync

pasaran syncs:

- at the start,
- 3 seconds after a save,
- every 5 minutes,
- when a file in the sync folder changes,
- when the terminal gets the focus,
- when you push `F5`.

The bottom border of the tree shows the sync state: `syncing…`, `synced HH:MM`, `sync error`, or `folder missing`. After a sync with changes, the status line shows the number of notes up and down, and the number of conflicts.

Conflicts work as in Joplin. If a note changed in pasaran and in a different app, pasaran keeps both versions. The note gets the version from the sync folder, and a copy of the pasaran version goes to the `Conflicts` notebook. For notebooks and attachments, the version in the sync folder wins. pasaran also moves the notes of the conflict files of Dropbox, OneDrive, and Nextcloud to `Conflicts`. pasaran uses a conflict file only if it is a note. It leaves other files alone and shows a warning.

Two pasaran programs cannot use the same sync folder at the same time.

## Clouds and phones

pasaran works with a folder on your disk. It does not connect to a cloud itself. A cloud app on your computer keeps the folder in sync. If you use only computers, any tool that keeps a folder in sync works, for example Syncthing.

The Joplin apps on Android and iOS connect to the cloud directly. They show the same notes as pasaran if they use the same cloud folder:

| Cloud | Folder on your computer | Setting in the Joplin phone app |
|---|---|---|
| Dropbox | `~/Dropbox/Apps/Joplin`, from the Dropbox app | Dropbox |
| OneDrive | `~/OneDrive/Apps/Joplin`, from the OneDrive app or the `onedrive` client on Linux | OneDrive |
| Nextcloud | `~/Nextcloud/NAME`, from the Nextcloud desktop app | Nextcloud, with the URL `https://SERVER/remote.php/dav/files/USER/NAME` |

- With Dropbox and OneDrive, the Joplin phone app uses only `Apps/Joplin`. Use that folder in pasaran too.
- The folder must be fully on your disk. Turn off online-only files for this folder: Files On-Demand in OneDrive, virtual files in Nextcloud, and online-only files in Dropbox.
- For Nextcloud, the Joplin documentation tells you to stop the desktop sync of the Joplin folder. pasaran needs that sync.
- The OneDrive and Nextcloud setups are not tested yet with a phone.
- On Android, the Joplin app can also use a folder on the phone (the File system setting). Syncthing can keep that folder in sync with the folder of pasaran. The Joplin app on iOS cannot do this.
- Google Drive and iCloud work between computers, but the Joplin phone apps cannot use them.

## Notebooks

The tree shows the notebooks and their notes. `Trash` is at the bottom. `Conflicts` shows only when it has notes.

`ctrl+`` shows or hides the tree. `ctrl+e` moves the focus between the tree and the note, in all modes. `alt+h` moves the focus to the tree, and `alt+l` to the note. `ctrl+e` and `alt+h` also show a hidden tree.

| Key | Action |
|---|---|
| `↑`, `↓` | Move. |
| `pgup`, `pgdown` | Move one screen. |
| `home`, `end` | Go to the first or the last entry. |
| `enter`, `space`, double-click | Open a note and move the focus to it. Open or close a notebook. |
| `→` | Open a notebook, then go to its first entry. On a note: open the note and move the focus to it. |
| `←` | Close a notebook, or go to the parent. |
| `a` | Make a new note. |
| `A` | Make a new notebook. |
| `e` | Rename. |
| `m` | Move to a different notebook. |
| `delete`, `backspace` | Move to Trash. In Trash: delete forever. pasaran asks first. |
| `u` | Undo the move to Trash. |
| `r` | Restore from Trash. |
| `/` | Filter by title. `esc` removes the filter. |
| `s` | Change the sort: title, updated, created. |
| `S` | Reverse the sort. |
| `tab`, `shift+tab` | Move the focus to the note. |
| `?` | Show the keys. |
| `q` | Quit. |

When the cursor moves to a note, the note opens for viewing, and the focus stays in the tree. A click on a note also opens it. While the open note is in edit mode, a move does not open a note.

The bottom border of the tree shows the sort, for example `title ↑`. pasaran saves the sort in the config file. Drag the border between the tree and the note to change the width. pasaran saves the width too.

A note that is locked in Joplin opens read-only. A note that pasaran cannot decrypt shows `encrypted (no key)`.

## Modes

A note opens in view mode. Push `e` or `i` to edit. The cursor goes to its last position in this note.

- **Conventional mode.** `esc` goes back to view mode.
- **Vim mode.** `esc` goes from insert mode or visual mode to normal mode. `esc` in normal mode goes back to view mode.

In edit mode, the cursor is a blinking underscore. In vim normal mode and visual mode, it is a blinking block. The cursor has the accent color of the theme.

`ctrl+g` changes the edit mode between conventional and vim. In view mode, it sets the mode that `e` and `i` open. The status line shows the mode: `VIEW`, `EDIT`, `NORMAL`, `INSERT`, `VISUAL`, `V-LINE`, or `REPLACE`.

## Save and quit

The first line of a note is its title, as `# Title`.

pasaran saves a note 1 second after you stop typing. The border of the note shows `saved`, `saving…`, or `unsaved`.

- `ctrl+s` saves and goes back to view mode. In vim mode, `:w` also saves.
- `q` in view mode or `ctrl+q` quits.

## View mode

| Key | Action |
|---|---|
| `j` / `↓`, `k` / `↑` | Scroll one row. |
| `ctrl+d`, `ctrl+u` | Scroll half a page. |
| `space` / `pgdown`, `b` / `pgup` | Scroll one page. |
| `g` / `home`, `G` / `end` | Go to the top or the bottom. |
| `/` | Search. |
| `n`, `N` | Go to the next or the previous match. |
| `]`, `[` | Select the next or the previous checkbox, link, or image. |
| `space` | Change the selected checkbox. |
| `enter` | Open the selected link, note, image, or attachment. |
| `enter` | With no selected item and with the search highlights on: edit at the current match. |
| `backspace`, `ctrl+o` | Go back to the previous note. |
| `esc` | Remove the search highlights. |
| `e`, `i` | Edit. |
| `tab`, `shift+tab` | Move the focus to the tree. |
| `←` | Move the focus to the tree. |
| `?`, `F1` | Show the keys. |
| `q`, `ctrl+q` | Quit. |

A link to a note opens the note, and the tree goes to it. A link with `#heading` goes to that heading. Other links open in the default application of the system.

## Search

`/` opens the search prompt on the status line. In vim mode, `?` searches backward.

- The pattern is a [Go regular expression](https://pkg.go.dev/regexp/syntax). A pattern with no capital letter ignores case.
- pasaran goes to the first match while you type, and highlights all matches. `enter` keeps the position, and `esc` goes back.
- The highlights stay until you push `esc` in view mode, type `:noh` in vim mode, or start a new search.
- `n` and `N` go to the next and the previous match. At the end of the note, the search continues at the start.
- In view mode, `enter` opens edit mode with the cursor at the start of the current match.
- `↑` and `↓` in the prompt show the earlier patterns.

## Conventional mode

| Key | Action |
|---|---|
| Arrows, `home`, `end`, `pgup`, `pgdown` | Move. |
| `alt+←` / `alt+→`, `ctrl+←` / `ctrl+→` | Move one word. |
| `alt+backspace` | Delete a word. |
| `shift` + a move key | Select text. |
| `ctrl+a` | Select all. |
| `ctrl+c`, `ctrl+x`, `ctrl+v` | Copy, cut, and paste with the system clipboard. If the clipboard has an image, `ctrl+v` attaches it. |
| `ctrl+z`, `ctrl+y` | Undo, redo. |
| `ctrl+b`, `ctrl+i`, `ctrl+l`, `ctrl+t` | Bold, italic, link, checkbox. |
| `ctrl+k` | Delete the line. With a selection, delete all the lines of the selection. |
| `tab` | Insert spaces (`tab_width`). |
| `enter` | Start a new line. On a list item, start the next item. On an empty item, end the list. |
| `ctrl+f` | Find and replace. |
| `ctrl+p` | Attach an image or a PDF (see [Attachments](#attachments)). |
| `ctrl+s` | Save and go back to view mode. |
| `esc` | Save and go back to view mode. |

The clipboard goes through the terminal (OSC 52). kitty can ask you to allow a paste the first time.

## Vim mode

Vim mode has normal, insert, replace, visual, and visual line modes. It has:

- Motions: `h j k l w W b B e E ge 0 ^ $ gg G f F t T ; , % H M L { }`, `ctrl+d ctrl+u ctrl+f ctrl+b`, `n N * #`, and marks.
- Operators: `d c y > < gu gU g~`, with motions and text objects (`iw aw iW aW is as ip ap i" a" i' a' i( a( i[ a[ i{ a{ i< a<` and others).
- Edits: `x X s S r J ~ p P i a I A o O R u ctrl+r .`, with counts.
- Registers: `"a`–`"z`, `"0`–`"9`, `"-`, `"_`, and `"+` / `"*` for the system clipboard. Each yank and delete also goes to the system clipboard.
- `o` and `O` on a list item start a new item.
- Marks (`m`) and macros (`q`, `@`).
- `ctrl+p` in normal mode and insert mode, or `:img`, attaches an image or a PDF.
- Commands: `:w`, `:q`, `:q!`, `:wq`, `:x`, `:noh`, `:N`, and `:s` with ranges and the flags `g`, `i`, `I`, and `c`.

The patterns of `/` and `:s` use the Go syntax: `(`, `)`, `|`, `+`, `?`, and `{` are special characters. `:s` also accepts the vim forms `\(`, `\)`, `\|`, `\<`, and `\>`. In the replacement, `\1`–`\9` and `&` insert the groups and the match.

Vim mode does not have visual block mode or `ctrl+o` in insert mode.

## Attachments

### Images

pasaran shows images in terminals with the kitty graphics protocol: kitty and Ghostty. pasaran does not show images in tmux.

- An image is an attachment of the note, `![alt](:/ID)`, or an absolute path to a local file. pasaran does not load images from the internet.
- The formats are PNG, JPEG, GIF (the first frame), and WebP.
- An image shows at its natural size. If it is too large, pasaran makes it smaller to fit the width of the pane and `image_max_rows`. pasaran never makes an image larger.
- An image alone on its line replaces the line. An image in a line of text shows below the line.
- `enter` on a selected image opens it in the image viewer. `backspace` goes back to the note.
- In edit mode, the line with the cursor shows its source, and its images do not show.
- Without image support, pasaran shows `📷` and the alt text, or the file name if the alt text is empty. An attachment that is not on this computer yet shows `(not downloaded yet)`. A missing attachment shows `(missing)`, and an attachment that pasaran cannot decrypt shows `(cannot show)`.

pasaran decrypts images in memory only.

### Other attachments

`enter` on a link to an attachment that is not an image opens it in the default application of the system. pasaran writes the file to a private folder in `$XDG_RUNTIME_DIR` and deletes it when pasaran quits.

### Attach a file

`ctrl+p` in edit mode opens the Insert file picker. In vim mode, `:img` also opens it.

- The picker starts in the last folder that you used. It shows folders, images (PNG, JPEG, GIF, and WebP), and PDF files. The first line shows the folder.
- `↑` and `↓` move. `→` opens a folder, and `←` goes to the parent folder. Type text to filter the names. `enter` attaches the file, and `esc` closes the picker.
- The right side of the picker shows the image under the cursor. Without image support, it shows the file size and the size in pixels.
- pasaran adds the file to the note as an attachment, and inserts its link below the cursor line. The link text is the file name.

### Paste an image

`ctrl+v` in edit mode attaches the image in the system clipboard. Its name is `pasted-YYYY-MM-DD-HHMMSS.png`, or `.jpg`, `.gif`, or `.webp` for the other image types. pasaran reads the clipboard with `wl-paste` on Wayland, `xclip` on X11, and `osascript` on macOS. If the clipboard has no image, `ctrl+v` pastes text.

### Unused attachments

When no note links an attachment for 10 days, pasaran deletes it. A note in the Trash and a conflict note also link their attachments. pasaran does this at start, after the first sync, and the sync deletes the attachments in the sync folder too. The status line shows the number of deleted attachments. Set the number of days with `attachment_cleanup_days`. `0` stops the deletes. While pasaran cannot decrypt a note, it deletes no attachments.

## Mouse

- The wheel scrolls the pane under the mouse.
- In view mode, a click on a checkbox changes it, and a click on a link follows it. A double-click edits the line. A double-click on a checkbox does not change it.
- In view mode, a drag selects text, and pasaran copies it to the system clipboard when you release the button. The copy is the markdown source of the selected text: `**`, `- `, and other marks are in it when the selection includes them. A code block row gives its full source line.
- In edit mode, a click puts the cursor, and a drag selects text. In vim mode, a drag starts visual mode.
- In the tree, a click selects and a double-click opens.
- A right-click opens a menu for the note, the notebook, Trash, or the open note. The key of an entry also runs it.
- Drag a note or a notebook in the tree to a notebook or to Trash to move it.

## Themes

`T` opens the theme picker. A move shows the theme. `enter` keeps it and saves it in the config file. `esc` goes back to the theme in use.

The themes are: default, catppuccin-mocha, catppuccin-latte, catppuccin-frappe, catppuccin-macchiato, nord, dracula, gruvbox-dark, gruvbox-light, tokyo-night, tokyo-night-day, rose-pine, rose-pine-moon, rose-pine-dawn, one-dark, magenta-geode, coral-sunset, lavender-fields-forever, vt100, and vt52. The `default` theme uses the colors of your terminal. Your own themes show at the end of the list (see [Theme files](#theme-files)). Headings use the accent of the theme. Levels 1 and 2 have a bar to the full width, and levels 3 and 4 a short bar. The text of level 1 is in the middle of its bar. Levels 1 to 3 have bright bold text, and level 4 bold text in the text color. Each lower level has a fainter bar, in steps that are easy to see in all themes. Levels 5 and 6 have no bar: level 5 has bold accent text, and level 6 plain accent text.

### Theme files

You can add your own themes. Each file `~/.config/pasaran/themes/NAME.toml` is the theme `NAME`. It shows at the end of the theme picker, and `--theme NAME` works too. A theme file has these colors, as `#RRGGBB`:

```toml
background = "#1e1e2e" # required
foreground = "#cdd6f4" # required: text
accent     = "#89b4fa" # required: the title of the focused pane, headings, the cursor in the theme picker
border     = "#6c7086" # pane borders
selection  = "#89b4fa" # the selected row, mixed with the background
success    = "#a6e3a1" # strings in code blocks
dimmed     = "#585b70" # secondary text
error      = "#f38ba8" # errors
```

For an example, copy [docs/themes/everforest-dark.toml](docs/themes/everforest-dark.toml) to `~/.config/pasaran/themes/`.

pasaran makes the colors that you leave out from the other colors. Like the built-in themes, it moves colors that are too dark or too light so that you can read them. The name of a theme file cannot be the name of a built-in theme. pasaran reads the theme files when it starts. If a file has an error, the status line shows it.

To read the theme files again while pasaran runs, send it `SIGUSR2`, for example with `pkill -USR2 -x pasaran`. pasaran then shows the new colors of the theme in use, finds the files that you added, and goes back to your theme if its file was missing or broken at the start. A file with an error keeps the colors it had. So a program that makes color schemes from your wallpaper or your desktop can write the file from a template, send the signal after it, and pasaran follows it.

For example, for [Noctalia](https://noctalia.dev), copy [docs/themes/noctalia.toml](docs/themes/noctalia.toml) to `~/.config/noctalia/templates/pasaran.toml` and add a user template to the Noctalia config:

```toml
[theme.templates.user.pasaran]
input_path  = "templates/pasaran.toml"
output_path = "~/.config/pasaran/themes/noctalia.toml"
post_hook   = "pkill -USR2 -x pasaran || true"
```

Then run `noctalia msg templates-apply` once, and select `noctalia` with `T`.

## Config

The config file is `~/.config/pasaran/config.toml`. All keys are optional.

| Key | Default | Values |
|---|---|---|
| `sync_dir` | | The Joplin sync folder. pasaran writes it on the first start. |
| `theme` | `"default"` | A theme name. |
| `default_mode` | `"conventional"` | `"conventional"` or `"vim"`. |
| `image_max_rows` | `20` | The maximum height of an image, in rows. |
| `images` | `"auto"` | `"auto"`, `"on"`, or `"off"`. `"auto"` finds kitty and Ghostty. |
| `tab_width` | `4` | The number of spaces for one indent. |
| `sidebar_width` | `30` | The width of the tree, in columns. |
| `sidebar_sort` | `"title"` | `"title"`, `"updated"`, or `"created"`. |
| `sidebar_sort_desc` | `false` | Sort down. |
| `attachment_cleanup_days` | `10` | The number of days before pasaran deletes an attachment that no note links. `0` stops the deletes. |

The encrypted local copy is in `~/.local/share/pasaran` (`$XDG_DATA_HOME/pasaran`).

## Versions

pasaran uses [Semantic Versioning](https://semver.org). Before version 1.0.0, a minor version (0.2.0) can change keys, commands, and file formats. [CHANGELOG.md](CHANGELOG.md) lists the changes of each version. `pasaran --version` shows the version.

## Credits

pasaran started from [mded](https://github.com/biomassa/mded), a markdown viewer and editor for the terminal.

[Joplin](https://joplinapp.org) by Laurent Cozic defines the sync format and the encryption. pasaran is not part of the Joplin project.

The palettes of the themes come from [tideui](https://github.com/allisonhere/tideui) by Allie Bayless (MIT license).

## License

[MIT](LICENSE)
