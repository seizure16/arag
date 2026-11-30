# Architecture

The project is divided into distinct responsibilities.

## Local web interface

`arag -web` runs an alternative interface without replacing the terminal UI.
`internal/webui` embeds static HTML, CSS, and JavaScript and exposes a small JSON
API on an ephemeral IPv4 loopback listener. It checks the exact Host, Origin,
Fetch Metadata, JSON content type, and a random CSRF token before mutations.
Responses disable caching and enforce a same-origin Content Security Policy.
Credentials and remote media URLs are never returned by the API. Error messages
are sanitized instead of forwarding upstream errors that might contain URLs.

`internal/library` coordinates one authenticated session, lazy depth-one
navigation, opaque item handles, breadcrumbs, manual watched state, and playback.
Requests are serialized. Failed navigation retains the previous listing; failed
connection retains the previous session. Only currently listed or catalogued
video handles may trigger playback, rather than accepting arbitrary URLs from
the browser.

Playback uses an application-lifetime context independent of the HTTP request.
Disconnect, replacement playback, and process shutdown stop active streams. A
failed launch retains the previous stream. `internal/watched.EntryID` preserves
the existing identifier algorithm across both interfaces. The existing TUI
continues to manage its own presentation and navigation state.

### Movies indexing

The Movies catalog scans a configurable relative source (`films/` by default)
with sequential depth-one WebDAV requests. Traversal runs outside the browser
state lock, allowing catalog snapshots and progress polling during remote I/O.
Scan cancellation follows the authenticated session lifetime; disconnected or
replaced sessions cannot publish results into the new session. Traversal is
bounded and deduplicated, and entries must remain inside the configured source.

Catalog snapshots expose opaque session handles, never remote URLs. Successful
scans are persisted atomically with restricted permissions in a local JSON file
scoped to the connection and source. Persisted items contain relative paths,
names, and sizes, not credentials or full server URLs. Cached entries reuse the
existing watched-ID algorithm. Failed scans do not replace a previous complete
catalog; manual scanning refreshes additions and removals.

### Assisted TMDB metadata

`internal/tmdb` implements bounded HTTPS search, detail, and poster requests
against fixed official origins. Metadata requests use the read access token
provided through `ARAG_TMDB_TOKEN`; image requests never receive authentication.
Redirects are rejected, upstream errors are sanitized, and response sizes and
request lifetimes are bounded. No frontend dependency is added.

The library metadata provider is optional and interchangeable. Identification
begins with a conservative filename-derived query and user-selected match.
The backend fetches the selected movie details rather than trusting browser-
supplied titles or image URLs. The catalog stores validated metadata alongside
each relative media path, remaining backward compatible with older catalog
files. Rescans retain associations for unchanged paths. Metadata mutations are
saved atomically before publication, and stale network results cannot update a
replaced session or scan generation.

Movie detail requests append credits to the same bounded API response. Optional
metadata includes runtime in minutes, genre names, directors, the first four
billed cast members, and TMDB vote average/count. Missing values remain absent;
legacy catalogs need no migration. New list fields are validated and defensively
copied at provider, persistence, and snapshot boundaries. Existing associations
are not automatically refreshed: reidentifying the same movie fetches the richer
record while preserving the no-overwrite behavior of library sync.

The poster endpoint accepts only validated image paths from session search
results or saved associations. It is not a general-purpose URL proxy. The
browser uses same-origin image URLs and retains placeholders for failed images.
Attribution uses the unmodified TMDB logo embedded with the application and the
required non-endorsement notice. No token is stored persistently.

The protected sync endpoint starts an application-owned scan followed by missing
identification only after a successful scan and catalog save. With no metadata
token it completes after scanning. A sync snapshot exposes a monotonically
increasing run ID, running flag, phase, and safe error. Completion hooks chain
the two existing workers independently of browser polling or request lifetime.
Stopping invalidates both phases, retaining the previous completed catalog and
already saved associations. The legacy scan action remains scan-only.

Bulk identification is explicitly started by the user and operates on a snapshot
of missing associations after a completed scan. A single sequential worker uses
the application context, not the initiating HTTP request. It searches the guessed
title and year and resolves the first candidate through the details endpoint.
Every successful match is validated and atomically persisted before publishing
progress. Existing associations are checked again before writing and never
overwritten. Empty results leave a file unidentified; provider and persistence
errors stop the run with a sanitized message and retain previous matches.

The catalog snapshot exposes running, processed, matched, unmatched, and skipped
counts along with stopped/error states. The frontend polls while a sync, scan,
or identification job runs. Compact controls show progress only while active,
completion notifications are transient and deduplicated by sync ID, and errors
remain dismissible. First-result guidance lives in collapsed accessible help.
Explicit stop, manual association changes, scans,
disconnects, and shutdown invalidate the worker; canceled or stale responses
cannot publish after a replacement run. The job never starts automatically and
is not persisted as a resumable queue: a new run considers remaining missing
associations. Requests are paced sequentially rather than fanned out.

There is no browser video playback. Each
supported video remains a separate item; indexing is not movie identification.
Browser tabs share one local session; this API is not a multi-user or LAN-facing
service.

## UI

Bubble Tea V2.

