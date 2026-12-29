# tmux-tabbed-terminal

![tmux-tabbed-terminal with sessions from this machine and a remote host in the sidebar, the window split into panes with their own tmux window tabs, a markdown plan with a diagram previewed in a split, and the file shelf listing files the session mentions](docs/screenshot.png)

A terminal for people who live in tmux. It looks like GNOME Terminal, but instead of tabs
it lists the tmux sessions running for you in a sidebar. Click a session to switch to it,
or split the window to watch several sessions side by side.

* **Session list.** Every session on your tmux server, in tmux's order, with what its
  current window is running. Sessions made or killed outside the app show up within a
  second.
* **Tab bar.** A strip of tabs above the terminals holds the tmux windows of the session
  in the focused pane, in tmux's order, like tmux's status line. The tab underlined in the
  accent color is the session's current window; click another to switch to it, and every
  client on the session follows, as with tmux's own window commands. The + at the left
  makes a new window in the session, in the current window's directory, and right-clicking
  a tab renames its window. Windows made, closed or switched inside tmux show up within a
  second. Tabs show activity dots for their windows, and scroll sideways with the wheel
  when they don't fit. Hide the bar with Show Tab Bar in the menu, and move it below the
  terminals with Window tabs in Preferences; both choices are remembered. When the window
  is split, each pane has its own tabs instead, under its header, for its own session, so
  any pane's windows are a click away.
* **Other hosts.** "Add Host" under the list connects to another machine over ssh and
  lists its tmux sessions under its own heading, below this machine's ("local"). Remote
  sessions open in panes like local ones. Hosts are listed from `~/.ssh/config`, or
  another ssh configuration chosen as SSH config in Preferences, which ssh then connects
  with too (as `ssh -F`). The filter button on a host's heading shows only that host's
  sessions.
* **Key passphrases.** When ssh needs a key's passphrase to connect, a dialog asks for it.
  With "Remember for this session" ticked, the passphrase is kept in memory, never on
  disk, until the application quits, so other connections with the key don't ask again;
  a passphrase the key no longer takes is forgotten and asked for again. Hosts reached
  through another host use the keys there, or the agent forwarded to it.
