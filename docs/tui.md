# TUI

Without command-line connection options, arag starts on a WebDAV connection
screen. A successful connection loads and displays the server root.

## Connection

The connection screen starts with a server choice:

- Seedhost, selected by default; or
- Custom WebDAV.

The Seedhost preset contains:

- username;
- a read-only generated URL using
  `https://mud.seedhost.eu/<username>/webdav`;
- masked password.

The custom WebDAV option contains:

- WebDAV server URL;
- username;
- masked password.

`Tab`, `Shift+Tab`, or the up/down arrows move between controls. `Enter` moves
to the next field and submits only when the `Connect` button is selected. The
left/right arrows or space change the focused server option. Switching presets
does not erase the custom URL. `Esc` opens the quit confirmation, while
`Ctrl+C` exits immediately. The letter `q` remains available while editing
because it may be part of a URL, username, or password.

The Seedhost URL is recomputed as the username changes. The username is encoded
as one URL path segment, and URL generation happens while updating form state,
not while rendering the view.

Submitting starts authentication and the initial root `PROPFIND` in a Bubble
Tea command. `Esc` cancels an in-progress attempt. Authentication and network
errors remain on the form so the user can correct a value and retry.

After a successful connection, the password value is removed from the form.
The authenticated WebDAV client and streaming player retain the credentials in
memory only for the lifetime of the application. Command-line options remain
available to bypass the form.

## Navigation

- up/down arrows or `j`/`k`: move the selection;
- `Enter` or `l`: enter a directory or select a file;
- left arrow, `h`, or `Backspace`: return to the parent directory;
- `i`: show or hide details for the selected entry;
- `/`: search the current directory;
- `f`: cycle through all, unwatched, and watched entries;
- `w`: mark or unmark the selected video or directory as watched;
- `?`: show or hide the built-in help;
- `Esc`: close the details dialog;
- `q`: open the quit confirmation;
- `Ctrl+C`: interrupt and quit immediately.

The quit confirmation requires `Enter` to close arag. `Esc` cancels it and
restores the previous view without changing the current navigation state.

The help dialog groups the implemented navigation, information, dialog, retry,
and exit shortcuts. It closes with `?` or `Esc` and prevents background
navigation while open. Arrow keys remain available so that the interface is
accessible to users who do not know Vim.

Long lists use a two-row scroll margin around the selection whenever space and
remaining entries allow it. This keeps upcoming entries visible while moving
down and previous entries visible while moving up. The margin shrinks near the
beginning and end of the list or when the terminal is too short.

## Search

Pressing `/` opens a search prompt for the current directory. Text input
filters the entries already held in model state using a case-insensitive name
match. The footer displays the query and the number of visible results.

The up/down arrows move through results while editing. `Enter` applies the
query and returns to normal browser controls, where the selected result can be
opened. `Esc` clears the query and restores the complete directory listing.
The letter `q` and the Vim navigation letters are treated as text while the
search prompt is active.

Search is local to the current directory. It does not recurse into child
directories and does not trigger an additional WebDAV request. Entering or
leaving a directory clears the current query.

## Watched-state filter

Pressing `f` cycles through `All`, `Unwatched`, and `Watched`. The two status
filters include only entries that support watched state: videos and
directories. Unsupported files remain available in `All`.

The status filter combines with text search and remains active when entering or
leaving directories. The footer always displays its current value outside the
search prompt; the search footer includes any active non-default filter. Like
search, status filtering uses only model state and performs no WebDAV request.

## Opening media

MKV and MP4 files are recognized as supported videos, regardless of extension
case. For a supported video file, `Enter` or `l` displays a confirmation before
opening it in IINA. The confirmation clearly identifies the complete file name
and size. `Enter` confirms and `Esc` cancels without side effects.

Confirmation dispatches the selected URL through the player contract in a
Bubble Tea command. The production player starts a temporary authenticated
loopback stream and opens its local URL in IINA. The UI displays the player
result when the command completes. Unsupported file types do not open the
confirmation prompt and produce an explanatory message instead.

IINA receives only a random temporary URL bound to `127.0.0.1`. It never
receives the remote WebDAV URL or credentials. The launcher rejects direct
WebDAV URLs and local URLs containing credentials. The active stream closes
when another video replaces it or when arag exits.

## Entry details

On terminals at least 80 columns wide, a right-hand panel displays the selected
entry's essential metadata: complete name, type, file size when relevant, and
modification date. The file list uses 65% of the available width and the
metadata panel uses the remaining 35%.

Pressing `i` opens a centered details dialog for the selected file or
directory. The dialog displays:

- the complete name;
- the entry type;
- the watched state for supported videos;
- the file size, when relevant;
- the modification date, when available;
- the ETag, when available;
- the WebDAV path without credentials.

The dialog closes with `i` or `Esc`. Navigation keys do not change the
selection while it is open.

## List layout

Directory names end with `/` and never display a size. arag does not calculate
directory sizes because that would require recursively loading the remote
tree.

File rows also display their size, aligned to the right of the uniform name
column. Watched videos and completed directories display a `✓` marker before
their name. A directory's details panel labels this state as `Completed`.
Directory state is explicit and does not propagate to its parent or children.
The selected row uses a full-width accent background and retains the `>`
marker, so neither selection nor watched state depends on color alone.

The watched state is local to arag and does not modify the WebDAV server.
Pressing `w` persists the new state in a Bubble Tea command and reports success
or failure in the notification line. Directories and supported video files can
be marked; other files cannot. The feature never triggers recursive WebDAV
requests.

Below 80 columns, the metadata panel is hidden automatically and the file list
uses the complete width. Complete metadata remains available with `i`.

## Display states

- connection form;
- connecting;
- loading;
- empty directory;
- available contents;
- confirmation prompt;
- entry details;
- built-in help;
- recoverable error.

The header always displays a breadcrumb and a textual connection state.
Successful actions and recoverable action errors appear in a one-line
notification above the shortcut bar. Confirmations use centered dialogs.

Errors distinguish at least:

- invalid configuration or URL;
- rejected credentials;
- unavailable server or timeout;
- invalid WebDAV response;
- missing player or player launch failure.

Each error suggests an available action: retry, check configuration, enter the
password again, or return to the previous directory.

## Accessibility and layout

- the interface keeps the terminal's own background and detects whether it is
  light or dark before choosing secondary text and separator colors;
- `#128182` is the only accent color;
- the interface uses standard characters and does not require a Nerd Font;
- no information depends on color alone;
- the selection also has a textual marker;
- long names are truncated cleanly without breaking the layout;
- small terminals retain essential navigation and messages;
- resizing the terminal does not trigger a network request or lose the
  selection;
- messages remain understandable without unnecessary WebDAV jargon.