Responsibilities:

- rendering;
- adaptive terminal styling;
- WebDAV connection form and preset state;
- navigation;
- local filtering of the current directory;
- keyboard shortcuts and responsive built-in help;
- loading, confirmation, and error states.

The UI does not know about WebDAV XML.

`View()` only produces a representation of the current state. It does not
start network requests or contain business logic. Bubble Tea commands execute
side effects.

The UI requests the terminal background color during initialization. `Update()`
stores whether that background is light or dark, and `View()` selects the
corresponding presentation styles without performing terminal I/O. Lip Gloss
handles ANSI styling, Unicode-aware widths, and responsive panel composition.
`Update()` also maintains the list viewport offset so long directories retain
a two-row scroll margin without moving navigation logic into `View()`.

---

## WebDAV

Responsibilities:

- authentication;
- `PROPFIND` requests;
- XML parsing;
- URL and path normalization;
- timeout enforcement.

The client returns Go values.

Navigation uses `Depth: 1`. The client never loads the entire remote tree.

---

## Player

Responsibilities:

- open a URL in an external player;
- adapt the invocation to the selected player.

The player does not know about Bubble Tea.

Player kinds are parsed independently from their platform implementation.
`auto` resolves to the preferred compatible launcher for the current operating
system; it currently selects IINA on macOS. Explicit selection and automatic
resolution use the same registry path. Resolution occurs during session
creation and never in `View()`.

IINA is the first MVP implementation. The package contract and resolver do not
depend on IINA, allowing VLC or another player to be added without changing the
UI-to-player boundary.

The IINA launcher accepts only tokenized HTTP URLs using an IP loopback
address and an explicit port. It invokes `/usr/bin/open` directly with
separate arguments and never through a shell. Remote URLs, credentials,
queries, and fragments are rejected before process execution.

The command executor supports two launch modes: waiting for a short-lived
system helper such as macOS `open`, or starting and asynchronously reaping a
long-running player process. IINA keeps the helper mode. VLC can use the
non-blocking mode when launched directly on Windows.

The IINA launcher is composed with the streaming proxy by the `Streaming`
player. Authentication remains inside the proxy and is never included in the
URL or arguments passed to IINA. A failed player launch closes the newly
created stream. A successful launch replaces and closes the previous stream.

---

## Streaming proxy

Responsibilities:

- expose one fixed remote media URL through a temporary loopback URL;
- add WebDAV authentication only to upstream requests;
- forward byte-range requests and media response headers;
- prevent credentials from reaching the external player;
- stop the local endpoint when its context is canceled.

The proxy listens only on `127.0.0.1`, uses a random port and a cryptographically
random path token, and accepts only `GET` and `HEAD`. It never acts as a general
forward proxy. Cross-origin upstream redirects are rejected.

The proxy streams response bodies directly and does not load complete media
files into memory. Navigation timeouts do not apply to media bodies.

---

## Configuration

Responsibilities:

- load the URL, preset, username, and player;
- apply default values;
- validate configuration without performing a network request.

Non-sensitive configuration may be stored in a file. Secrets are never written
to it in plain text.

---

## Watched history

Responsibilities:

- retain manually marked videos and directories between application sessions;
- persist changes atomically in the user configuration directory;
- keep file permissions restricted to the current user;
- store only opaque identifiers rather than server URLs or file names.

Each watched video or directory has an independent SHA-256 identifier derived
from the connection scope, entry type, and normalized entry URL. Directory
state never propagates to parents or children. Credentials, URL queries,
fragments, file names, and paths remain absent from the stored data. Existing
video identifiers retain their original format and remain compatible. The UI
keeps the loaded identifiers in model state, while a Bubble Tea command
performs each disk write. `View()` only renders the resulting watched flags.

Watched state remains local and never requires `PROPPATCH` or another mutation
of the WebDAV server. This keeps the feature compatible with read-only and
standard WebDAV servers.

## Main flow

1. Without a command-line URL, the UI displays the WebDAV connection form.
2. The Seedhost preset derives its read-only URL from the username in
   `Update()`. Custom WebDAV keeps an editable URL.
3. Submitting the form runs a session factory in a Bubble Tea command.
4. The factory validates configuration, resolves the selected player, creates
   the client, and loads the root with `PROPFIND`.
5. A successful result replaces the connection form with the file browser.
6. Subsequent navigation commands request only the current directory.
7. `Update()` incorporates command results and `View()` renders state without
   performing I/O.
8. After a file is confirmed, the streaming proxy creates a temporary local
   URL for the authenticated remote media.
9. The player opens the temporary local URL without receiving WebDAV
   credentials.
10. The temporary endpoint remains available while arag is running and closes
    when it is replaced or the application exits.
11. Pressing `w` on a video or directory saves its watched state locally and
    refreshes the visible marker after the write succeeds.
12. Pressing `/` searches the entries already present in model state. Search
    never starts a WebDAV request and is cleared when changing directories.
13. Pressing `f` filters the same model state by watched status. The status
    filter remains active across navigation and never starts a WebDAV request.

When a command-line URL is provided, configuration creates the same client and
player before starting Bubble Tea, preserving a non-interactive entry path for
advanced users and automation.
