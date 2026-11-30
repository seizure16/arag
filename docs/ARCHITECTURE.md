# Architecture

The project is divided into distinct responsibilities.

## Local web interface

`arag` starts the local web interface, the sole UI, and opens the browser by
default. `-no-browser` prints the address without opening it. `-web` is a
deprecated compatibility no-op.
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
the existing identifier algorithm so previously saved watched state remains
compatible.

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

Embedded HTML, CSS, and JavaScript provide connection forms, grid/list views,
breadcrumbs, current-folder filtering, details, and keyboard navigation. Arrow
keys remain available alongside `hjkl`; important information never depends on
color alone. The browser does not parse WebDAV XML or hold server credentials.

Rendering only presents state: no network requests, I/O, or business logic.
Event handlers call the local API asynchronously. Go owns session validation,
WebDAV access, persistence, and player operations. Long-running scans and metadata
jobs run asynchronously with cancellation and generation checks so stale work
cannot overwrite the current session. Loading, empty, progress, and recoverable
error states keep the interface usable while work is pending.

---

## WebDAV

Responsibilities:

- authentication;
- `PROPFIND` requests;
- XML parsing;
- URL and path normalization;
- timeout enforcement.

The client returns Go values.

Navigation uses `Depth: 1`. Folder navigation does not load the entire remote tree; an explicit Movies
catalog scan traverses only its bounded configured source.

---

## Player

Responsibilities:

- open a URL in an external player;
- adapt the invocation to the selected player.

The player does not depend on the web presentation layer.

Player kinds are parsed independently from their platform implementation.
`auto` resolves to the preferred compatible launcher for the current operating
system; it currently selects IINA on macOS. Explicit selection and automatic
resolution use the same registry path. Resolution occurs during session
creation and never during rendering.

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

Connection details come from the browser form, not CLI flags or a password
environment variable. Startup options configure the request timeout, player,
Movies source, and browser launch. Credentials remain in memory; no connection
configuration or secrets are persisted.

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
video identifiers retain their original format and remain compatible. The library
loads and persists watched identifiers outside rendering and exposes watched
flags to the browser through snapshots.

Watched state remains local and never requires `PROPPATCH` or another mutation
of the WebDAV server. This keeps the feature compatible with read-only and
standard WebDAV servers.

## Main flow

1. `arag` binds the local web server and opens the browser unless `-no-browser`
   is set. Assets are embedded; no frontend build service or CDN is needed.
2. The browser displays the connection form. Seedhost derives its URL from the
   username; Custom WebDAV allows an editable URL.
3. Submitting calls the local API asynchronously. The backend validates the
   configuration, resolves the player, creates the client, and requests the root
   using `PROPFIND`.
4. A successful connection presents the file browser. Subsequent folder
   navigation loads only the requested directory. Local filters use loaded data.
5. Movies scans and metadata jobs publish progress independently of browser
   polling. Disconnecting or replacing a session cancels obsolete work.
6. **Play in IINA** creates a temporary authenticated loopback stream and passes
   only its local URL to the player. A replacement stream or shutdown closes it.
7. Watched actions persist local identifiers and update visible state without
   modifying the WebDAV server.
8. Browser tabs share the process session. Closing a tab does not stop Arag;
   Ctrl+C shuts down the server and active streaming proxy.
