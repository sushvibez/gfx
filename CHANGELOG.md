# Changelog

## Unreleased

- `ui/workbench`: `SetRuns` gives the main menu "Run" and the start button in the title bar the project's programs: run (Shift+F10), run again (Ctrl+F5), stop (Ctrl+F2), a list to choose from and "Edit configurations...". The program that uses the workbench starts them and shows what they write. What comes with the project's files is run only after the user has seen the command, its folder and the values from the file, and again after a change. The value of a variable that is typed there stays in the settings folder (`runs.json`); the project's file gets its name. `OpenPlace` shows a place that a program has written, looking for its file in some folders, the project and among its files.
- `core/runs`: configurations to run a project with, in a file of the project (Go packages, scripts of package.json, Make targets, commands), the command that comes out of one, and what a project's files offer to run. Nothing is started. What the package does not know in a file stays there, and a file that another program has changed is not written over.
- `core/place`: finds "main.go:12:5", "app.ts(3,7)" and `File "tool.py", line 9` in what compilers and other programs write, and the files that are meant.
- `core/procs` lists the computer's processes with their memory and processor time, as the system's own monitor counts them (Windows, Linux). One call reads them all; a `Meter` gives each one's share of the processors between two readings, and nothing runs in between. `Reading.Under` finds what a process has started. `End` ends one, and never another that has got its number since.
- `ui/workbench`: a list can have columns of figures (`RowList.Columns`, `Row.Cells`). The Window menu has "Open tabs", to go to any of them, and "Close other tabs" (`tab.closeOthers`). An empty id in `Options.Menu` is a line between a program's entries under Help.
- `script/gml`: **fixed** two leaks: a page kept the elements of every frame it had built, up to 0.7 MB each, as long as it was open. A handler in a box with properties of its own held the box's element of the frame before, whose handlers held the one before that; and the list of items that read `activeFocus` kept every instance of a component.
- `gpu`: `DriverBlocks` lists the blocks of memory that the graphics driver holds in the process (Windows), which is more than `AllocatedBytes`. A device on Windows asks for 100,000 bindings in place of a million, which takes 55 MB less. A burst of uploads waits for the GPU after every 16 MB, so that the GPU library doesn't take a second, larger block for them, which it would keep.
- `ui/shell`: `Options.OneSample` draws a 2D window without the multisampled picture, some 90 MB at 2880x1760, and with one more block of 256 MB where that no longer fits the first. `render`: `Renderer2D.SetSmoothPaths` gives paths and vector pictures soft edges without multisampling. **Changed** `ui/workbench`: a window with a tool that draws in 3D (`Tool.Scene3D`) is drawn so, and all captures are.
- `render`: `View3D` waits for the GPU before it makes its targets anew in another size, so that the old and the new ones don't stand side by side.
- `ui/workbench`: the main menu has Git, when `GitTool` is registered. Its commands (`git.log`, `git.history`, `git.last`, `git.compare`, `git.commit`, `git.push`, `git.pull`, `git.fetch`, `git.newBranch`, `git.switch`, `git.merge`, `git.delete`, `git.undo` and others) read, or say exactly what they will change and ask. None forces anything or writes over work that is in no commit, and nothing is done when the repository has changed since the question. The Git window has a part "Compare": the folder against the main branch, another one or an earlier moment. `Options.GitInUse` says who else is at work in the folder, `Options.GitSince` gives moments to compare with. `CompareLast` and `CompareSince` open such a comparison. Lines of a list in a question are close together. A branch whose commits are nowhere else is deleted after a second question that names them; the command that brings it back is told, and goes to `Options.Log`.
- `ui/git`: `Repo.Commit`, `Push`, `Fetch`, `Merge`, `Switch`, `NewBranch` and `Delete` change a repository, most of them by a plan that was read before (`Work`, `PlanPush`, `PlanMerge`, `PlanSwitch`, `PlanDelete`). They refuse with `ErrMoved` when it is out of date. `MayChange` lists the programs that a change can start here, hooks among them. `Compare`, `Before`, `Main` and `Committed` read. `Since` is a difference between the folder and a commit.
- `ui/git`: **changed** a repository whose own settings name filters is not asked anything until `Allow` is called for them: git would start them. It is a `*ProgramsError` that lists them. The user's own settings are not asked about, and what else a repository can name (hooks, fsmonitor, transports, ssh, pagers, external differences) is never started. What changed inside a submodule no longer counts for the repository around it. `ui/workbench` puts the question once for a folder and keeps the answer (`git-programs.json`); without a yes there are no marks and the Git window says why. Git 2.26 or newer is needed. `Repair` and `Init` go by it too, but a new repository does not go by the settings of one around it. `MoveProject` takes the answers along.
- `ui/workbench`: the file tree says what Git says of each file: new, changed, in conflict or ignored, by the name's colour and a letter at the end of the row; a folder has a dot when something in it has changed. Tabs have the colour too, and their tips the word. A button above the tree and the command `git.marks` explain them. It is one `git status` for each repository, without locks, when the project opens, after notices of changes that can matter, and when the window comes to the front; none while the project is hidden or in a folder that is synced to a cloud drive. Repositories inside the project (submodules, worktrees, others) have theirs once the tree shows them, up to 64. Where it takes long to find what is ignored, that is asked for less often. The branch shows from the start now, not only after the Git window was opened. `Row` has `Mark`, `Dot` and `State`. `ui/theme`: `Colors.New`, `Changed` and `Conflict` can be read on every row and tab of every theme.
- `ui/workbench`: `Lend` shows a tool window for as long as something needs it, and `GiveBack` brings back the one whose place it took, unless the user has changed that side meanwhile.
- `ui/workbench`: `Row.More` are lines below a row's label, and `RowList.Fit` shortens the labels to the list's width, where it scrolled sideways. An `Optioner` puts entries of its own at the top of its pane's options menu. `NotesOptions.Docked` opens the notes at their side, not as a tab.
- `ui/workbench`: the File menu's "Properties" has "Project properties" and "File properties", and the windows and the commands are called the same. `Options.FileKind`, or a `Describer`'s method `Kind`, gives a word in place of "File"; a folder's are "Folder properties".
- `ui/workbench`: the main menu has Edit: undo, redo, cut, copy, paste, select all, find, replace, find and replace in files, go to a file or line, add to the notes. It works on the text field that had the keyboard, else on the pane, if that is an `Editor`, else on the tab in front. `ui`: `EditAction` names what such a menu does; `InputState` and `codeview.View` have a method for it, and `UI.FocusedField` is the field with the keyboard.
- `ui/workbench`: "Find in files" leaves out the files of `Options.NoViewer`.
- `core/files`: `RewriteIf` writes a file only if its contents are still the ones last seen, and compares once more in what it took away (by a second name on Windows, `renameat2` on Linux): a change by another program while a large file was being saved was lost, and now stays, with `ErrChanged`. `core/textbuf` and Replace in `core/search` write with it. `Rewrite` keeps a file's streams, creation time and compression on Windows and the extended attributes on Linux; `Rewritable` says beforehand what could not be kept (a file that Windows encrypts), and such a file is not written. Files with names as long as the system allows can be saved. What a killed program has left beside a file goes with a later save. A link to a link that leads nowhere is refused, not replaced.
- `core/textbuf`, `ui/codeview`: after `ErrChanged`, `Again` and `Doc.Check` look at the contents: a change that left size and time as they were could neither be saved over nor decided about. `ui/workbench`: Replace in files changes what its question was about, and is offered once the search has ended.
- `ui/workbench`: the text files that `FileTool` shows can be edited. Their tabs have a dot while something is not saved; Ctrl+S saves (`file.save`), Ctrl+Shift+S saves everything in every open project (`file.saveAll`), and closing a tab, a project or the window asks. Where another program has changed the file too, the tab asks whose text to keep, and nothing is written before. A file that is too large, marked read-only or not the user's to write says why it can't be edited. A page shows the text as it is typed. A pane of a program's own can be a `Keeper` too. `OpenAt` shows a letter in a line.
- `ui/workbench`: "Go to file..." (`file.goto`, Ctrl+P) finds the project's files by a few letters, the last opened first, and `name:12` a line. `SearchTool` finds in all files of the project (Ctrl+Shift+F) and replaces there (Ctrl+Shift+H), after a question; what is unsaved in tabs is searched, changed and left unsaved.
- `ui`: under an open `Modal` with a scrim nothing gets drags, flicks, pinches or the wheel any more. A press on a dialog's button could start a drag in what was behind it.
- `ui/codeview`: when a `Doc` takes over what is on disk, a selection stays only where its text is still the same.
- `ui/workbench`: a main menu, File, Window and Help, in the title bar's place for the project while it is open: by its button, or Alt (`app.KeyMenu`), then the arrows or a title's first letter. Menus can have menus beside them (`MenuItem.Items`), and what can't be done now says why (`Command.Why`, `MenuItem.Why`, `WhyNot`). New commands: `file.new` (Ctrl+N; `Options.NewFile` makes files of a kind), `file.open` (Ctrl+O), `file.save`, `file.saveAll`, `project.new`, `settings` (Ctrl+Alt+S), `properties` (Alt+Enter), `project.properties`, `export` (Ctrl+E), `help.keys` and `help.about` (`Options.Version`, `About`). **Changed**: "Open folder" and "Close folder" are "Open project" and "Close project"; `Options.Menu` goes under Help.
- `ui/workbench`: the settings are one window with pages, themes first. `AddSettings` adds a program's page of switches, folders and buttons, `OpenSettings` opens one; Cancel takes everything back. A pane says more about itself as a `Describer` and offers other forms of its content as an `Exporter`; `SetDescriber` and `SetExporter` do so for files by extension.
- `ui/workbench`: a program can rename a project with its folder: `WindowConfig.Rename` puts the command into the File menu, `Window.CloseProjectThen` closes the project for it, and `Window.ProjectMoved` or `MoveProject` take the layout, the notes, the lists of projects and their order along. `Window.Post` runs work on the UI goroutine whichever project is open by then. `PromptValid` is a prompt that says what is wrong with an answer.
- `ui/workbench`: `Options.NewProjects` makes "New project" a form: name, folder, what it begins with (`ProjectKind`), a Git repository, and something of the program's own to start in it with a text that the user sees first. `ui`: `UI.MultilineFocused` tells a host that Enter is a new line now.
- `ui/git`: `Repo.Init` makes a repository. `Linked` finds a repository's linked worktrees without Git, `Repo.Repair` writes their paths anew after a move.
- `render/pdfout` writes PDF files: text in an embedded TrueType font, which can be searched and copied, pictures and rectangles. No window or graphics library is needed.
- `ui/workbench`: `print` in the File menu makes a PDF and opens it in the system's program: text with line numbers in the light theme's colours, and pictures. A pane prints itself as a `Printer`, `SetPrinter` does so for files by extension, and `PrintPicture` sets a picture on a page.
- `render`: `WrapText` breaks a word over as many lines as it needs. One longer than two lines, such as a path, ran out of its box.
- `app`: `KeyMenu` is Alt pressed and let go by itself, on Windows and Linux. A chord, a click or a turn of the wheel in between makes it none. On Windows it no longer opens the window's system menu; Alt+Space does.
- `ui/workbench`: the tab of a file that has not been shown since the start has the file's name, no longer "File".
- `ui/workbench`: open projects are listed by what happened in them last, in the dropdown, in the Projects tool and in the question about work when the window closes; the order survives a restart and stays while a list is open. What the user does counts, and what `WindowConfig.Activity` says: a project that needs the user comes first, then those at work, and those in which nothing runs stand apart, with "Close" on each and "Close all of these". `Window.ByActivity` is the order. After `CloseProject` the project that was used last shows, not the neighbour. The Projects tool lists the open ones first, then the recent ones.
- `ui/workbench`: a question with many answers is as wide as its buttons, or has them below each other where the window is too narrow.
- `ui/workbench`: `Workbench.Choices` is `Empty` with several buttons, for a pane that says why its file does not show.
- `ui/workbench`: `Options.NoViewer` names the endings of files that only another program shows, such as ".stl", even where they are written as text. They show the page with the ways out, their content is not read, and nothing offers it as text. A `Viewer` or an opener for one of them wins.
- `ui/workbench`: `Sign` is a small mark beside a name, in two shapes: `Waits`, a filled dot, and `News`, a ring, for what the user has not looked at yet. `Row.Sign` and `MenuItem.Sign` have one, and `Workbench.Sign` draws it. `WindowConfig.News` says it of a project, beside `Attention`: at the project's name in the dropdown, and in the title bar for the projects that do not show. A `Tool.Badge` of severity `Info` is a ring too.
- `ui/workbench`: `Row.Button` is a line of a list that acts on one click where the others open on two, and a screen reader is told what stands behind a line's name.
- `ui/workbench`: **changed** `WindowConfig.Leave`: its `then` takes a function that runs once nothing can be cancelled any more, just before the projects close, or nil. What a program ended in `Leave` was ended even if the user cancelled the question after it. `Window.Asking` reports whether a question waits for an answer.
- `ui/workbench`: a program may hide its window where the user closes it (`WindowConfig.Closing`, `Window.Hide`, `Show`, `Hidden`, `InFront`); nothing is drawn meanwhile and all else goes on. `WindowConfig.Frame` runs after each frame's work. The command that ends the program is called "Exit". `app.Window.Raise` shows a window and brings it to the front; `ui/shell`'s hook `Paused` stops the drawing.
- `app/tray` is an icon in the system tray, with a menu and a tooltip, and the system's notifications with a click handler. It needs no window and no graphics library. Windows: the shell's notification icon, sharp at every scale, there again when the Explorer has started anew. Linux: `org.freedesktop.Notifications` and StatusNotifierItem over D-Bus, without a C library; `HasPlace` says whether the desktop has a place for icons. The web: `ErrNone`. New dependency, on Linux only: github.com/godbus/dbus/v5 (BSD-2-Clause).
- `ui/workbench`: a double click on a tab gives its group the whole window; another, Esc where nothing else takes it, or showing something outside the group brings back what was there. Also "Expand" in the tab's menu and Shift+F12 (`tab.expand`). `ui/dock`: `Layout.Expand`, `Expanded` and `Restore`; it is not saved.
- `ui/workbench`: `AskCareful` asks about what can't be undone: Enter is Cancel.
- `ui/workbench`: `EditName` and `NameField` edit a name where it stands: Enter keeps it, Esc gives up.
- `core/textbuf` holds a text while it is edited, without a user interface: a rope with a line index, so that an edit costs the same in a file of a hundred lines and of two million, or in one line of a megabyte. `Buffer` has undo by words with several cursors and a limited memory, and knows when the text is again what was saved. `Read` and `File.Write` keep every byte that was not touched (line ends, also mixed ones, byte order mark, bytes that are no UTF-8; UTF-16 and Windows-1252 as well) and never write over what another program has changed meanwhile.
- `core/folder` finds the files of a folder that somebody works on. `Walk` leaves out what Git is told to ignore (every `.gitignore`, also above the folder, and the repository's own exclude file), what links lead to, and what a sync client has yet to fetch; a `Filter` takes patterns such as `*.{c,h} !test/`. `List` keeps the names up to date with `core/watch`, and `Names.Find` ranks a hundred thousand of them by a few typed letters.
- `core/search` finds a text in the files of a folder, a few at a time and at low priority, with the options of the search bar: results come file by file with line, column and the text around, stop at once with their context, and say what was left out (no text, too large, not on this PC, too many). `Apply` puts another text in place of the chosen matches, only in files that still have what was searched; for documents with unsaved changes it gives the edits.
- `ui/results` shows them: grouped by file, matches marked, what comes in their place beside them, with boxes to choose; keys, copying and roles for screen readers.
- `examples/editor -folder dir`: quick open (Ctrl+P), and find and replace in all files (Ctrl+Shift+F, Ctrl+Shift+H).
- `ui`: `UI.Focus` tells the fields that they have got or lost the focus (`HasFocus`, `OnBlur`), as a click and Tab do.
- `core/files`: `Online` and `Plain` tell of a file, without opening it, whether it is on this PC and whether it is a usual one. `core/textbuf` and `Rewrite` read and write files that a sync client keeps, which they refused where Windows shows the client's mark. `Quietly` gives a goroutine that goes through many files little priority.
- `examples/editor`: a small text editor, with what a program adds around a `Doc`: saving on another goroutine, a mark for unsaved work, and the questions when the file was changed elsewhere and before the window closes.
- `ui/codeview`: with a `Doc` for its source a `View` is an editor: typing, selecting, undo, cut, copy and paste, whole lines moved, duplicated, indented and made comments, indentation that goes on by itself, matching brackets. Colours follow from the changed line on, and only as far as what is in sight needs. A `Doc` saves itself in the background, takes over what another program has written while the cursor stays in its place, and asks (`DiskChanged`) where that would lose work. Several views can show one. In every view a selection that began with a double or triple click goes on by words or lines, scrolls on while the pointer is held outside, and grows with Shift and a click. `ui`: `Graphemes` and `PasteText`. `ui/syntax`: `Lang.Comment`.
- `ui/codeview`: find by case, whole words, regular expression and in the selection (`FindWith`, and switches in the search bar), and in a `Doc` replace: one, or all as one step (`OpenReplace`, `ReplaceOne`, `ReplaceAll`). The search fields can be edited anywhere, not only at their end. Searches go on in the background while the text is edited. A match over the cut of a very long line is found too.
- `app`: in a browser key events have `Alt`, so that AltGr characters can be typed in text fields, and on a Mac the Command key comes as Ctrl (`MacKeys`).
- `core/files`: `Rewrite` replaces a file's contents by way of a new file beside it, and keeps its mode, owner, access list and links.
- `ui/workbench`: a pane with a `Header` method has something of its own, such as its tabs, beside the title of its docked tool window.
- `ui/theme`: `Colors.PopupRow` is the row of a menu under the pointer, and always differs from the menu; in Dracula and Solarized dark it could not be seen. `ui/workbench` uses it for menus, the palette and lists in dialogs.
- `core/watch` tells which files and folders have changed, by the system's notices (Windows, Linux) and never by looking again and again: gathered for a moment, with one "look at everything" where the system has lost some. `ErrNone` says that there are none here. `core/files`: `Open` reads a file without keeping others from renaming or deleting it.
- `ui/workbench`: the project that shows is watched. Whatever a program makes, changes, renames or deletes shows at once in the file tree, the open tabs, the Git window and the notes; only the folders concerned are read, and Git is asked less often the longer it takes. In a folder that is synced to a cloud drive a notice reads folders only, no files. Where there are no notices, all is looked at when the window comes to the front, as before. `ui/codeview`: `View.Replace` keeps the selection while its text is the same.
- `ui/workbench`: `Window.Load` makes the workbench of an open project ready without showing it. `Window.SetTitleButton` puts a button of the program's own into the title bar, for something that is there only at times. `Window.QuitThen` closes the window for a reason of the program's, asking only about work in the panes, and `WindowConfig.Front` is called whenever the window comes to the front. `Choose` takes any number of answers. `ChooseFolder` asks for a folder with the workbench's picker, for more than opening it.
- `ui/workbench`: Esc, Cancel and a click beside the chooser of themes go back to the theme and the switches of before; "Done" keeps what was picked.
- `ui/workbench`: "Delete..." in the Files menu and the Del key delete a file or a folder, after a question that says what is in it, what of it is open and what Git does not have; Enter is Cancel there. It goes to the system's bin, and only where there is none, and after saying so, for good. Links are deleted and not followed. The project's folder and `.git` can't be deleted.
- `ui/workbench`: a tab closes when its file is gone and stays away for two seconds, whoever deleted it, with one line in the status bar; it stays with unsaved work in it, and when a whole drive is away. Remembered tabs whose files are gone don't come back. `Filer` does the same for a pane of a program's own.
- `core/files`: `Replace` renames a file over another and, on Windows, tries again for a quarter of a second while a program such as a virus scanner reads the old one. Settings, window layouts, notes and saved games are written with it.
- `app.Trash` moves a file or folder to the recycle bin, or the desktop's trash on Linux, and never deletes for good: `ErrNoTrash` says there is no bin. `HasTrash`, `InUse` and `IsLink` tell beforehand what to expect.
- `ui/workbench`: "Open as text" and "Show the text" are offered only for files whose content is text, in the Files menu and in the tab. What is no text and can't be shown offers the system's program and file manager; a picture that can't be read says so, and shows its text if it is that.
- `render`: a clip inside a rounded one (`PushClipRound`) keeps the round corners that it reaches into; it lost them, so content that clips itself drew over the corners of the card it is in. In `ui/workbench` every pane is cut by its panel's corners. Clips that differ only in their box share one shape on the GPU.
- `ui/workbench`: `Tool.Fixed` is a tab that stays: no x and no Close, first in its group and in view while the others scroll, and back in a layout that was saved without it. It can still be moved, and hidden at a side. New command "Close all tabs" (`tab.closeAll`); it and "Close other tabs" leave fixed ones, and ask for one tab after the other where one has work in it.
- `ui/theme`: colour themes for whole windows, as data. A `Palette` says the surfaces, text, accent, marks, code and a terminal's sixteen colours; `Theme` works out the rest. Built in are a dark and a light grey of our own and Catppuccin, gruvbox, Solarized, Nord, Rosé Pine, Dracula and Tokyo Night with their light sides (NOTICE has the sources). A test holds each against the contrast it needs. `ui/workbench`: "Themes..." chooses one with a small picture of each, applied at once, or follows the system with one for dark and one for light; `Options.Themes` adds a program's own, `Options.ThemeSwitches` its switches beside them, `Workbench.Theme` is the one in use. `SetTheme` and `Options.Theme` take an ID; "dark" and "light" are the greys, which are what a window has at first in place of the violet ones. The commands `theme.dark` and `theme.light` are gone. `app.SystemDark` asks the system (Windows, Linux by its settings portal, the web) and `app.SystemSettings` tells that a setting changed.
- `ui/workbench`: the file tree, and every list made of `Row`s, shows its scrollbars for as long as it overflows, beside and below the rows, not only while it moves; a thumb can be dragged and a press beside it goes there. Long names and deep folders scroll sideways (Shift+wheel, touchpad, the bar) where they were cut off. `ui`: `ListEl.Bars` and `ListEl.ContentWidth` do this for any vertical list; one without them is as before.
- Memory. `gpu`: `Device.Allocations` lists the live buffers and textures, the largest first, with what each is and which functions made it; `AllocatedBytes` is their sum. `render`: a `Renderer3D` makes its shadow maps when something first casts into them, and until then holds none of their 36 MB; the picture is the same. `ui/shell`: a window that is maximised no longer makes the GPU library take a second block of memory (256 MB), and one whose 3D work is all offscreen (`Offscreen3D`) has no depth texture of its own; `Encode3D` is given nil for it. `app.MapFile` gives a file's contents without reading it into memory, and fonts are opened with it. `ui/workbench`: `Workbench.Device` and `Capture.Device`.
- `render`: the renderers that `New3D` makes for one device and format share their pipelines, as `Post`s did. The first is built as before; another view or a view cube on the same device does not compile them again. `ui/workbench`: `NewCaptureRenderer` is what a `Capture` draws with, for several captures, and `ShareCaptures` lets a program of tests use one for all.
- `ui/workbench`: `NotesTool` is a notes pad for each project: plain text that saves itself in the settings folder, `NoteTarget`s it can be sent to in one piece, and a list of what was sent, to bring back. Two windows on one project do not overwrite each other's text. "Add selection to notes" (Ctrl+Shift+N, and the menu of files and differences) adds the selected text with its file and lines; `AddToNotes` does it from a program, and a pane that is a `Selecter` takes part. `Tool.Tab` puts a tool's icon on a rail and opens it as a tab; `PaneHeight` is there beside `PaneWidth`. A text field no longer keeps the keyboard when another pane gets it. `ui/dock`: `Layout.AddTabTool`. `ui/codeview`: `SelectedLines`.
- `ui`: a text area lays out long text in time that follows its length, and only when the text, the width or the font has changed; it measured every start of every line, at every paint. Page Up and Page Down move in it, and pasted line breaks arrive as "\n". `InputState.AppendText` adds text at the end, undoable, without moving the caret; `CopyText` puts text on the fields' clipboard. `render`: `Renderer2D.PrefixWidths` measures every start of a text in one pass.
- `app.Window.SetIcon` takes an icon in several sizes. `ui/workbench`: `Options.Mark` is a logo that is a picture, drawn for the display's scale.
- `ui/workbench`: `Offer` adds a pane's tab without taking the front or the keyboard, `TabIDs` lists the tabs. `Options.LayoutRevision` and `UpgradeLayout` let a program change where its tools first are for layouts that are saved already, once. `Options.Menu` adds commands to the main menu. `Tool.Share` opens a tool at the bottom with a share of the window's height; the Git window takes 45 %. `ui/dock`: `Layout.AddTab`, `RemoveTool`, `GrowBottom` and `Revision`.
- `ui/workbench`: the Git window shows the log with its graph (search by text or hash, filters for branch, user, date and path), branches and tags, a commit's files and message, the changes in the folder, and worktrees, which open as projects. `DiffTool` shows a difference in a tab: colours, both line numbers, what changed within a line, next and previous change (F7), the whole file, white space ignored. The Files menu has "Show its history". It only reads. `ui/git` is the package below it: `Repo` asks the user's git without locks, prompts or fetching, `Graph` lays out the lines of a log, `ParseDiff` makes a difference a `codeview.Source`.
- `ui/workbench`: files are opened. `FileTool` shows each in a tab, to read: text with line numbers and colours, pictures (PNG, JPEG, GIF, BMP, WebP, SVG) with zoom, and whatever a `Viewer` adds, such as Markdown pages (`md/mdpane`). What is not text says so and can be opened as text. `Workbench.OpenFile`, `OpenAsText` and `OpenLine` open one. `Refresh` looks again at files, folders and the repository; the window does so by itself when it comes to the front, and never on a timer. A `Statuser` pane has the status bar's left end.
- `ui/codeview`: a view of long text that lays out only the rows in sight, with selection, copy, search and go to line. A line of any length and a file of millions of lines are drawn at the same cost. `ui/syntax` colours about forty languages line by line.
- `md/mdrender`: `Images.Root` keeps a document's pictures to one folder and off the network. Pictures of more than 120 million pixels are not decoded.
- `render`: `SVG.Picture(n)` draws an SVG into a square image on the CPU. `ui/workbench` uses it to give the window its `Logo` as icon.
- `ui/shell`: the CJK, symbol and emoji fallback fonts are looked for in a `fonts` folder beside the program first, so an installed program finds them whatever folder it is run in.
- `app`, `ui`: files dragged in from another program (Windows so far). `Window.AcceptFiles` and `FileDrops` report them, `ui/shell`'s `Options.AcceptFiles` turns them on, and a `ui.DropZone` that accepts `ui.Files` gets them. `app.ClipboardFiles` returns the files copied in a file manager. `app.ClipboardText` on Windows is now "" when the clipboard holds something that is not text; it gave the program's own last copy.
- `ui/workbench`: `NewWindow` holds several projects in one window, each a `Workbench` with its own layout, panes and state. The title bar's dropdown (and Ctrl+Alt+PgDown/PgUp) switches between them without closing anything; a project out of sight draws nothing, its posted work still runs, and a dot says when one waits for the user (`WindowConfig.Attention`). The open projects are there again at the next start, loaded when first shown. New beside it: `Workbench.Window`, `Shown`, `OnShow`, `OnClose`, `Choose` (a question with two answers), `Prompt` (one answered with a line of text), `NewWindowCapture`, and `MenuItem.Detail` and `Note`. A workbench by itself works as before.
- `ui/navcube`: `Options.Up` (`YUp`, the default, or `ZUp`) makes the cube and its axes for a world with +Z up, Front facing −Y; `Up.SnapAngles` and `Up.ViewProj` are the package's functions for either. Yaw and pitch keep their meaning, and nothing changes for an app that does not set it.
- `app`: `Options.EmbedsWindows` (also of `ui/shell` and `ui/workbench`) lets a program show windows of another program inside its own on Windows: it keeps the window's redirection bitmap, which gfx leaves out by default, and clips children. The default is unchanged. `Workbench.ReservedKeys` lists the shortcuts such a pane has to catch in the other program and hand to `Key`.
- `app`: on Windows a drag keeps the mouse until the last button is up, so it goes on outside the window or over a child of another program and its release arrives, as on X11; the cursor's shape still follows during it.
- `ui/workbench`: the window of a tool that is worked in all day: title bar with the project, icon rails, tool windows docked left, right and bottom, tabs that split, status bar, menus, a command palette, rebindable shortcuts, a dark and a light theme. The user moves panes by drag or menu and each project folder keeps its layout. A program registers `Tool`s that make `Pane`s, and may add the ready-made Files, Projects, Problems and Git windows; `ListPane` is the start of a list or tree of its own; `NewCapture` draws it headless. A tool's `Keeper` has its unsaved work asked about before a pane, project or window closes (`WhenSaved` for a program's own steps), `OnProject` tells of a change of folder, `FilesChanged` has the Files tool read again, and a pane that takes raw pointer input gets a `MouseCancel` when a popup or a hide ends it. `ui.UI.PopupOpen` says whether a menu or dialog is up. `ui/dock` (the layout as plain data, with its files) and `ui/keys` (who gets a key press) stand alone. `examples/workbench` is a small program; `docs/ui.md` has the section.
- `app`: shortcuts on digit and symbol keys arrive: Alt+1, Alt+/, Ctrl+[, Ctrl+\ and Ctrl+Shift+- (`_`) on Windows, where they were dropped (Ctrl+digit already came), and the same Ctrl chords on X11, which also reports `KeyEvent.Alt` at last, so Alt shortcuts work there. Alt with a character no longer makes Windows beep. `ui`: a text field does not type the character of an Alt chord (it did, for Alt+letter); AltGr characters type as before.
- `app`: `Window.Wake()` ends the wait of an idle frame loop from any goroutine, so what another goroutine left for the loop (a program's output, a finished read) is looked at once instead of within the 250 ms an idle `shell.Run` sleeps at most. Windows posts one empty message, X11 has a pipe beside its connection, and on the web and Android, whose loops never sleep long, it does nothing.
- `render`: an emitter's draw is built when the emitter is made. `Renderer3D.NewEmitter` builds the particle pass (two pipelines and the smoke atlas) and the two draw pipelines of the emitter's blend, and `Emitter3D.SetParams` the other blend's when `Additive` changes; they were built in the first frame that drew an emitter, which took about 400 ms on an integrated GPU (the slice's first frame: 402 to 431 ms, now 5.3 to 5.7 ms against 4.4 on `main` before it had an emitter). `Renderer3D.WarmParticles()` builds the particle pass before play for a game that draws `SetParticles`' sprites. These pipelines are now `PipelineEvent`s (`Pass` `"particles"` or `"emitter"`, the new `Name` field saying which: `"hard"`, `"soft"`, `"added hard"`, …) and `PipelineCounts` counts them, so a particle pipeline built in a frame is no longer invisible to a trace or to `slice -check`, whose line reads `pipelines 6 warmed, 0 on the render path` and is preceded by the load's time. A program that reads `PipelineCounts` and draws sprites without `WarmParticles` will see 2 on the render path where it saw 0 (roadmap G3-30, review round 1).
- `render/particles`: any finite `EmitterParams` runs in a time that follows its capacity. `Emitter.Step` writes at most a particle a slot (the last of the step's spawns to fall on each, as the compute pass does) and counts the others as spawned and replaced, where it wrote every spawn in turn and a rate of 1e12 a second did not come back. `SpawnTotal` stops at the largest `uint64` and never goes down, where a count past it was whatever the platform's conversion gave and `LiveAt` (`Emitter3D.Live`) walked the difference without end. The width of the speed range given to the compute pass and to `Spawn` is at most the largest `float32` (it was +Inf for a range from -3e38 to 3e38). `Emitter3D.StepTime` no longer converts a tick of more nanoseconds than a `time.Duration` holds, and an emitter's bounds are halved before they are added for the culling test. `render.ValidateEmitter` therefore refuses no number for being large; `docs/3d.md`, "Emitter files", has what the large ones mean (roadmap G3-30, review round 1).
- `render`: emitter files. A particle emitter's description (`particles.EmitterParams`) can be a source file a designer edits and diffs, `<name>.emitter.json`: a JSON object with a `version` and the type's own fields in its order (`rate`, `boundsLo`, `boundsHi`, …; `kind` as a word). `DecodeEmitter` reads one whole or refuses it by the field's name (an unknown field, a field twice, a `null` as a value or inside a vector, a vector of the wrong length, a number too large for a `float32`, more text than `EmitterFileMaxBytes`, 64 KiB, and what `ValidateEmitter` refuses: a number that is not finite, a capacity over `EmitterMaxCapacity`, a negative rate, inverted bounds); `EncodeEmitter` writes the one form of a description, one field a line, which reads back to the bit. `EmitterCooker` is the `content.Cooker` for those sources: it writes `emitter.json` (that form without the spacing, kind `EmitterKind` in the manifest), and has to be named before `content.DataCooker` in a cook's `Cookers`; `script/cmd/cook` cooks them. `examples/sceneeditor` edits the rate and the bounds of one in its inspector (`-emitter file`), with undo, and runs it in the viewport; `examples/slice` ships one in its content and runs it from the installed package (`-check` prints what ran). `docs/3d.md`, "Emitter files" (roadmap G3-30).
- `render`: baked indirect light in probe volumes. A `ProbeVolume` is an axis-aligned box with a lattice of `Probe`s (ambient cubes: the light a matt surface takes facing each of six directions) and a fade past each face (`FadeMin`, `FadeMax`); a `ProbeSet` holds up to `MaxProbeVolumes` (8) volumes and `MaxProbes` (4096) probes. `BakeProbes(scene, volumes, ProbeBake{…})` path-traces the trace scene's shapes on the CPU (the sun and the sky, `Bounces`, `Rays`, a `Seed`; the same bake to the bit for a seed; `ProbeBakeStats` says what it did; `ProbeBake.Progress` watches it and can stop it, with `ErrProbeBakeStopped`), `ProbeSet.Encode` and `DecodeProbeSet` carry a set as content, and `Renderer3D.SetProbes(set)` gives it to the material shader: a pixel inside a volume takes the eight probes round it in place of the frame's ambient term (`Ambient`, `SkyAmbient`, `SkyLight`), fading into that term past the volume's faces with no step; `ProbeStats` reports what is held, `ProbeSet.Light` is the same reading on the CPU, and `SetProbes(nil)` takes the probes away and gives the picture back to the byte. A set is checked when it is given or read (`ProbeSet.Check`: the budgets, and every value a finite light). Only the material pipelines read probes: `DrawMaterial`, `DrawInstanced` and a model's primitives that go down them, which is every primitive when `Renderer3D.ModelMaterials` is set (a level with a bake should set it; `examples/slice` does); the plain `Draw*` family, CPU-skinned models, particles and emitters are lit as before. Inside a volume `FrameSettings.TracedBounce` adds nothing, since a bake holds that bounce. Diffuse only (no baked reflection), static, sun and sky only, and light leaks through walls thinner than the probes' spacing. The probes are the eighth storage buffer of the material fragment stage, the last under WebGPU's default limits. The cost on an integrated GPU, the limits and the comparison with the reference tracer are in [docs/3d.md](docs/3d.md), "Baked indirect light".
- `render`: a budget for shadow map updates. Each `Render` already left out a depth pass (the sun's, each spot slot's, the sky map's) whose map held what the frame would draw; `Renderer3D.SetShadowBudget(n)` now lets one `Render` redraw at most `n` of the dirty ones (0, the default, is no limit and changes no picture), the longest-waiting first, none put off more than ceil(passes/n) − 1 Renders in a row. A map that holds nothing, a spot slot whose light changed and a pass the frame before did not have are drawn at once, outside the limit. A put-off sun's or sky map is read with the matrix it was drawn with, by the main pass, by every `Render` of the same `Begin` and by `Post`'s shafts and rain. `Renderer3D.ShadowStats()` reports each `Render` (`ShadowStats`: passes, reused, redrawn, deferred, forced, the limit, the longest wait and its bound, depth draws recorded and left, and which passes as sets of `ShadowPassSun`, `ShadowPassSpot` + slot and `ShadowPassSky`; `ShadowPassNames` spells a set).
- `render`: a character skinned on the GPU is in the shadow cache by its joint matrices and posed bounds: standing as it stood it costs no depth pass, and moving it redraws the passes its posed bounds lie in and no other. A caster that appears or leaves redraws only the passes whose light's volume holds it (a pass's signature no longer depends on where the frame keeps a draw). **Changed picture:** the spot lights' depth passes now draw skinned material casters, so a skinned model drawn through the material path casts a shadow from a lamp, where only the sun's pass drew it before. `Renderer3D.ModelMaterials` sends every model primitive down the material path (lamps light it, and it casts in their maps).
- `render`: foot placement. `NewFootIK(model, pelvis, ground)` and `FootIK.AddLeg(upper, lower, foot)` put an animated character's feet on the ground a caller's `GroundQuery` reports, lower the pelvis for the lowest foot and turn the feet to the ground's normal, at bounded per-tick rates (`FootSpeed`, `PelvisSpeed`), with no allocation per tick and the same poses for the same inputs. A foot in contact (`FootLeg.Contact`, `Grounded`) is within `FootTolerance` (0.02) of the ground, with five named exceptions (docs/3d.md); `FootIK.Reset` forgets everything carried, for a teleport or a cut that moves the character. A pelvis takes one placer (`NewFootIK` returns an error for a second), `AddLeg` on a removed placer is an error, and `IKRig.Remove` of a placer's pelvis goal takes the placer off, of a leg's goal that leg. A leg whose goal has a pole or a `Soft` is solved at every pose.
- `ffi`, `gpu`: nothing a native call reads or writes is on a goroutine's stack any more. A Go callback that ran inside a native call (wgpu's error, log and buffer-map callbacks), and Go's own function prologues on the way into one, could move the calling goroutine's stack and leave the native side with the old addresses: on Linux a call could lose its result, on every platform a descriptor or an upload could be read from where the stack had been. `ffi.Call`, `CallStack` and `CallF` make their pointer arguments escape on every platform, their own argument block is lent from memory that does not move, `ffi.Ptr` does the same for an address stored inside a block, and `ffi.Pool` lends blocks to paths that must not allocate. A native call costs about 20 ns more on linux/amd64 and the same on Windows; a warm frame allocates what it did.
- `gpu`: `Queue.WriteBlock(buf, offset, data)` writes a small block (up to 1024 bytes; larger ones are copied to the heap) that the caller built in a local, without an allocation. `Queue.WriteBuffer` of a local now allocates once per call, because the bytes may not stay on the stack: per-frame writes of a uniform struct should use `WriteBlock`.
- `ui/shell`: `Hooks.Active`, when set, says whether the hooks drive frames right now. A window whose `FrameStart` or `Encode3D` animates only some of the time (a launcher hosting a 3D mode) idles like an event-driven window while it returns false; nil keeps the old rule.
- `audio`: the mixer is rebuilt the way Godot's AudioServer and Unreal's Audio Mixer are; the API is unchanged and grows. The game never waits on the mix: a voice's volume, pan, bus and stop are atomics the mixer reads once a block, and a voice started joins a short queue it takes at the start of the next (there was one lock, held by the mixer through every chunk). The mix is in blocks of 256 frames (5.3 ms; it was 1024, 21 ms), rendered into a ring of two blocks that an output goroutine on its own thread hands to the device, so a late mix does not reach the speakers as a gap. Volume, pan and device-volume changes are ramped across a block, so a voice moved every frame does not click.
- `audio` (Windows): WASAPI, shared mode and event driven, on a thread joined to COM's multithreaded apartment and scheduled by MMCSS as "Pro Audio", with a 20 ms device buffer: about 36 ms from a sound started to the speakers by its own count (a block, the ring and the buffer), where waveOut held 85 ms. When the endpoint goes away (headphones pulled, the audio service restarted) or Windows makes another device the default (an `IMMNotificationClient`), it opens the default again, keeping time like the null device while there is none. The device's output loop runs on its COM thread, so a block goes from the ring to the device with no further hop and nothing allocated. waveOut remains the fallback (and the backend on 32-bit Windows), now with sixteen 256-frame buffers, the same 85 ms. The write logic is apart from the COM calls and tested on every platform against a fake device (`TestWASAPI*`). Not yet run on Windows.
- `audio`: buses. `Device.NewBus` makes one (volume, mute); `Sound.PlayOn`, `Sound.LoopOn` and `Voice.SetBus` put voices on it; `Bus.DuckUnder(by, depth, attack, release)` dips it while another bus plays (the ambience under the weapons).
- `audio`: a master limiter, on by default (`Device.SetLimiter`): transparent until the mix would clip, then it turns the mix down at once to full scale and lets go over 100 ms. `Device.SetMaxVoices` caps the voices playing; past it a one-shot goes before a loop, the quietest first, then the oldest; voices already stopped do not count, and a streamed track is never taken. A mix block allocates nothing (`TestMixBlockAllocatesNothing`). `Close` finishes every voice, including ones started as it closes.
- `audio`: `Stats` counts blocks (not chunks), says `Late` when the device was ready and the ring empty, and adds `Voices`, `Stolen`, `Limited` and `Latency` (a block, the ring and what the backend holds).
- `audio` (Linux): fixed playback stopping for good after the first two chunks. ALSA starts a stream once its buffer is full but wakes the writer only when a period of it is free, and a write could leave less than a period of room: each then waited for the other. Measured here through PipeWire's ALSA plugin, two chunks of the 470 due in 10 s reached the device. The backend now starts a stream that is waiting for room, asks for a 40 ms buffer (it was 50), and counts underruns as `Stats.Dry`. Measured after: every block for 10 s, none dry, idle and with eight goroutines allocating flat out on 12 cores (`TestALSAStartsAPreparedStream`).
- `audio` (web): the blocks are gathered into 1024-frame buffers before they are scheduled, with the same 64 ms lead as before.
- `audio` (Windows): the waveOut backend queues four chunks (85 ms), not two. With two, waveOut had a starved steady state that any stall put it in and that it never left: it took both chunks every 60 ms, so 43 ms of sound played in every 60 and every steady sound was chopped sixteen times a second (Harbor's wind was a helicopter). Measured in Harbor with the process idle: 266 chunks of the 375 due in 8 s with two, 375 with three, four or six. Ruled out by measurement: CPU load, the garbage collector, timer resolution, power throttling, the GPU. `TestWinmmRecoversFromAStall` fails with two (134 of 187) and passes with four.
- `audio`: `Device.Stats` reports how playback has gone (chunks handed over, how many late or into an empty device, mixing and write times), for finding out why sound breaks up.
- `audio`: `LoadWAV` (and so `Load` and `Stream`) reads 24-bit and 32-bit PCM and the extensible header (`WAVE_FORMAT_EXTENSIBLE`) that sound libraries write; it took 8- and 16-bit PCM and 32-bit float in a plain header only, and refused the rest.
- `render`: volumetric clouds. `Atmosphere.Clouds` (a `Clouds`: `Coverage`, `Kind` from stratus to cumulus, `Base`/`Top`, `Density`, `Detail`, `Wind` and `Time`, `Steps`/`LightSteps`, `Resolution`) puts a layer of cloud in `Post`'s sky, marched through noise volumes and lit by the atmosphere's sun and sky (five octaves of multiple scattering); one texel in four of a half-resolution target is marched a frame and the rest carried from the frames before. Scenery nearer than the layer hides it pixel by pixel. `QualityBudget` gained `CloudSteps`, `CloudLight` and `CloudFull`, which `ApplyAtmosphere` fills in where a game left them unset. The cloud model is in the WGSL library as `wgsl.CloudGeom`, `wgsl.CloudVolume` and `wgsl.CloudNoise`. `Post.CloudsError` says why clouds are not drawn if their passes failed to build. The clouds shade the ground: `Post.CloudShadow` is a map of the sunlight left on a 16 km square round the eye (a `CloudShadowMap`), `Renderer3D.SetCloudShadow` takes it and the material pipelines dim their sunlight by it (View3D connects the two; `Clouds.Shadow` sets how dark, negative for none). The light shafts, the sea's light through its crests, particles and the plain pipeline (`Draw`, `DrawPBR`, `DrawLambert`) take the same map; `wgsl.CloudShadow` is the shared reader. See `docs/notes/clouds.md`.
- `gpu`: volume textures. `Device.CreateTexture3D`, `Texture.CreateView3D`, `Queue.WriteTexture3D` and the `TextureStorageBinding` usage (a compute shader writes the texture), on wgpu-native and on the web.
- `render`: `FrameSettings.SkyLightSide` (0…1; 0 keeps 0.5) is the share of `SkyLight` a vertical face takes (all facing up, none facing down, linear between): a hazy sky bright overhead and round the sun, and streets whose walls see buildings and crowns where the low sky would be, light a shaded facade with well under half of what the road gets. `SetRenderSize` no longer clears the frame block's snow and this lane (`TestSkyLightSide`).
- `render`: `FrameSettings.SkyView` (0…1; 0, the default, is off) dims `SkyLight` by a medium-range sky-view factor: 24 rays (eight directions at 15, 45 and 75 degrees) marched on five steps over the sky map out to `SkyViewReach` metres (0 = 30), weighted by the light each brings a face turned the point's way, so a street floor between tall buildings, a hedge's foot or a wall's lower storeys facing a tree row take less of the sky than open ground, which `SkyOcclusion`'s 3 m ring cannot tell. Under a roof only thin slabs block (the map cannot see beneath a deck). The sky map is drawn when it is on; the factor rides in the frame's spare `glow` lanes (`TestSkyView`).
- `render`: `FrameSettings.GlowSkyLight` (in units of `Sun`; 0, the default, adds nothing) is the diffuse light of the low sky round a hazy sun on faces turned toward it: a cosine to the sun's horizontal direction on the vertical part of a face (up and down faces get none), not taken by the sun's shadow, hidden where `SkySheenTrace`'s march finds something in the way (the same half-resolution visibility, filtered). Shaded kerbs, hedges and walls facing the sun's azimuth take more than `SkyLight`'s even half sky. Only materials that ask for it take it: `Material.GlowSky` (0…1, 0 = none) is a material's share, and a metal takes none, so glass and glossy facades are not lifted (`TestGlowSkyLight`).
- `render`: `Material.CanopyTransmit` is the share of the sunlight a canopy's leaves pass on to its shaded side (0 keeps the old 0.2): what lights a crown seen toward the sun. The material record's spare `p6` lanes carry it and `GlowSky` (`TestMaterialCanopyTransmit`).
- `render`: `FrameSettings.SkySheenTrace` (metres; 0, the default, is off) hides `SkySheen` behind real occluders: a new half-resolution `Post` pass (`post_sheen.go`) rebuilds each pixel's surface and normal from the depth buffer and marches a 3 × 3 fan of rays toward the glow (between the mirrored ray and the sun, `SkySheenTraceBias`, 0 = 0.5), each step tested against the depth buffer (thin on-screen thickness) and the sun's shadow map (what stands off screen or behind what the camera sees). The sheen keeps the share of rays that get through, read by the material pass the frame after (`Renderer3D.SetSheenVisibility`, connected by `View3D` like the bounce pass; a 4-tap filter removes the grain). Unlike `SkySheenReach` it sees under a deck (`TestSkySheenTrace`).
- `render`: `Material.SunSpecular` scales the sun's specular lobe on one material, on top of `FrameSettings.SunSpecular` (0 = 1): leaves lit at a grazing angle can keep a stronger sun lobe than the road's. The material draw record grows by one vec4 (`TestMaterialSunSpecular`).
- `render`: `FrameSettings.SkySheen` (in units of `Sun`) puts the bright sky round the sun into a rough surface's sky reflection, which was the sky's flat average: a Henyey-Greenstein lobe toward the sun (`SkySheenG`, 0 = 0.7) under the surface's Fresnel, none on a face turned from the sun or reflecting below the horizon. The sun's shadow does not take it (shaded asphalt seen toward a hazy sun shines); a roof overhead does (the sky map's ring when `SkyOcclusion` draws it), and `SkySheenReach` (metres) marches the sky map toward the glow so a crown or wall standing that near hides it. 0, the default, is unchanged (`TestSkySheen`).
- `render`: `Atmosphere.ShadowedAirG` is the Henyey-Greenstein asymmetry of the light that shadowed air keeps (`ShadowedAir`); 0, the default, keeps the lit air's forward-peaked phase as before. A small g makes multiply scattered light broad, so shadowed air near the eye (under a deck, looking toward the sun) no longer glows as if sunlit (`TestPostShadowedAirG`).
- `render`: `FrameSettings.GroundReflection` (0…1) turns a rough surface's sky reflection toward the hemisphere it faces: a face turned down mirrors the ground (`GroundRadiance` × `SkyHorizon`, 0 = a quarter, what a sharp reflection below the horizon shows), a wall half ground and half sky, an upward face the sky's average as before, so the underside of a deck or a beam no longer mirrors a sky it cannot see. 0, the default, is unchanged (`TestGroundReflection`).
- `render`: `FrameSettings.SunSpecular` scales the sun's specular lobe apart from its diffuse light (0 = 1): a hazy sun's aureole, mirrored by rough ground at a grazing angle, keeps its sheen when `Sun` is set to the disc's weakened direct light (`TestSunSpecular`).
- `render`: `FrameSettings.SkyLight` is the open sky's diffuse light apart from the sun and `Ambient`: a surface facing up takes all of it, one facing sideways half and one facing down none, dimmed by the material's AO, so a hazy day (a strong sky, a weak sun) fills shade without lifting undersides. `SkyOcclusion` (0…1) lets a roof take it: the sky map (now also drawn when `SkyOcclusion` and `SkyLight` are set) is read on a ring of `SkyOcclusionReach` metres (0 = 3) round the point, moved out along a wall's normal, so the shade under a deck or a crown fades out past its edge. Zero, the default, adds nothing and draws no map (`TestSkyLight`).
- `render`: `Atmosphere.SkyGradient` is the power of the elevation's sine that sets the zenith colour's share of the sky (0 keeps 0.42); a larger value holds the horizon's pale band further up, as a hazy sky does (`TestPostSkyGradient`).
- `render`: masked materials cast their shadows through their holes. A material draw whose alpha cutoff can cut something (its base colour map has a texel below opaque, or `Color.A` < 1; not blended, skinned or water) is drawn into the sun's, the spot lights' and the sky's depth maps by a second shadow pipeline (`vs_shadow_mask`/`fs_shadow_mask`) that samples the base colour's alpha the way the lit pass does (UVs or triplanar, anti-tiling alike) and discards below the cutoff, so a tree's crown dapples the ground. The alpha is read at the map's finest level: a mip averages small holes away and the crown would cast solid. Every other draw keeps the depth-only pipeline, unchanged in cost (`TestShadowThroughAlphaMask`).
- `render`: `Atmosphere.Glow` and `Atmosphere.GlowG` set the strength and Henyey-Greenstein asymmetry of the sky's wide glow round the sun (0 keeps 0.55 and 0.80, as before); a higher g draws the compact glow of a thin haze. `Aureole` scales the tight ring at the disc (0 keeps 0.035, negative removes it), and `Halo`/`HaloG` add a broad second lobe (0, the default, is none), the whitish brightening far round the sun in a hazy sky. The disc is unchanged.
- `render`: `Atmosphere.ShadowedAir` (0…1) lets air inside a cast shadow keep that share of its single-scattered sunlight, so in thick haze a shadow no longer cuts a dark tunnel through the veil (0, the default, keeps the march as it was).
- `render`: `Material.Canopy` (0…1) shades a mass of leaves by view against sun: the direct sun is scaled by mix(1, (1 + v·l)/2, Canopy) and the shaded side gains 0.2 of the light passed through the leaves, strongest looking into the sun. 0, the default, is off; it rides in the material data's unused fourth slot.
- `render.Vertex3D` gained `Color` (four bytes at location 6, `gpu.VertexUnorm8x4`) and `render.Tint(r, g, b)` makes one: the material pipelines (`DrawMaterial`, `DrawInstanced`, skinned models) multiply the base colour by it, interpolated across the triangle, so one mesh and one draw carry many paints (a city's walls, a field going from grass to earth). The zero value is untinted, so existing meshes draw as before; the plain pipelines ignore it. The vertex is 52 bytes, from 48.
- The sun's shadow pass and the sky map's skip a single-instance mesh whose bounds lie wholly outside the light's volume (`outsideLight`): a scene that queues a city no longer rasterizes all of it into a map that covers one street. Instanced draws and skinned meshes are drawn as before. Tests: `TestOutsideLight`, `TestTint`.
- Fixed: `render/svgraster.go` had a doubled blank line that failed the gofmt check.
- `render`: `Material.Sea` is open water with real waves: twelve trochoidal waves displace the surface and shade it, with breaking crests, light through them, and for a hull lying in it a dry inside, a bow wave, Kelvin's train and the screw's wash. `Sea.CutX`, `CutHalf` and `CutWide` open the water beside the hull, on either side, for a cutaway. `Sea.At` is the same surface for the CPU, so a ship can ride it; `SeaGrid` makes a grid for it. Nil costs a skipped branch (`TestSeaAt`, `TestSeaDrawn`).
- `render`: `FrameSettings.SkyAmbient` (0…1) shapes the ambient light by direction: the sky's from above, the horizon's from the side (warmer toward the sun), the sunlit ground's from below, at `Ambient`'s average strength. It gives shaded sides form. 0, the default, is unchanged (`TestSkyAmbient`).
- The deferred items of the code review (`review.md`, 2026-11-16):
  - `ui` lists with rows of differing heights (`Heights`, `Measured`) keep the heights in an index (two Fenwick trees in `ListState`), so content length, the visible range and a row's position are O(log rows) a layout instead of a walk over every row: 100,000 measured rows scrolled to the end, 8.5 ms to 2 µs a layout; 100,000 given heights, 190 µs to 75 µs (what is left is comparing the slice), and 2 µs with the new `HeightsRev`, which takes a revision in place of the comparison. New: `ListEl.HeightsRev`, `ListState.SetRowHeight`, `InsertRows`, `RemoveRows`, `InvalidateRow`, `ResetRows`, `RowTop`, `ScrollToRow`. Changed: measured heights are forgotten for rows the model drops from its end, and when a list stops being `Measured`.
  - `ecs.GPUColumn` grows its buffer geometrically (1000 rows added one a sync: 1000 buffers and 8.0 MB uploaded, now 11 buffers and 32 KB) and shrinks one left under a quarter full for `GPUColumnKeepSyncs` syncs. The first buffer is still exactly the column. **A buffer can now be longer than the column**: use `Rows()`, not `Buffer().Size()` or `arrayLength`, for the live count, and `Generation()` to know when to rebuild bind groups; `Capacity()` is new.
  - Fixed: two `GPUColumn`s over one component shared a dirty range, so the second to sync never uploaded a change. Each mirror has its own.
  - Fixed: removing a component or despawning inside `Component.Each`/`Each2` ran off the end of the shrunken column (a panic). `Each` documents what a callback may change.
  - `audio`: `Device.Close` returns in bounded time on every backend. The ALSA, AAudio and Web Audio backends can be interrupted like winmm, and a device stuck inside a write is left behind after 2 s with a line on stderr (and closed if the write ever returns) instead of holding `Close` for ever. A sound played after `Close` is finished at once.
  - `audio` on Windows: a failed `waveOutPrepareHeader` left the headers prepared before it and an unchecked close; a refused `waveOutWrite` left its buffer marked busy; a repeated shutdown called the device again. Every failure path now gives back what was acquired, a device that cannot be closed is kept and retried at the next `Open`, and each path is tested through an injected device on every platform.
  - Documented: `gpu` resource lifetime (package comment), `GPUColumn` and `render.Graph` release rules, ECS iteration rules.

- Traced lighting, step 9: `render.PathTracer`, the reference path tracer over the trace scene (progressive: one path a pixel a frame, averaged while nothing moves), and `View3D.Reference` to show it in place of the rasterised picture. Plain matt shapes under the sun and sky only.
- Traced lighting, step 8: `FrameSettings.TracedHaze`. The light shafts and lamp beams ask the trace scene, not the shadow maps, what shades a point of air. It is the dearest traced term (Harbor golden: 20 ms a frame more on integrated graphics), so it is a setting of its own.
- Fixed: the GPU device lost on the first run of a new build with traced bounce or reflections on (Intel integrated graphics, D3D12). The tracer's walks of the hierarchy are now bounded (`TRACE_STEPS`, `TRACE_LEAF`); the unbounded nearest-hit walk hung the GPU the first time a newly built shader ran. `docs/notes/raytracing.md` has the account.
- Traced lighting, step 7: triangle meshes in the trace scene (`TraceMesh`, `TraceInstance.Mesh`): a BVH per distinct mesh under the instance BVH, so models cast traced shadows, occlude and are met by bounce and reflection rays.
- Second pass over the code review (`review.md`):
  - glTF: a scene index out of range (negative included) and a node hierarchy that is not a finite tree (a cycle, a node with two parents, a child or root that names no node, deeper than `gltf.MaxNodeDepth`) are errors from `Parse`; `Document.CheckHierarchy` is the check, and `Renderer3D.BuildModel` runs it on documents built by hand.
  - `core`: a binding that panics on its first evaluation stays bound and is retried by the next `Get` or flush; `Signal.Emit` ends its emit when a slot panics; `Loop.Step` keeps the callbacks queued behind one that panics, for the next step.

- Fixes from a code review (`review.md`, 2026-11-15), each reproduced by a test first:
  - `audio` on Windows never played: `waveOutPrepareHeader` cleared the flag that marked a buffer free, so the first write waited for ever (and `Device.Close` with it). Teardown now resets the device, unprepares and closes with checked results; `Device.Close` is repeatable.
  - A looping voice on an empty WAV, or a WAV with half a stereo frame, crashed the mixer; finished voices were kept alive by the mixer's slice tail.
  - Malformed glTF (bad accessor, buffer-view or image references, truncated GLB, keyless animation samplers) returned panics, now errors; fuzzed.
  - `scene.Tree`: a live parent that is not a node of the tree crashed `Update` (the child is now a root); `Update` is one pass in depth order (a 2000-deep chain: 8.5 ms to 0.12 ms).
  - `core`: `ReadSet.Stale` missed a binding waiting to re-evaluate; `Loop.Post` could deadlock when called from the loop with a full queue (it no longer blocks, and `Step` runs the batch queued when it began); a repeated `Signal` disconnect during an emit miscounted `Len`; a recovered panic in a binding or in `TrackReads` left dependency tracking corrupted.
  - `physics/p3`: the BVH rebuild sorted by insertion (20,000 bodies: 235 ms to 18 ms, same tree). `ui` lists with per-row heights no longer recompute a prefix sum per visible row.

- Traced lighting, step 6: `FrameSettings.TracedReflections`. A half-resolution Post pass traces mirror pixels' reflected rays through the trace scene, and the combine uses the result where the screen-space reflection found nothing (off screen or hidden).
- Fixed: a reflection whose ray pointed near the sun could turn its pixel black (the sky removed was brighter than the sky the material had added). The sky is now taken out with a floor at zero before what was met is added.

- Traced lighting, step 5 reworked: the bounce is now Post's own pass (`post_bounce.go`, quarter resolution, read by the material shader a frame later through `Renderer3D.SetBounceLight`), which is stable where the in-shader version lost the device. Lamps too faint at a point to show against the ambient light no longer get a shadow ray.
- Rain: drawn after the temporal filter (`Renderer3D.DeferRain`, `RenderRain`, `Post.AfterLight`), so the filter no longer averages falling drops away, and its streaks keep a pixel's width at any render resolution (`Renderer3D.SetRenderSize`, which View3D calls). `gpu.CommandEncoder.BeginRenderPassOver` keeps both colour and depth.

- Traced lighting, step 5 (experimental): `FrameSettings.TracedBounce` adds one bounce of the sun's light, with `TraceInstance.Color` and a nearest-hit traversal. It works in small scenes and has lost the GPU device in a large one on Intel integrated graphics; see `docs/notes/raytracing.md` before turning it on.

- Fixed: switching the temporal filter on showed a cross-hatch for a second. A young history is now a running mean (the n-th frame counts 1/n), and traced rays draw white noise per frame in place of the lattice dither.

- Traced lighting, step 4: `FrameSettings.TracedLightShadows` gives every point and spot light a traced shadow (a ray from the surface to each light that reaches it), not only the `MaxSpotShadows` with a map.

- Traced lighting, step 3: a temporal filter. `PostSettings.Temporal` averages the lit picture over the frames before it (depth reprojection, clamped to the pixel's neighbourhood), and `FrameSettings.Temporal` makes the renderer's per-pixel noise change every frame so there is something to average; traced occlusion then sends one ray a pixel.

- Traced lighting, step 2: `FrameSettings.TracedAO` (and `TracedAORadius`) dims ambient light by three short rays a pixel through the trace scene, in place of `PostSettings.AO`.

- Traced lighting, step 1 (`docs/notes/raytracing.md` is the roadmap): `Renderer3D.SetTraceScene` takes boxes, cylinders and wedges and builds a BVH over them; with `FrameSettings.TracedShadows` the material shader traces the sun's shadow ray through it instead of reading the shadow map. Plain WGSL, so it runs in browsers too.

- Fixed: resizing `Post` (which `View3D.RenderScale` does whenever it changes) threw away the eye-adaptation history, so the exposure flashed to its maximum for a moment.

- Performance: `View3D.RenderScale` renders the scene and Post at a fraction of the view's pixels and stretches the result; triplanar sampling skips planes with no weight (a face square to an axis reads one projection, not three) and the emissive map when a material has none; soft sun shadows return early deep in the umbra; the haze reads lamps on every other step. `shell.ScreenshotScript` has its js stub.

- The lens: `PostSettings.LensFlare` (ghosts and a halo from whatever is far brighter than white, image-based, so a light that goes behind something loses its flare), `LensStreak` (an anamorphic streak) and `LensDirt` (dust and smears that light up under a bright light).

- Rain drips from edges: the rain pass finds where the sky map's surface falls away by most of a metre (a roof's rim, the top edge of a box) and drops beads from it under gravity.

- Rain as particles: `FrameSettings.Rain` now also fills a box of air round the camera with falling drops and the ground with splashes (`render/rain.go`: stateless, one instanced draw, lit by the ambient light and every lamp, stopped by the sky map at roofs and the ground). `Atmosphere.Rain`'s screen-space streaks remain as an option.
- Lamp beams are shadowed: the haze reads the shadow maps of spot lights with `Shadow` set.
- `gpu.RenderPipelineDesc.DepthNoWrite`: depth test without depth write.

- Rain keeps out from under roofs: when a frame is wet or rained on the renderer draws a sky map (a depth map looking straight down on 64 m round the camera); wetness, puddles and `Atmosphere.Rain`'s streaks test it. Each raindrop also leaves a pale fleck where it lands.

- Weather: `FrameSettings.Wetness` wets every material surface (damp surfaces darken and gloss over; puddles gather on level ground and, with `SceneReflection`, mirror the scene), `FrameSettings.Rain` rings the puddles with drops, and `Atmosphere.Rain` draws rain in the air in three depth layers. Water and rained-on puddles now ripple their mirror image (a negative alpha in the HDR target marks them for Post).

- `FrameSettings.SceneReflection`: glossy surfaces mirror the scene itself. Opaque material draws leave their mirror strength in the HDR target's alpha and `render.Post` traces the reflected ray through the depth buffer (screen-space: what is off screen or hidden is not reflected), swapping the sky's reflection for what the ray meets.

- `SpotLight.Shadow`: spot lights cast shadows, the first `MaxSpotShadows` (4) of a frame, each through its own 1024 map (material draws; unskinned casters). `SetSpotLights` and `SetPointLights` take effect at `Begin`, which packs them (their comments said otherwise).

- Fixed for browsers: the plain 3D shader sampled its shadow map with `textureSampleCompare` inside a branch, and the 2D renderer compiled the subpixel text shader on devices without dual-source blending; both raised WebGPU validation errors that invalidated every frame.

- `render.Post`: an opt-in post-processing stack. A `Renderer3D` built for
  `FormatRGBA16Float` with `FrameSettings.Tonemap = TonemapHDR` writes
  linear radiance (unlit materials times `Emission`), and Post displays
  it: bloom, auto exposure, an ACES/AgX tone curve, a grade (split tone,
  S-curve, lift, saturation), vignette, chromatic aberration, FXAA,
  sharpening and film grain. `View3D.Post` runs it for a viewport.
- `Post` ambient occlusion (`PostSettings.AO`, `AORadius`; set
  `Post.Projection`): half-resolution, normals from depth, a depth-aware
  blur, applied to ambient light only. `Renderer3D.KeepDepth` and
  `CommandEncoder.BeginRenderPassDepthStore` keep the depth buffer for it.
- `Atmosphere.Lamps`: the renderer's point and spot lights light the air
  in the volumetric pass, so a spot shows its cone as a beam (unshadowed).
- `FrameSettings.SkyReflection`: materials mirror the sky (its gradient and
  the sun's glow) by Fresnel, sharp when glossy and smeared when rough.
  `Material.Water` with `FrameSettings.Time`: a wave map sampled as two
  layers scrolling across each other.
- `Post.Atmosphere`: light shafts (the view ray marched against the sun's
  shadow map at half resolution, a two-lobe phase, air thinning with
  height, an analytic far haze) and an analytic sky (gradient, a warm band
  toward the sun, its glow and disc). `Post.View`, `Post.UseShadow`.
- The sun's shadow volume snaps to its own texels, so shadow edges hold
  still while a camera it follows moves (they shimmered).
- `FrameSettings.SunSoftness`: PCSS sun shadows for material draws, crisp
  at contact and wider with distance from the caster, with an analytic
  receiver-plane bias (no screen derivatives).
- `FrameSettings.Sun`: the directional light's colour and energy (it was
  white at a fixed 2.6, still the default), for material draws.
- A release more than `ui.TapSlop` (4 px) from its press over a `Viewport3D`
  is a drag (an orbit, say), not a tap: `OnTap` no longer runs for it.
- `Viewport3DEl.View` returns the View3D an element shows.
- `navcube.Options.Axes` draws the world axes from the cube's (-1, -1, -1)
  corner along its edges, depth-tested; `navcube.ViewProj`, `Scale`,
  `AxisTip` and `AxisColors` let a host label them.
- Linux joysticks are read with raw non-blocking syscalls: a quiet
  `/dev/input/jsN` no longer parks `Gamepads` until its next event.

## v0.3.0 (2026-11-11)

Accessibility, menus and a lighter gml: every control describes itself in
an accessibility tree, menus gained icons, context menus and submenus that
open on hover, gml translates shown text by convention, settled gml frames
allocate a third of what they did, and 3D views render at full resolution
on scaled displays.

### Upgrading from v0.2.0

- **`markdown/` (the editor app) left gfx.** It is its own module now,
  `github.com/sushvibez/markdown`. gfx keeps `md`: the parser, the layout
  and the ui element the editor builds on.
- **`gml.Env.Func` panics on a signature it cannot call.** It used to
  accept any function and fail only when markup called it ("not
  callable"). The supported shapes are `func()`, `func(float64)`,
  `func(float64, float64)`, `func(string)`, `func(bool)` (new) and
  `func([]any) (any, error)`.
- **`render.View3D.Size` is the logical size.** `ui.Viewport3D` now sizes
  its target in physical pixels (`View3D.ResizeScaled` with the 2D
  renderer's scale), so code that measures in texels (readback,
  pixel-exact widths) wants the new `View3D.PixelSize`. Picking and
  camera aspect keep using `Size` with mouse coordinates, unchanged.
- **The shells set the DPI scale before layout,** not after it, so the
  first frame lays out at the right scale.

### Accessibility (`ui`, gml)

- Every element can carry an `Access`: a role (ARIA's set), a name, a
  description, a value and states. `UI.AccessTree` builds the tree a
  platform bridge presents, and `AccessActivate` does what a click does.
- Every kit control describes itself; a labelled `Switch` is one switch
  with a clickable label.
- gml: `Accessible.role`, `.name` and `.description`. The platform
  bridges (UIA, AT-SPI, ARIA) come next.

### Menus and input

- Menu icons, a chevron on submenus, submenus that open on hover (fresh
  each time), a text size, and menus taller than the window scroll.
- gml: context menus at the pointer; menus from a model, `onClosed`,
  `visible` bound both ways, `Action`-only shortcuts, `Menu`
  `font.pixelSize`; a popped-up menu stays inside the window.
- Secondary clicks and `MouseArea.acceptedButtons`.
- `TextField` `onTextChanged` and `onEditingFinished`; `UI.TextFocused`
  for hosts that leave keys to a field being typed in.
- Table columns resize and move (`TableOpts.Resizable`, `Reorderable`).
- Ctrl+1 … Ctrl+9 arrive on Windows.

### gml

- **Translation by convention:** `SetTranslations` installs a catalogue
  (source text → text to show), and any text an element shows that
  matches a key exactly shows its value. `qsTr` stays a no-op, so QML
  pages run unchanged.
- **Speed:** a settled frame allocates a third of what it did (buttons 823
  → 310 allocations a frame) and the element registry persists across
  frames, so a cache hit replays nothing (buttons 94 → 79 µs a frame).
  `TestCorpusFrameAllocs` holds each corpus page under a budget.
- `Qt.SizeHorCursor`; a closed `Popup` takes no space in its parent's
  flow; an `Image` source's `?query` names a version of the same file, so
  changing it reloads.
- A `Text` with no size is Qt's 13 px application font; a dark page keeps
  Qt's light Basic bands; `MonthGrid` opens a week early when the 1st is
  a Sunday.
- Automated parity scores for the QML corpus (`qml-compare.sh`, runnable
  in WSL).

### Rendering and platform

- `ui.Viewport3D` renders at physical pixels on scaled displays
  (`View3D.ResizeScaled`, `PixelSize`, `render.ScaledPixels`).
- A `Scroll` skips painting content scrolled out of its viewport (2000
  rows: 582 → 85 µs); layout, hit testing and focus are unchanged.
- `Renderer3D.Release` frees everything: two bind group layouts kept the
  line pipeline, and about 38 MB of driver memory, alive.
- `Layer.Blur` is documented as blurring the layer's own content; there
  is no backdrop blur yet.
- `app.Window.SetIcon`, `Window.Maximized`, `app.OpenURL`.
- `Hooks.Offscreen3D` keeps the 4x MSAA 2D path for apps whose 3D is
  only offscreen views.
- The workspace-local wgpu-native (`build/wgpu`) is found from any depth
  below it.

## v0.2.0 (2026-11-08)

The controls kit: QML's Quick Controls as Go constructors in `ui`, drawn
in one theme, with gml's controls built on the same functions. See the
"Controls kit" and "Theming" sections of `docs/ui.md`, and
`examples/controls` for every control on one page.

### Upgrading from v0.1.0

- **The controls start in the light theme.** Check boxes, sliders and text
  inputs used to be drawn for a dark page while buttons and dialogs were
  light. A program now starts in `ui.LightTheme()`. A dark app calls
  `ui.SetTheme(ui.DarkTheme())` once at start, which keeps those widgets
  the colours they had; `ui.ClassicTheme()` is the old mixed look.
- **`ui.TableView` and `ui.TreeView` return `ui.Element`** (a box around
  the rows when the table has a header or takes the keyboard).
- **A click on the empty part of a floating panel** (a dialog, a menu, a
  drawer) no longer falls through to the scrim and dismisses it.

### Controls (`ui`)

- Buttons: `Button`, `ToolButton`, `RoundButton`, `DelayButton`, with
  `ButtonOpts`; `Switch`.
- Menus: `MenuBar`, `MenuPanel` and `MenuItem` (checkable entries,
  exclusive groups, submenus, shortcuts, the keyboard).
- `Dialog`, `DialogFrame`, `DialogButtonBox` with Qt's standard buttons.
- `Drawer`: it slides in from an edge, can be dragged shut, and can be
  pulled open from the edge.
- `TabBar`, `PageIndicator`, `Tumbler`, `SplitView`.
- `ProgressBar` (it can be indeterminate), `BusyIndicator` and `Activity`.
- `ToolTip` and `ToolTipState`.
- `DialControl`, `Separator`, `ToolBar`, `GroupBox`; `Pane`, `Frame` and
  `Page` are sugar for `Div`.
- Data views: `GridView`; `TableView` with `HeaderView` (row selection,
  editing a cell in place, sorting from the header, a filter, virtualised
  rows, the keyboard); `TreeView` (expand and collapse, virtualised rows,
  the keyboard).
- Earlier in the cycle: `ButtonGroup`, `TriCheckbox`, `SpinBox`,
  `ComboBox`, input masks, `PopupState` enter/exit animations, keyboard
  focus navigation and focus scopes, key sequences and `DivEl.Shortcut`,
  `Mover`, `ImagePlayer`, `Palette`, and double-click, press-and-hold,
  wheel, hover-position, pinch and touch handlers.

### Theming (`ui`)

- `Theme` holds the colours the controls are drawn in. `SetTheme` changes
  it for the program, and the option structs take a `Theme` of their own.
- `ThemeScope` themes part of a tree.
- `Theme.WithAccent` derives the hover and press shades from one colour.

### gml

- The controls are built on the `ui` kit above.
- `Material.theme`/`accent`, Universal's attached properties and the
  palette roles theme the controls inside an item. A page starts light or
  dark to suit its background.
- `ActionGroup`; `Action.shortcut` works in menus.
- Drawers slide in from their edge, including styled ones.
- `DelayButton` `delay`, `onActivated` and `progress`.
- States and transitions; `SequentialAnimation`.
- `Shortcut`, `Settings`, `SystemPalette`, `BorderImage`, `AnimatedImage`.
- `MouseArea` `drag.target`, `DragHandler`, `WheelHandler`,
  `PinchHandler`, `PointHandler`.
- Keyboard focus, `FocusScope`, `Window.activeFocusItem`.
- ListView header, footer and horizontal virtualisation.

### Platform and tooling

- `core/settings`: settings files for Go code.
- Android pointer events in logical pixels; `ui/shell` wheel steps and
  `Input.PointerScale`.
- GitHub Actions check workflow.
- Go 1.27.3.
- `scripts/check.sh` renders `examples/controls` in its screenshot smoke
  test.

## v0.1.0 (2026-11-06)

First public release.