* **SSH keys.** After ssh logs in to a host with a password, the application offers to set
  up a key so it can log in by itself: it makes one, adds it to the host's authorized keys,
  and checks it works. See [Remote hosts](#remote-hosts).
* **Host keys.** When ssh refuses a host because its key has changed, or because no key
  is known for it, the application says so and shows the key's fingerprint, and can
  trust the new key for you.
* **Crash warning.** A tmux server that crashes ends every session on it, and everything
  running in them. The first time a host's server is reached, a pane of it warns when the
  server isn't the resumable build of tmux, which keeps sessions running through a crash
  of its server, or has it turned off. Make Resumable… installs the
  [resumable build](https://github.com/wrouesnel/tmux) on that host, after showing the
  commands it runs: from its PPA on Ubuntu 24.04 and 26.04, from its COPR repository on
  Fedora 43 to 45 and Enterprise Linux 8 to 10, and otherwise, on Linux on x86-64 or ARM64,
  as a static binary in `/usr/local/bin`, checked against its signed checksums. It runs in
  a new session, where sudo can ask for your password, and checks tmux is the resumable
  build at the end. Then, unless you untick it, it switches the server already running
  to the resumable build with its `adopt-server`, keeping its sessions and the programs
  in them running, and panes here reconnect by themselves; where the resumable build is
  installed already, Make Resumable… does just that, saying first how many sessions and
  panes move, and whether sudo is needed. Switching needs 3.8-r3 or later, whose
  `adopt-server` keeps every program running if something fails partway; where an older
  build is installed, Make Resumable… offers to upgrade it first. While a server is being switched, which `adopt-server` marks
  with `<socket>.d/adopting`, the application leaves it alone: it doesn't poll it or
  attach to it, and its panes wait, whoever started the switch. Should the resumable
  server fail to restore the sessions, it keeps their programs in a session named
  `rescued`, one window each, and the application says so. A server left the old build keeps its sessions
  until it's started again; if it's before tmux 3.6, which newer clients can't attach to,
  the application runs it with its own tmux meanwhile. Not Now puts the warning off until the application restarts,
  and Don't Warn Again for good, for that host; `tmux: warn-not-resumable: false` in the
  configuration file turns it off everywhere. Whatever the server, panes keep their places
  when it ends under them, and return to their sessions once they're back (see
  [Usage](#usage)).
* **Links.** URLs, markdown links and images such as `[docs](docs/README.md)` or
  `![shot](img/a.png)`, file paths, and hyperlinks that programs such as `ls --hyperlink`
  print are underlined under the pointer. Clicking one copies its text as shown, such as
  a hyperlink's words rather than where it leads, or a path with its line number.
  Double-clicking one opens it, as in a file manager: a markdown file or image in the
  preview, a file on another host by downloading it, and anything else in its default
  application. Ctrl+click opens one in its default application, and right-clicking one
  gives Open Link, Preview in Split, Preview in New Window, Save, Save As… and Copy Link,
  which copies where it leads. In a remote session, a link's file is that host's: Save
  (from Remote) always downloads it from there, and Open on This Machine opens the file of
  the same path here instead. A file link that would open here, but whose file doesn't
  exist here, opens the remote host's file if it has one. Links wrapped onto several
  lines work, in split tmux windows too, and so do those a program broke at the pane's
  edge itself: a line which fills the pane's width goes on in the next, unless that
  starts with a space. Hyperlinks need tmux 3.4 or later on the session's host.
* **File paths.** Paths that start with `/`, `~/`, `./` or `../`, such as
  `/var/log/syslog` or `./src/main.go:12:5`, are links. So are relative paths to files
  with an extension, such as `src/main.go:12:5`, and markdown code spans that hold a path
  or a file name, such as `` `src/` `` or `` `README.md` ``, as tools such as coding
  agents print them. A line and column after the path, as compilers print them, are left
  out. Relative paths, including markdown ones, are relative to the directory of the pane
  they're in. Other bare words with slashes, such as and/or, aren't links.
* **Downloads.** A path in a remote session names a file on that host: Ctrl+click it, or
  right-click it and pick Save, to copy it into your Downloads folder over the host's
  ssh connection. A file already there of the same name is kept, and the new one gets a
  number. Save As… asks where to put it instead, and asks before replacing a file. While
  a download runs, its progress shows in the title bar, beside the downloads button.
  The button lists every download and upload, with progress bars for those running, which can be
  cancelled, and Open and Show in Folder for those done; Clear Finished empties the
  list. When a download is done, a notice at the bottom of the window offers to open the
  file or its folder too. Only files can be downloaded, not directories.
* **Uploads.** Drag files from a file manager onto a pane to copy them into the working
  directory of the program there, on the session's host: for a window tmux has split,
  the tmux pane the files are dropped on. Their new paths go on the clipboard, quoted
  for a shell, to paste into a command or to a coding agent. A file already there of the
  same name is kept, and the new one gets a number before its extension, as
  `notes-2.md`. Uploads go over the host's ssh connection, show their progress with the
  downloads, and can be cancelled there; a finished one's Copy button copies its path
  again. A session on this computer gets a copy of the file too.
* **Link previews.** Rest the pointer on a link to an image, a markdown file or an HTML
  file, local or on a remote host, and a preview of it pops up in 360×270 pixels: the
  image scaled to fit, or the start of the file, markdown formatted as in the preview
  pane and HTML as its text, no taller than the text. Move the pointer onto the preview
  and it grows, up to most of the window and, for text, about GitHub's page width, and
  stays for reading, with the wheel scrolling text, until a click, a key
  or another link's preview puts it away; a click on the terminal that puts it away does
  only that. Drag its edges to resize it. Click the preview to open the file: an image or
  markdown in the preview pane, and HTML as a double-click would; right-click it to Save
  the file, Save As…, or Copy Image (or Copy Contents, for markdown and HTML), which puts
  it on the desktop clipboard to paste into another application without saving it
  first. That works with the
  mouse alone even when the program in the pane uses the mouse, such as a coding agent,
  which then has the right-click. Remote files are read over the host's ssh connection;
  images over 32 MiB are skipped, and only the first 64 KiB of a markdown or HTML file is
  read. Files on the web aren't fetched. Turn previews off with
  `links.image-previews: false` in the configuration file (it covers markdown and HTML
  previews too).
* **File shelf.** Beside the panes, on the side opposite the session list, the shelf
  lists the images, markdown and HTML files the session of the window's active pane
  mentions, newest first: an image's thumbnail, or a document's title and the start of its
  text. It reads the panes' lines from tmux, a moment after their output changes, and the
  last 2,000 lines of history the first time, so files an agent wrote before are listed
  too; files that can't be read, such as ones not written yet, are left off. Rest the
  pointer on a file for the same preview a link to it in a terminal gets, beside the
  shelf, which stays for reading and opens the file when clicked. Click a file
  to preview it in the split, as a double-click on its path would, or drag it out to open
  it in a window of its own; right-click for Preview in Split, Preview in New Window, Open
  With Default Application (for a local file), Save, Save As…, Copy Image (or Copy
  Contents), Copy Path and Remove From Shelf. Copy Image puts the image itself on the
  desktop clipboard, read from its host if it's remote, to paste into another
  application without saving it first; Copy Contents does that with a markdown or HTML
  file's text. Local files are read again when they change. The title bar's shelf button,
  or Ctrl+Shift+I, shows and hides it. When it shows is set in Preferences, or with
  `shelf.show` in the configuration file, and kept: `new-files`, the default, pops it up
  when the session mentions a new file, and shows it for sessions with files and not for
  ones without; `always` shows it even when it's empty; `never` never pops it up, so it
  shows only when its button is clicked. With `always` or `never`, what the button chose
  stays as sessions are switched.
* **File previews.** Right-click a link to a markdown file or an image, local or on a
  remote host, and choose Preview in Split to show it in a pane beside the terminal, or
  Preview in New Window for a window of its own, as the plans, reports and screenshots a
  coding agent writes. Markdown is formatted as GitHub formats it: headings, lists and task lists, tables, code, quotes, links, the
  images it shows from the same host, and [Mermaid](https://mermaid.js.org) diagrams,
  drawn with [go-mermaid](https://github.com/zkrebbekx/go-mermaid) in the theme's light
  or dark colors; a kind of diagram it doesn't support shows as code. Diagrams are
  sharpest where GTK has librsvg's SVG loader (`librsvg2-common` on Debian and Ubuntu).
  A diagram is shown at its own size, and one wider than the pane scrolls sideways: drag
  it, use its scrollbar, or Shift and the wheel. Click a diagram to open it in a window
  of its own, where the wheel zooms about the pointer, dragging moves it, a double-click
  switches between fitting the window and 100%, and the title bar's buttons, or +, −, 0
  and F, zoom; Escape closes it. Code blocks are highlighted by their language, in
  GitHub's light or dark colors. Its text is the size of GitHub's, 16px, or as much bigger
  than the desktop's font as that is than the usual 11pt; Ctrl and the wheel, or
  Ctrl+plus, Ctrl+minus and Ctrl+0, zoom it. HTML blocks show as written, without
  comments; inline tags are hidden, apart from `<br>`. An image is scaled to fit the pane. The preview
  reloads as soon as the file changes, as when an agent rewrites its plan: a local file,
  or one on a host reached through the [agent](#the-agent), is watched, with inotify,
  kqueue or ReadDirectoryChangesW, and others are checked every two seconds. The next
  file previewed replaces it. Move to New Window, in the preview's header, gives it a
  window of its own, beside the terminal's. Links to other markdown files and images open
  in the preview, with a Back button; web links open in the browser. Right-click the
  preview for Save, which copies the file into your Downloads folder (downloading it from
  a remote host), Save As…, which asks where, and Copy Image or Copy Contents, which puts the image or
  the file's text on the desktop clipboard; markdown's menu also has Copy and
  Select All. Files over 32 MiB
  aren't shown. On Windows, only files on remote hosts can be previewed, hovered or put
  on the shelf so far, as with other links to paths.
* **Clipboard.** Text copied in tmux lands on the desktop clipboard, from this machine and
  from remote hosts, so it pastes into other applications: each new tmux paste buffer, as
  copy mode makes, and as programs make with OSC 52 when tmux's `set-clipboard` option is
  on. Buffers that already exist when the app starts are left alone. Turn it off with
  `clipboard.from-tmux: false` in the configuration file.

  A program in tmux, such as a coding agent, copies text to your clipboard by piping it
  to `tmux load-buffer -`, and a file by putting its absolute path in a buffer whose name
  starts with `ttt-file-`:

  ```sh
  tmux set-buffer -b "ttt-file-$(date +%s)-$$" "$(realpath picture.png)"
  ```

  The application then copies the file from its host, an image as the picture and any
  other text file as its text, and deletes the buffer. Claude Code is told how, by the
  hooks below.
* **Saving scrollback.** Right-click a session, or a terminal, and choose Save Scrollback
  to save the whole tmux history of its current pane as text, under
  `~/.local/share/tmux-tabbed-terminal/scrollback/<host>/<session>/<date-time>.txt`, or
  Save Scrollback As… to choose where. Scrollback Dir… opens the folder they're saved in.
* **Pinned sessions.** Right-click a session and choose Pin to list it at the top, in a
  collapsible Pinned section, as well as in its usual place. Pins are kept by host and
  session name, so they survive tmux restarts. A pinned session that isn't running is
  greyed out, and clicking it starts it again under that name. The button on the Pinned
  heading hides the ones that aren't running.
* **Grouping and search.** Sessions are grouped by the program running in their current
  window, so all your `claude` sessions sit together (toggle it under the list). The
  search box at the top filters by session name, program or window name. The ↔ button
  under the list moves it to the other side of the window, and + starts a new session.
* **Activity.** A session producing output shows a gently pulsing dot in the list and in
  its pane header. A session that produced output while it wasn't on screen is shown in bold
  with a dot until you look at it. Activity comes from tmux's own `window_activity`
  time, so it works for sessions that aren't displayed.
* **Attention.** A program in a session, on any host, can ask for you, as Claude Code does
  when it wants permission or an answer. The session is listed under **Needs attention**
  at the top of the list, in the theme's warning color, with what it asks; the title bar
  says how many sessions need attention, after the window's session, so taskbars and
  window lists can still tell windows apart, and the session's pane header says so too, with
  a ✕ to dismiss it. Clicking a session that needs attention goes to where it's already
  open, in another pane, on another page or in another window, rather than opening it in
  the focused pane, and selects the tmux window that asked. Typing in the session takes
  the request back. See
  [Sessions that need attention](#sessions-that-need-attention).
* **Splits.** Split a pane right or down, then pick a session for the new pane from
  the list. Or drag a session from the list onto a pane, as in VS Code: drop it near an
  edge to split that side, or in the middle to show it in that pane. Drag it out of the
  window to open it in a window of its own, with the session list hidden (on X11; Wayland
  doesn't tell applications where the pointer is outside their windows). Splits nest, and
  their dividers can be dragged. The Move to New Window button in a pane's header moves
  the pane, a session or a file preview, to a window of its own, where it was on the
  screen, with the session list hidden.
* **Pages.** A window can have several pages, each its own arrangement of split panes
  showing any sessions from any hosts, such as one page for builds and one for agents.
  New Page (the button beside Show Sessions in the title bar, or Ctrl+Shift+P) adds one
  at the end; a strip of page tabs then shows above the panes, each
  with how many sessions it shows, and an orange count of those that need
  [attention](#sessions-that-need-attention). Click a tab, or press Ctrl+Alt+PgUp and
  Ctrl+Alt+PgDn, to switch pages; drag one along the strip to reorder the pages,
  onto another window's strip, or onto another window, to move the page there, or out
  of every window, to move it to a new one. Drag a session from the list onto the strip
  to open it on a new page of its own; while a page or a session is dragged, every
  window shows its strip, even with one page. Double-click or right-click one to rename it, and right-click it to close it, which
  leaves its sessions running. A session can be on
  several pages. Clicking a session in the list that's on another page, and not this
  one, goes to that page; the blue edge in the list marks the sessions on the page shown.
  Closing a page's last pane closes the page.
* **Undo.** Undo Layout Change (Ctrl+Shift+Z) puts back a window's layout as it was
  before its last change: a split, a closed pane or page, a new page, a rename, or pages
  reordered, with the dividers where they were. Panes still open are put back as they
  are; closed ones open their sessions again.
* **Windows come back.** The windows open when the application closes open again at the
  next start, with their pages and splits, on the same sessions, found by host and name,
  so even after tmux itself restarted. A pane waits for its host to connect, and for its
  session to start if it isn't running, until you drop another session on it. Panes
  waiting, out of reach or detached keep their sessions in what's saved. They're saved within a few seconds of a change
  as well as on closing, so a crash loses little. Turn it off with
  `behaviour.restore-windows: false`.
* **Saved layouts.** Save Layout in the menu (Ctrl+Shift+L) saves the open windows, with
  their pages, splits and the sessions in them, as the saved layout, in
  `~/.local/share/tmux-tabbed-terminal/layouts/saved.yml`, replacing the one before;
  Open Saved Layout opens its windows again. Save Layout As… saves them to a YAML file
  you choose instead, to keep as a backup or pass to someone else, and Open Layout…
  opens one. Layouts open beside the windows already open, their panes waiting for their
  sessions as at a start. Sessions are named by host and session
  name, and `local` is the computer opening the file. The state file the windows are
  kept in between runs, `~/.local/state/tmux-tabbed-terminal/state.yml`, opens as a
  layout too.
* **Scrolling.** The mouse wheel scrolls tmux's history, speeding up the faster the wheel
  spins. A scrollbar beside each terminal shows where you are in tmux's history (not
  the terminal's, which tmux redraws in place) and scrolls it when dragged. Both work
  whether or not tmux's `mouse` option is on. Programs that use the mouse
  or the full screen, such as vim, less and htop, get the wheel as usual.
* **SIXEL images** show when the system's VTE was built with SIXEL support, and tmux
  passes them through (tmux 3.4 or newer, built with it). VTE's SIXEL support is a build
  option which Ubuntu 24.04 and 26.04 and RHEL 8 and 10 leave off, so on those it's
  unavailable.
* **GNOME look.** Font and colors come from GNOME Terminal's default profile if it's
  installed, otherwise from the desktop monospace font and the GTK theme. Preferences
  (Ctrl+comma) picks another GNOME Terminal profile, the GTK theme, one of GNOME
  Terminal's built-in schemes or custom colors, and the font. The profile in use is
  followed live as it's edited in GNOME Terminal, and the session list's colors are
  derived from the terminal's. Preferences also sets bold text in bright colors, where the
  tab bar goes, when the file shelf shows, the ssh configuration, the shell new sessions
  run (tmux's `default-shell`) and, where they apply, the agent and the bundled tmux.

Each pane runs an ordinary `tmux attach-session` client in a VTE terminal, so your tmux
configuration, key bindings and status line all work as usual. Switching a pane to another
session uses `tmux switch-client`, which is instant. Closing a pane or window detaches; it
never kills a session.

## Install

Packages are built from source by Launchpad and COPR, for amd64 and arm64. The Windows
installer is for x64.

### Ubuntu 24.04 and 26.04

From the PPA [ppa:w-rouesnel/tmux-tabbed-terminal](https://launchpad.net/~w-rouesnel/+archive/ubuntu/tmux-tabbed-terminal):

```sh
sudo add-apt-repository ppa:w-rouesnel/tmux-tabbed-terminal
sudo apt install tmux-tabbed-terminal
```

### RHEL 8 and 10

From COPR, [wrouesnel/tmux-tabbed-terminal](https://copr.fedorainfracloud.org/coprs/wrouesnel/tmux-tabbed-terminal/),
for RHEL and its rebuilds such as Rocky Linux and AlmaLinux:

```sh
sudo dnf install dnf-plugins-core
sudo dnf copr enable wrouesnel/tmux-tabbed-terminal
sudo dnf install tmux-tabbed-terminal
```

RHEL 8's tmux is 2.7, which works. RHEL 10's tmux is a pre-release snapshot (it reports
`next-3.4`) whose `capture-pane` corrupts its memory and kills the server, so Save
Scrollback refuses to run against it rather than end every session; everything else
works.

### Windows 10 and 11

> **Windows support is experimental.** It's less tested than Linux. Remote hosts are
> reached with Windows' own ssh, through the [agent](#the-agent).

Each release has a per-user installer, which needs no administrator rights and nothing
else installed: it brings its own GTK and tmux. The installer isn't signed yet, so Windows
SmartScreen stops it when it's downloaded with a browser. Instead, run this in PowerShell:

```powershell
irm https://github.com/wrouesnel/tmux-tabbed-terminal/releases/latest/download/install.ps1 | iex
```

It runs [`install.ps1`](packaging/windows/install.ps1), which each release includes: it
downloads the latest release's installer, checks it against the release's SHA-256
checksum, and runs it, which SmartScreen doesn't stop. As with any script piped from the
internet, you can read it first, at that address or in this repository.

New sessions run PowerShell; Preferences picks another shell, or a tmux of your own, such
as MSYS2's.

Text is drawn as on GNOME, with fontconfig and FreeType, smoothed in grayscale, rather
than with Windows' renderer, whose text is thin and, over Remote Desktop, unsmoothed.
Terminals use Ubuntu Sans Mono, GNOME Terminal's font on Ubuntu, which the installer
brings; Windows' fonts are still there for the rest of the window and for characters it
lacks. To use Windows' renderer instead, set `PANGOCAIRO_BACKEND=win32`.

### From a release

Each [GitHub release](https://github.com/wrouesnel/tmux-tabbed-terminal/releases) has the
source, as a tarball with the Go modules vendored, and binary archives for amd64 and
arm64, each with a SHA-256 checksum. The binaries link GTK3 and VTE dynamically and are
built on Ubuntu 24.04. Each archive has the [agents](#the-agent) in `agent/`, beside the
binary, where it looks for them: keep them together.

## Usage

Start it from the desktop menu ("Tmux Tabbed Terminal") or run `tmux-tabbed-terminal`.
Running it again opens another window in the same instance. `--separate` starts an
independent instance instead.

Because of that, an instance left running carries on as the version it started as after
an upgrade. When a new version is installed over it, the title bar shows **Restart to
Update**, which starts the new version and opens the windows again on the sessions
they showed, with their size and place. The sessions themselves carry on in tmux.

In the session list, click a session to show it in the focused pane, or
drag it onto a pane. Middle-click or Ctrl+click opens it in a new pane to the right.
Right-click gives Open, Open in Split Right and Open in Split Down; Detach for a session
shown in the window, which leaves the session running and its panes on the Detached page;
Save Scrollback, Save Scrollback As… and Scrollback Dir…; Pin or Unpin; and Rename… and
Kill Session…. In a terminal, right-click gives Copy, Paste, Split Right and Split Down,
the scrollback items, New Session and Close Pane, and on a link, Open Link, Preview in
Split, Save, Save As… and Copy Link,
even with tmux's `mouse` option on; a program that uses the mouse, such as vim or htop,
gets the click instead, and Shift+right-click gives the menu there. Copy and Paste are
also in the main menu.

| Shortcut | Action |
|---|---|
| Ctrl+Shift+T | New session in the focused pane |
| Ctrl+Page Down / Ctrl+Page Up | Next / previous session in the focused pane |
| Alt+1 … Alt+9 | Switch to the tmux window of the tab at that position |
| Ctrl+Shift+E | Split right |
| Ctrl+Shift+O | Split down |
| Ctrl+Tab / Ctrl+Shift+Tab | Focus the next / previous pane |
| Ctrl+Shift+W | Close pane (the session keeps running) |
| Ctrl+Shift+P | New page |
| Ctrl+Alt+Page Down / Ctrl+Alt+Page Up | Next / previous page |
| Ctrl+Shift+Z | Undo the last change to the window's layout |
| Ctrl+Shift+L | Save the open windows as the saved layout |
| Ctrl+Shift+R | Rename the focused pane's session |
| Ctrl+Shift+C / Ctrl+Shift+V | Copy / paste |
| Ctrl+plus / Ctrl+minus / Ctrl+0 | Zoom in / out / reset |
| Ctrl+Shift+S | Show or hide the session list |
| Ctrl+Shift+I | Show or hide the file shelf |
| Ctrl+Shift+F | Search sessions (Enter opens the first match, Escape returns to the terminal) |
| Ctrl+Shift+N | New window |
| Ctrl+comma | Preferences |
| Ctrl+Shift+Q | Close window |
| F11 | Full screen |

The shortcuts can be changed with `keyboard.shortcuts` in the configuration file, by
action, in GTK's accelerator syntax. For example, to paste with Shift+Insert too:

```yaml
keyboard:
  shortcuts:
    paste: ["<Control><Shift>v", "<Shift>Insert"]
```

Shortcuts with Ctrl+Shift and a letter are safest: a terminal sends programs the same
thing for them as for Ctrl and the letter, so nothing is lost. Plain Ctrl+V, for one, is
better left to programs, which use it to insert a character literally or select a block.

If a pane's client detaches (`prefix d`), the pane offers to reattach. While any pane
offers to, the title bar has a Reattach All button, which reattaches every such pane in
every window at once, such as after a remote host comes back. If its session
ends, the pane closes, or, if it's the only pane, moves on to the most recently active
session.

If the tmux server itself ends under its clients, as in a crash or with `kill-server`,
or a remote host goes out of reach, every pane keeps its place and waits for the
session it showed. Once it's back, started again by hand or by a plugin such as
tmux-resurrect, or its host is reachable again, the pane returns to it by itself, found
by its name; until then it waits, through restarts of the application too, unless a
session is dropped on it or it closes. Reattach, or Reattach All, looks at once. A pane
restored at start whose session isn't running waits the same way. A server that's the
resumable build of tmux is started again at once, taking up its
sessions with their IDs, and the panes return to them by themselves.

## Sessions that need attention

A program asks for attention by setting the tmux option `@ttt-attention` on its window,
with what it wants as the value; unsetting it takes the request back:

```sh
tmux set-option -w -t "$TMUX_PANE" @ttt-attention "Build failed"
tmux set-option -wu -t "$TMUX_PANE" @ttt-attention
```

It's an ordinary tmux option, read with each poll of the session's host, so it works the
same on this machine, on a remote host and through the agent, without anything else
installed there. It can also be set on a pane (tmux 3.0 and later) or a whole session.

For [Claude Code](https://code.claude.com/docs/en/hooks), add these hooks to
`~/.claude/settings.json` on the host it runs on. They mark the window, with Claude's own
message, when Claude waits for permission, an answer or your next prompt, and unmark it
when you send one. A third, at the start of each session in tmux, tells Claude how to
put text and files on your desktop clipboard, as under Clipboard above, so "put it on my
clipboard" works:

```json
{
  "hooks": {
    "Notification": [
      {"matcher": "permission_prompt|elicitation_dialog|idle_prompt", "hooks": [{"type": "command",
        "command": "\"${XDG_CACHE_HOME:-$HOME/.cache}/tmux-tabbed-terminal/agent/ttt-agent\" attention"}]}
    ],
    "UserPromptSubmit": [
      {"hooks": [{"type": "command",
        "command": "\"${XDG_CACHE_HOME:-$HOME/.cache}/tmux-tabbed-terminal/agent/ttt-agent\" attention --clear"}]}
    ],
    "SessionStart": [
      {"hooks": [{"type": "command",
        "command": "[ -n \"$TMUX\" ] && echo 'This terminal is shown in tmux-tabbed-terminal ...'"}]}
    ]
  }
}
```

The application can add these for you. When it sees Claude Code running on a host
without them, the pane offers to set them up, once, and **Claude Code Hooks…** in the
host's menu adds or removes them at any time; where an earlier version added only some
of them, it offers to update them. It adds only its own hooks, keeps the
rest of the file as it was, and saves the old one as `settings.json.ttt-backup`. Where the
host has no attention command, as one reached without the agent has none, it installs
the agent there for the hooks to run. Should the command go missing, the hooks set the
option with tmux directly, with a fixed message rather than Claude's. Turn **Offer Claude Code's
hooks** off under Attention in Preferences to never be offered them, nor see the menu
item.

That path is the attention command on every host: on a remote host, the agent the
application runs there, or installed there with the hooks, and on this one, the
application itself, put there when it starts. The same hooks work on all of them. Outside tmux the command does nothing. It
also takes a reason of its own, for scripts:

```sh
"${XDG_CACHE_HOME:-$HOME/.cache}/tmux-tabbed-terminal/agent/ttt-agent" attention "Build failed"
"${XDG_CACHE_HOME:-$HOME/.cache}/tmux-tabbed-terminal/agent/ttt-agent" attention --clear
```

How a request shows is chosen under Attention in Preferences, or in the configuration
file's `attention:` section:

* **List them at the top**: under Needs attention, oldest first, above the pinned sessions
  and every host. The session's own row stays in its host's list, faded. Off, the row is
  only highlighted where it is.
* **Highlight them**: the warning color in the list, and on the pane's header, which shows
  even when the window isn't split.
* **Say so in the title bar**: "2 sessions need attention", with the session's own title
  after it.
* **Count a bell as asking**: a bell rung in a session asks too, until tmux clears it when
  the window is shown. Off by default, since shells ring it for small things.
* **Notify while away**: a desktop notification for each new request while no window of
  the application is focused. Clicking it shows the session.
* **Offer Claude Code's hooks**: on a host Claude is seen running on, and in each
  host's menu, as above. On by default; the hooks are only added when you say so.
* **Clear a request**: when you type in the session (the default), or as soon as a focused
  window shows it. Either way the option is unset in tmux, so every client of the session
  sees it go, and the program can take it back itself. Dismiss Request for Attention in
  the session's menu, or the ✕ on its pane, always does. Dismiss All Requests for
  Attention, in the same menu or as the button on the Needs attention heading, clears
  every session's at once.

## Configuration

Choices made in the UI, such as which side the session list is on, whether it's grouped,
the tab bar, pinned sessions and Preferences, are remembered in
`~/.local/state/tmux-tabbed-terminal/state.yml`.

Configuration is optional. The application reads
`~/.config/tmux-tabbed-terminal/config.yml` if it exists, or the file given with
`--config-file`. [`packaging/config.example.yml`](packaging/config.example.yml) lists every
setting with its default, and `tmux-tabbed-terminal config` prints the configuration in
effect. The commonly changed settings are:

```yaml
tmux:
  socket-name: work        # use a tmux server other than the default, as with tmux -L
appearance:
  font: "Monospace 12"
  palette: [tango]         # or a list of 16 colors
activity:
  timeout: 2s              # how long a session shows as busy after output stops
shelf:
  show: new-files          # or always, or never
behaviour:
  confirm-kill: true       # ask before killing a session
```

## Remote hosts

"Add Host" takes an ssh destination: `user@host`, or an alias from `~/.ssh/config`, which
is the place for ports, jump hosts and keys. The dialog lists the concrete hosts of
`~/.ssh/config` and the files it includes (wildcard patterns are left out); typing
filters the list, a click fills in the host and a double click adds it. SSH config in
Preferences, or `ssh.config-file` in the configuration file, uses another ssh
configuration instead, for both the list and connecting, as `ssh -F` does: relative
`Include`s in it are under `~/.ssh`, and the system's `/etc/ssh/ssh_config` is no longer
read.

The host needs tmux installed. When ssh, connecting from this machine, needs to ask
something, a dialog asks: a key's passphrase, which can be remembered until the
application quits, a password, or whether to trust a host key it hasn't seen before. The
dialog runs as ssh's `SSH_ASKPASS`. The session list is then polled over that connection.
With `ssh.ask-for-passphrases: false`, ssh connects in `BatchMode` instead, so the host
needs key or agent authentication. A host reached through another always connects so,
from that host. If Add Host can't connect, the dialog offers what was typed again next
time it opens.

When ssh, connecting from this machine, asks for a host's password, the application offers
a key instead, once the host is connected. With no key ssh would try, from `~/.ssh` or the
ssh agent, it makes `~/.ssh/id_ed25519`, which ssh then uses for every host. With one, it
makes a key for that host alone, `~/.ssh/id_ed25519_<host>`, and adds a `Host` block with
its `IdentityFile` to the end of the ssh configuration (`~/.ssh/config`, or the one chosen in
Preferences). Either way, the public key goes into `~/.ssh/authorized_keys` on the host,
over the connection the password opened, and a login without a password checks it works.
The keys have no passphrase: `ssh-keygen -p -f <key>` adds one. "Keep Using a Password" is
remembered for the host; the host's menu has "Set Up SSH Key…" for later.

When ssh refuses a host over its key, the host's row says "host key changed" or "unknown
host key", and a dialog shows the fingerprint of the key the host sends now. A changed
key could be someone intercepting the connection, so check the fingerprint with whoever
runs the host first. Trusting it removes the old key from the `known_hosts` file of the
host ssh runs from (this computer, or the origin) with `ssh-keygen -R`, and adds the new
one, as long as the host still sends the key that was shown. The host's menu has "Check
Host Key…" to ask again after a Cancel.

On Linux, all commands to a host share one ssh master connection (`ControlMaster`),
started on first use and kept for 10 minutes after the last. Its socket is under
`$XDG_RUNTIME_DIR/tmux-tabbed-terminal/`. On Windows, they go through the
[agent](#the-agent) instead. Hosts added in the UI are saved to
`~/.config/tmux-tabbed-terminal/hosts.yml`, and the configuration file's `hosts:` key can
list more:

```yaml
hosts:
  - destination: buildbox
  - destination: admin@db.example.com
    ssh-options: ["-p", "2222"]
    socket-name: work      # a tmux server other than the default, as with tmux -L
```

Add Host's Origin picks where the host is reached from: this computer, or any listed host,
typed or picked from the dropdown. A host reached through an origin runs its ssh *on the
origin*, with the origin's `~/.ssh/config` and keys, and the dialog lists that host's
configured hosts. Hosts can be chained to any depth (`db via bastion via vpn-gw`); each
hop keeps its own ssh master connection on the host it runs from (in `~/.ssh/ttt-*`
there). If the origin has no key of its own for the host, tick "Forward my ssh agent
through the origin"; it's off by default because anyone with root on the origin can use
a forwarded agent. Removing a host also removes the hosts reached through it, after
listing them. A tunneled host in the configuration file names its origin with `via:`:

```yaml
hosts:
  - destination: bastion
  - destination: db        # an alias in bastion's ~/.ssh/config
    via: bastion
    forward-agent: true
```

With more than one host, New Session asks which host to start it on. The "+" beside a
host starts one there directly, and its ⋯ menu also removes the host. Removing a host leaves
panes already attached to its sessions running.

### The agent

The application reaches a host through its agent, `ttt-agent`: a small static program it installs on the
host, in `~/.cache/tmux-tabbed-terminal/agent/`, and runs over one ssh connection, which
then carries everything: polling, previews, downloads, uploads, and the terminals of panes. It
also watches previewed files, so they reload as soon as they change instead of being
checked every two seconds. The
first connection to a host uploads the agent for the host's platform, about 3 MB, over
the same connection, and checks its SHA-256 checksum; later ones just start it. Agents are built for Linux and
macOS, on amd64 and arm64, and the application only talks to one of its own version, so
an upgrade installs a new one; agents unused for a month are removed. Hosts reached
through another run their ssh on the first host, through its agent.

Because panes' terminals share that connection, attaching many at once, as Reattach All
does, doesn't log in to the host once for each pane: a busy host's sshd turns logins away
once more than its `MaxStartups` (10 by default) are under way, and with ControlMaster its
`MaxSessions` (10 by default) caps the panes sharing one connection.

`ssh.agent` chooses: `auto`, the default, and `always` use the agent, and `never` doesn't:
ssh then shares a connection with ControlMaster for commands, and each pane runs its own
ssh. Windows always uses it, as its ssh can't share one connection between commands. On
Linux, "Reach remote hosts through the agent" in Preferences chooses too, from the next
start. On a host there's no agent for, Windows connects once per command. The two ends multiplex calls over the ssh connection with
[stdiomux](https://github.com/wrouesnel/stdiomux), a yamux that keeps typing in a pane
quick while a download shares the connection; the calls are described in
[`pkg/agent/protocol.go`](pkg/agent/protocol.go).

## Building

Building needs Go 1.26 or newer, the GTK3 and VTE development headers, and tmux for the
tests. On Ubuntu:

```sh
sudo apt install libgtk-3-dev libvte-2.91-dev tmux xvfb
go run mage.go binary
./tmux-tabbed-terminal
```

| Target | Result |
|---|---|
| `go run mage.go binary` | Builds into `bin/` and symlinks the binary into the repository root. |
| `go run mage.go test` | Runs the tests. The GUI test runs under `xvfb-run` and is skipped without it. |
| `go run mage.go lint` / `style` | golangci-lint and formatting checks, as CI runs them. |
| `go run mage.go agents` | Builds the [agent](#the-agent) for each platform into `bin/agent`; run the application with `TTT_AGENT_DIR=bin/agent` to use them. `TTT_TEST_SSH_HOST=<host> go test ./pkg/tmux` tests reaching a real host through it. |
| `go run mage.go protos` | Lints `proto/` and regenerates its committed Go code with buf. |
| `go run mage.go source` | Builds the vendored source tarball and its checksum in `release/source/`. |
| `go run mage.go srpm` | Builds the source RPM for COPR in `release/srpm/`. `rpmbuild --rebuild` it on RHEL, after `dnf builddep`, to build the package. |
| `go run mage.go debSource noble` | Builds the source package for an Ubuntu suite (`noble`, `resolute`) in `release/ppa/<suite>/`; `DEB_SIGNING_KEY` signs it. `dpkg-buildpackage -b` it to build the package. |

The application uses cgo to link GTK3 and VTE, so each architecture is built on a machine
of that architecture. Cross-compiling needs `CC` and `PKG_CONFIG_LIBDIR` set for the target.

### Windows

Windows support is newer and less tested than Linux; [Install](#windows-10-and-11) has
the installer. It builds in an [MSYS2](https://www.msys2.org/) UCRT64 shell, as CI builds it:

```sh
pacman -S mingw-w64-ucrt-x86_64-gcc mingw-w64-ucrt-x86_64-go mingw-w64-ucrt-x86_64-gtk3 \
  mingw-w64-ucrt-x86_64-pkgconf
go build -o tmux-tabbed-terminal.exe ./cmd/tmux-tabbed-terminal
```

`pacman -S tmux` and then `packaging/windows/bundle.sh OUTDIR` make the installer's
bundle, and [Inno Setup](https://jrsoftware.org/isinfo.php) 6 makes the installer from
it with [`packaging/windows/tmux-tabbed-terminal.iss`](packaging/windows/tmux-tabbed-terminal.iss).

VTE doesn't support Windows, so panes there use the terminal widget in
[`pkg/termwidget`](pkg/termwidget/README.md), a prototype. An MSYS2 or Cygwin tmux runs on
a Cygwin pty through their `script`, and other programs on a ConPTY pseudo console.
Preferences sets the shell new sessions run, such as PowerShell or cmd, as tmux's
`default-shell`.
Building on Linux with `-tags nativeterm` uses that widget instead of VTE, to try it out.
State and saved scrollback go under `%LOCALAPPDATA%\tmux-tabbed-terminal`, and the
configuration under `%APPDATA%\tmux-tabbed-terminal`.

## Releases and packages

Pushing a `v*` tag runs `.github/workflows/release.yml`. It does the following:

1. Runs the integration checks, which build every package as its repository will.
2. Builds the binary archives for amd64 on `ubuntu-24.04` and arm64 on `ubuntu-24.04-arm`,
   the vendored source tarball (`go run mage.go source`), and the Windows installer, with
   `install.ps1`, and makes a GitHub release of them with their checksums. Linux packages
   come from the PPA and COPR, not the release.
3. Builds signed source packages for Ubuntu 24.04 (noble) and 26.04 (resolute) with
   `go run mage.go debSource <suite>` and uploads them to the PPA, where Launchpad builds
   them.
4. Builds the source RPM (`go run mage.go srpm`) and submits it to COPR, which builds,
   signs and publishes the RHEL 8 and 10 packages.

Both build services build without network access, so the source packages carry the Go
modules vendored, and use each release's packaged Go: Ubuntu 24.04's `golang-1.26-go`
(from noble-updates), and the default Go of Ubuntu 26.04 and RHEL 8 and 10, which are
newer. That's why `go.mod` targets Go 1.26.0 and dependencies are held to versions that
build with it. Older GTK libraries, as on RHEL 8, are
detected by `packaging/gotk3-tags.sh` and selected in gotk3 with build tags.

CI checks every package builds that way on each push and pull request: the source RPM is
rebuilt in Rocky Linux 8 and AlmaLinux 10 containers with `dnf builddep`, and both PPA
packages in Ubuntu containers from their vendored source.

One-time setup:

* PPA uploads are signed with the shared Launchpad key
  `2A12 8435 A6FE 8BD7 51AA  5787 2095 9AB8 0709 6ADB` ("Will Rouesnel (GPG key for
  launchpad signing)"), which lives in the maintainer's personal keyring with its
  passphrase in the login keyring. COPR signs the RPMs with its own key, so it needs none.
* Give the release workflow the key. This is the one step where the private key leaves
  the keyring, so it's one you run deliberately: the workflow signs the PPA uploads on
  GitHub's runners, which can't reach your keyring. GitHub keeps secrets encrypted and
  only hands them to workflow runs of this repository.

  ```sh
  FPR=2A128435A6FE8BD751AA578720959AB807096ADB
  secret-tool lookup service gpg-passphrase fingerprint "$FPR" |
      gpg --batch --pinentry-mode loopback --passphrase-fd 0 --armor --export-secret-keys "$FPR" |
      gh secret set PACKAGE_SIGNING_KEY
  secret-tool lookup service gpg-passphrase fingerprint "$FPR" | gh secret set PACKAGE_SIGNING_KEY_PASSPHRASE
  gh variable set PACKAGE_SIGNING_KEY_FINGERPRINT --body "$FPR"
  ```

  Then run the **Package signing check** workflow (Actions → Package signing check → Run
  workflow). It imports the key as the release does, signs both source packages and checks
  the signatures, without uploading anything.
* On Launchpad: create the PPA `tmux-tabbed-terminal`
  (https://launchpad.net/~w-rouesnel/+activate-ppa); the shared key is registered, and must
  be active, on the account (https://launchpad.net/~w-rouesnel/+editpgpkeys). Then, in the
  PPA's settings, enable arm64 under Change details. The workflow uploads to
  `ppa:w-rouesnel/tmux-tabbed-terminal`, or to the PPA named by the `PPA` repository
  variable.
* On COPR: create the project `tmux-tabbed-terminal`
  (https://copr.fedorainfracloud.org/coprs/add/) with the chroots `epel-8-x86_64`,
  `epel-8-aarch64`, `epel-10-x86_64` and `epel-10-aarch64`. Then give the workflow an API
  token, from https://copr.fedorainfracloud.org/api/, and name the project:

  ```sh
  gh secret set COPR_CONFIG < ~/.config/copr
  gh variable set COPR_PROJECT --body wrouesnel/tmux-tabbed-terminal
  ```

  COPR signs the packages it builds with its own key for the project.

## License

MIT: see [LICENSE](LICENSE). The binary links
[github.com/yuseferi/zax](https://github.com/yuseferi/zax), which is GPL-3.0, through
`go.logutil`, so binary packages are distributed under the GPL-3.0 as well.

## Implementation

| Path | Purpose |
|---|---|
| `cmd/tmux-tabbed-terminal` | `main`. It only calls the entrypoint. |
| `pkg/entrypoints/tmux_tabbed_terminal` | Command line, logging, configuration loading, and the `run` and `config` commands. |
| `pkg/ui` | The GTK3 interface: application, windows, sidebar, pane split tree, terminal panes, appearance and menus; link and hover previews, the markdown and file preview, the Mermaid diagram window, the file shelf, downloads and uploads, the ssh dialogs and the restart offer. |
| `pkg/vte` | cgo bindings for the parts of VTE the UI uses, or on Windows the same API over `pkg/termwidget`. |
| `pkg/termwidget` | A prototype terminal widget for where VTE isn't available: an emulator, a pty (ConPTY on Windows) and a GTK drawing area. Kept free of the rest of the repository, to be split out. |
| `pkg/tmux` | Runs tmux commands, locally or over ssh, and parses their format output into snapshots of sessions, windows and clients. |
| `pkg/agent`, `cmd/ttt-agent` | The agent run on remote hosts, serving calls multiplexed with stdiomux over its standard input and output, and the application's side: installing it over ssh, and running commands and terminals through it. |
| `pkg/gtkx` | cgo bindings for the few GTK functions gotk3 lacks (drag and drop, showing URIs, loading and drawing pixbufs). |
| `pkg/askpass` | The dialog ssh runs as its `SSH_ASKPASS`, and the in-memory store of remembered passphrases. |
| `pkg/filewatch` | Watches previewed files for changes, with inotify, kqueue or ReadDirectoryChangesW. |
| `pkg/markdown` | Lays out GitHub Flavored Markdown, parsed with goldmark, as blocks of styled text for the file preview to draw. |
| `pkg/sshconfig` | Lists the concrete hosts of an OpenSSH client configuration, following `Include`. |
| `pkg/sessionlist` | Groups sessions by application, orders and filters the session list. |
| `pkg/activity` | Decides which sessions are busy or have unseen output, from successive snapshots. |
| `pkg/theme` | Color parsing and GNOME Terminal's built-in palettes. |
| `packaging/` | Desktop entry, icon, AppStream metadata, example configuration, the RPM spec, the Debian packaging, the gotk3 build tag detection, the agent build script, and the Windows bundle, installer and install script. |
| `magefile.go`, `magefile_pkg.go` | The build system, plus the source tarball, source RPM and Debian source package targets. |

Each host has a background goroutine which polls its tmux server once per `poll-interval` with one command that lists
sessions, windows and clients. It polls sooner when a visible terminal shows output. On
tmux 3.2 and later the polls, and other commands that only read, go to a tmux control
client (`tmux -C`) kept running for the host, rather than starting tmux, or ssh, for
each. It's attached to a session with `no-output,ignore-size`, so it gets none of the
panes' output and doesn't change window sizes. The session list leaves such clients,
which only watch, out of a session's clients, whether they're this copy's or another's. It ends with its session, and another is started on another session.
On Windows, a Cygwin or MSYS2 tmux runs it under their `script`, since it needs a
terminal. Preferences, or `tmux.control-mode` in the configuration file, turns it
off. Each snapshot is handed to the GTK main loop, which updates the session list, the activity
indicators, and which session each pane shows (a client can change session inside tmux,
for example with `prefix s`).

Each pane's tmux client runs on a pty created by VTE but started with Go's `os/exec`, so
Go owns the process and knows its tty. `switch-client -c <tty>` then moves that client to
another session.
