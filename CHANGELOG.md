# Changelog

This file records all notable changes to this project.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.0] - 2026-12-07

### Added

- The start screen also finds OneDrive and Nextcloud folders, and shows the cloud of each sync folder. `other cloud folder…` replaces `other Dropbox folder…`.
- `new sync folder…` can make the folder in each cloud that pasaran found.
- pasaran imports the conflict files of OneDrive and Nextcloud, as for Dropbox.
- The README tells how to use OneDrive and Nextcloud with the Joplin phone apps.
- pasaran deletes the attachments that no note linked for 10 days. It does this at start, after the first sync. `attachment_cleanup_days` sets the number of days.
- When the tree cursor moves to a note, or you click a note, the note opens for viewing. The focus stays in the tree.

### Changed

- The sync warnings about a bad conflict file start with `conflicted copy`, not `Dropbox conflicted copy`.
- The focused pane shows its title as a chip in the accent color. The borders stay gray.
- Edit mode hides a first line that repeats the note title, as view mode does.

## [0.1.0] - 2026-12-03

### Added

- The first version of pasaran, a Joplin-compatible notes client for the terminal. pasaran started from mded 0.3.4.
- Sync with a Joplin sync folder on the disk, usually in Dropbox. pasaran and the Joplin apps can use the same folder.
- End-to-end encryption (E2EE): pasaran reads and writes encrypted items, and can make a new encrypted sync folder.
- An encrypted local copy of the notes. One master password unlocks the copy and the E2EE keys.
- Start screens: choose the sync folder, make a new sync folder, and type the master password. `--pick-folder` chooses the sync folder again.
- Automatic sync: at the start, 3 seconds after a save, every 5 minutes, when the sync folder changes, and when the terminal gets the focus. `F5` syncs at once.
- Conflicts as in Joplin, in the `Conflicts` notebook. The notes of Dropbox "conflicted copy" files also go there.
- The notebook tree: new notes and notebooks, rename, move, Trash with undo and restore, a filter, and a sort by title, updated, or created.
- Notes save 1 second after you stop typing.
- Attachments: images show in the note (kitty and Ghostty), `enter` opens an image in the viewer, and other attachments open in the default application. Images never get larger than their natural size.
- `ctrl+p` attaches an image or a PDF. `ctrl+v` attaches an image from the clipboard.
- Links to notes open the note, and the tree goes to it.
- Mouse: right-click menus in the tree and the note, and drag a note or a notebook to move it.
- The next start shows the open note, its mode, the focus, the open notebooks, and the cursor position in each note again.
- A help screen (`?`, `F1`) with the keys of view mode, edit mode, vim mode, the tree, the Insert file picker, and the mouse.
- `T` opens the theme picker from the tree and the note.
- `ctrl+`` shows or hides the notebook tree.
- The tree has an empty row before each top-level notebook, Trash, and Conflicts.
- In view mode, `←` moves the focus to the tree. In the tree, `→` on a note opens it and moves the focus to it.
- CI on GitHub Actions: gofmt, go mod tidy, go vet, build, and tests with the race detector.

### Removed

- The file mode of mded: the file sidebar, open a file by its path, `:e FILE`, `:w FILE`, and the `show_hidden` setting.

[Unreleased]: https://github.com/biomassa/pasaran/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/biomassa/pasaran/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/biomassa/pasaran/releases/tag/v0.1.0
