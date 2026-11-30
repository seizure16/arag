
# arag
[![CI](https://github.com/16ur/arag/actions/workflows/ci.yml/badge.svg)](https://github.com/16ur/arag/actions/workflows/ci.yml) \
arag connects to standard WebDAV servers, browses remote directories lazily, and
opens supported videos in an external player. </br></br>
*Seedhost is the first built-in preset, not a dependency of the WebDAV client.
Custom WebDAV servers remain supported.*

## Status

arag is in active development and does not have a stable release yet. The
current MVP can:

- connect through the interactive Seedhost preset or a custom WebDAV URL;
- authenticate once per in-memory session;
- browse directories with arrow keys or `hjkl`;
- search entries in the current directory without additional WebDAV requests;
- filter the current directory by watched state;
- inspect complete file and directory metadata;
- mark videos as watched and retain that state between sessions;
- display responsive built-in keyboard help;
- open MKV and MP4 videos in IINA after confirmation;
- stream authenticated media through a temporary loopback-only endpoint.

WebDAV browsing is designed to remain portable. MVP video playback currently
requires macOS and [IINA](https://iina.io/). The player contract is independent
from IINA so that other players can be added later.

## Requirements

- Go 1.26.5 or later;
- access to a standard WebDAV server;
- macOS and IINA for video playback in the MVP.

## Local web interface

Launch the browser interface from the repository:

```bash
go run ./cmd/arag -web
```

Or use `arag -web` after installation. The terminal interface remains the
default. Use `-web -no-browser` to print the local address without opening it.
The server binds a random port on `127.0.0.1` only. Keep Arag running during
playback; Ctrl+C stops the server and active streaming proxy.

Enter a custom WebDAV URL and credentials in the connection screen, or select
Seedhost to use the existing `mud.seedhost.eu/<username>/webdav` preset.
`-url` and `-user` are not combined with `-web`: connection details are entered
in the browser instead. Credentials stay in memory and are not saved by Arag.
The web interface embeds all assets; no frontend dependencies or CDN are needed.

This first web milestone provides folder browsing, grid/list views, a
current-folder filter, breadcrumbs, file details, manual watched status for
videos, and **Play in IINA**. Arrow keys and `hjkl` move through entries; Enter
opens an entry, Backspace returns to the parent, and Escape returns from details.
Watched identifiers are shared with the terminal interface. Launching IINA does
not automatically mark a video as watched.

### Movies catalog

The **Movies** section collects MKV and MP4 files from `films/` and its nested
folders into one grid. This path is relative to the WebDAV root entered at
connection time. It can be changed without rebuilding Arag:

```bash
go run ./cmd/arag -web -movies-source 'media/films/'
```

The initial scan runs in the background and reports its progress. **Folders**
keeps the existing directory browser. Use the library scan action to discover
new files or remove deleted files from the catalog; no remote files are modified.
Each complete scan is saved locally and reloaded on the next connection to the
same server and account. A failed refresh retains the previous complete catalog.
The cache contains relative file paths, names, and sizes, but no credentials or
full remote URLs. It is stored under `arag/catalog` in the operating system's
user configuration directory, with restricted file permissions.

The source path is case-sensitive and must be a non-empty relative folder path
without `.` or `..` segments. Connect to the parent WebDAV root (not directly to
`films/`) when using the default source. Scan errors are shown in Movies and can
be retried with the scan action. Scans are limited to 10,000 folders and 100,000
videos to keep unexpectedly large trees bounded.

Each video file is a separate catalog entry; alternate versions, extras, and
sample videos are not automatically grouped or identified yet.
### Assisted movie identification

Movie identification is optional. Set `ARAG_TMDB_TOKEN` to your TMDB **API Read
Access Token** before starting web mode. Use the read access token, not the
shorter API key. Arag sends it as a bearer header from Go, never to the frontend
or poster host. It is not written to Arag configuration, catalog files, or logs.
Avoid placing the token in command history, source files, or shell profiles.
For an interactive shell:

```bash
read -r -s ARAG_TMDB_TOKEN
export ARAG_TMDB_TOKEN
go run ./cmd/arag -web
unset ARAG_TMDB_TOKEN
```

Enter the token at the hidden input prompt after the first command. An
environment variable is not a secure vault: it remains available to the running
process and may be inherited by its children. No persistent token storage is
implemented in this milestone.

Open a video in **Movies**, select **Identify movie**, edit the suggested title
and year if necessary, and choose a search result. Arag fetches authoritative
movie details before saving the association. The grid then displays its poster,
title, and release year; the details retain the original filename and add the
synopsis. When available, details also show runtime, genres, directors, up to four
cast members, and the TMDB rating with its vote count. Playback and watched
controls sit near the title, followed by the synopsis and credits; file details
and identification actions remain separate below. Missing metadata is omitted,
not replaced with invented values. Runtime describes the identified movie, not
necessarily the exact cut of your file; the TMDB score is not your personal rating.
Use **Reidentify movie** to correct a match or **Remove association**
to return to the filename-based card.

Previously saved identifications remain compatible but may not contain these
extra fields. Expand **Library options** in Movies and select **Refresh movie metadata** to update
all existing associations from their saved TMDB IDs, without searching again or
changing matches or watched status. This requires a configured TMDB token and
is unavailable while another library job runs. Progress is labeled as metadata
refresh; **Stop** preserves completed updates. Completion is reported separately
from library sync. You can also reidentify one movie and select the same result
to refresh only its details.
Sync deliberately preserves existing associations rather than silently updating
or replacing them. Movie details and credits are fetched together during
identification; simply opening a saved movie does not make a new metadata request.

Select **Sync library** in Movies after adding or removing remote films. Arag
first scans WebDAV and, only if the scan succeeds, identifies missing movies.
Without a configured TMDB token, the same button only refreshes the file catalog.
For identification, Arag searches using each filename's
suggested title and year, selects the **first TMDB result**, fetches its details,
and saves the association. This is a convenience heuristic, not a guarantee:
check ambiguous titles and use **Reidentify movie** to correct a wrong match.
Existing identifications, including manual corrections, are never overwritten.
Files without results remain unidentified and can be searched manually.

The job runs sequentially in the background with compact progress and a
**Stop** control available during scanning and identification. The first-result
explanation is available in collapsed sync help instead of a permanent banner.
A temporary notification summarizes completion; errors stay visible until
dismissed or another sync starts. Each successful association is saved before
continuing. If TMDB or local saving fails, the job stops and preserves earlier
matches; fix the problem and select **Sync library** again to process
the remaining files. Stopping also preserves completed matches. Files with no
result are retried on the next run rather than permanently excluded.

Browsing folders or closing a browser tab does not stop the job while Arag is
running. Starting a new scan, disconnecting, or manually changing an association
stops the active job so stale results cannot overwrite your changes. The job
does not resume automatically after restarting Arag. The initial automatic
catalog scan remains scan-only; only an explicit **Sync library** action chains
scanning and identification. All saved associations remain available.

Associations are stored with the local catalog, scoped to the server, account,
source, and relative media path. They survive restarts and rescans while the file
keeps that path. Finish the library scan before changing identification.
Search queries and selected movie IDs are sent to TMDB, not WebDAV credentials
or video content. Posters are fetched through the local backend from TMDB's
image service. Missing images retain the neutral card fallback.

TMDB metadata uses English (`en-US`) in this release. TMDB's developer API is
for noncommercial use under its terms; commercial use requires appropriate
licensing. The official logo and attribution notice appear in the interface.
This product uses the TMDB API but is not endorsed or certified by TMDB.

Automatic episode grouping and playback-position tracking are not included.
Files use neutral artwork rather than fabricated movie metadata. The browser
and IINA must run on the same Mac; remote control from another device is not
supported. One browsing session is shared by tabs in the same Arag process.

The frontend behavior tests require Node.js and can be run independently with
`node --test internal/webui/assets_test.cjs`. Node.js is not needed to build or
run Arag.

## Install a release

Each release provides two prebuilt macOS archives:

- `darwin_arm64` for Apple Silicon Macs;
- `darwin_amd64` for Intel Macs.

Run `uname -m` to identify the current architecture, then download the matching
archive and `checksums.txt` from the GitHub release. For example, for
`v0.1.0` on Apple Silicon:

```bash
grep 'arag_0.1.0_darwin_arm64.tar.gz' checksums.txt | shasum -a 256 -c -
tar -xzf arag_0.1.0_darwin_arm64.tar.gz
sudo install arag_0.1.0_darwin_arm64/arag /usr/local/bin/arag
arag --version
```

The checksum command must report `OK`. Replace `arm64` with `amd64` when
installing on an Intel Mac.

Initial release binaries are not signed or notarized. Depending on macOS
security settings and the download method, macOS may refuse to run them. In
that case, install from source instead of disabling system security controls.

## Install from source

Clone the repository and install the command with the Go toolchain:

```bash
git clone https://github.com/16ur/arag.git
cd arag
go install ./cmd/arag
```

The binary is installed in `GOBIN`, or in the `bin` directory of the first
`GOPATH` entry when `GOBIN` is unset.

When `go env GOBIN` is empty, add the default Go binary directory to your
shell configuration. For zsh:

```bash
echo 'export PATH="$PATH:$(go env GOPATH)/bin"' >> ~/.zshrc
source ~/.zshrc
```

If `go env GOBIN` returns a custom directory, add that directory to `PATH`
instead. Verify the installation and start arag with:

```bash
command -v arag
arag
```

To build a repository-local binary instead:

```bash
make build
./bin/arag
```

The repository-local build requires Make. Developers use the same Make targets
for formatting and quality checks.

## Connect

Running `arag` without arguments opens the interactive connection screen.
Seedhost is selected by default. Entering a username generates:

```text
https://mud.seedhost.eu/<username>/webdav
```

Only the username and password are required for that preset. Select
`Custom WebDAV` to enter another standard WebDAV URL. The password is masked,
kept in memory for the current session, and never written by arag.

Advanced users and automated environments can bypass the connection screen:

```bash
arag \
  -url "https://example.com/webdav" \
  -user "USERNAME" \
  -player auto \
  -timeout 30s
```

Direct mode requests the password without displaying it. `ARAG_PASSWORD` can
provide the password in automated environments, but environment variables are
less secure than interactive input and must not be stored in shell history or
committed files.

`--player` accepts `auto` or `iina`. The default `auto` mode currently selects
IINA on macOS. Player resolution happens when the WebDAV session is created,
never while rendering the interface. VLC will be added through the same
selection mechanism.

Run `arag -h` to display all command-line options or `arag --version` to print
the installed version.

## Keyboard shortcuts

- up/down arrows or `j`/`k`: move the selection;
- `Enter` or `l`: open the selected directory or file;
- left arrow, `h`, or `Backspace`: return to the parent directory;
- `i`: inspect complete entry details;
- `/`: search the current directory;
- `f`: cycle through all, unwatched, and watched entries;
- `w`: mark or unmark the selected video or directory as watched;
- `?`: open or close built-in help;
- `q`: open the quit confirmation;
- `Ctrl+C`: quit immediately.

When the list is longer than the available space, arag keeps up to two rows of
context above and below the selection. The margin is reduced naturally near
the beginning or end of the list and on very small terminals.

Opening an MKV or MP4 file first displays a confirmation. Confirming creates a
temporary authenticated stream and opens it in IINA. IINA receives neither the
WebDAV password nor the remote media URL.

Watched videos and completed directories display a `✓` marker in the list.
Directory state is explicit: marking a season does not automatically mark its
episodes or parent series directory. This state is stored locally, not written
to the WebDAV server. arag stores only opaque SHA-256 identifiers derived from
the account scope and entry URL; file names, remote URLs, and credentials are
not written to watched history.

Press `/` to search the entries already loaded for the current directory.
Search is case-insensitive and updates as text is entered. `Enter` applies the
current query, while `Esc` clears it. Search does not recursively load remote
directories or make another WebDAV request.

Press `f` to cycle through `All`, `Unwatched`, and `Watched`. Status filters
include only videos and directories when active, combine with the current text
search, and remain active while navigating. Filtering is local and does not
make another WebDAV request.

## Security

arag keeps WebDAV credentials in memory for the application session. During
playback, authentication remains inside a temporary HTTP endpoint bound to
`127.0.0.1` with a random path token. Closing arag stops that endpoint.

Watched history is saved in the operating system's user configuration
directory with owner-only file permissions. On macOS, the file is
`~/Library/Application Support/arag/watched.json`.

Never include real credentials, private URLs, authorization headers, or stream
tokens in issues. Report suspected vulnerabilities according to the
[security policy](SECURITY.md).

## Development

The repository provides these common commands:

| Command | Purpose |
| --- | --- |
| `make run` | Run arag from source |
| `make build` | Build `bin/arag` |
| `make release VERSION=vX.Y.Z` | Build macOS release archives |
| `make test` | Run all tests |
| `make test-race` | Run tests with the race detector |
| `make coverage` | Write `coverage.out` |
| `make format` | Format Go source files |
| `make check` | Check formatting, modules, vet, and tests |

Run `make check` and `make test-race` before submitting a change. GitHub Actions
runs the same checks for every push and pull request.

## Documentation

- [Project overview](docs/PROJECT_OVERVIEW.md)
- [Architecture](docs/ARCHITECTURE.md)
- [Terminal interface](docs/tui.md)
- [WebDAV behavior](docs/webdav.md)
- [Architecture decisions](docs/DECISIONS.md)
- [Release process](docs/RELEASING.md)
- [Roadmap](docs/ROADMAP.md)

See [CONTRIBUTING.md](CONTRIBUTING.md) before proposing a change.
