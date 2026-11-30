# Architecture decisions

Earlier records retain their historical wording. ADR 011 supersedes terminal-UI
and direct connection startup details; shared protocol, security, and persistence
decisions remain applicable.

# ADR 001: Lazy navigation

## Context

A seedbox may contain several thousand files.

## Decision

The TUI never loads the entire directory tree. It only requests the current
directory and its direct children.

---

# ADR 002: WebDAV instead of SSH

## Context

The application needs one reliable protocol for browsing remote files.

## Decision

Use WebDAV exclusively. Never parse HTML directory listings.

---

# ADR 003: Generic WebDAV client with presets

## Context

The core product must work with any standard WebDAV server. A preset such as
Seedhost can simplify provider configuration without adding provider-specific
behavior to the WebDAV client.

## Decision

Keep the WebDAV URL configurable. A preset only supplies default values that
user configuration can override.

---

# ADR 004: Interchangeable external player

## Context

IINA addresses the initial macOS use case but must not limit arag to one
application or platform.

## Decision

Implement IINA for the MVP behind a minimal player contract. VLC and other
players may be added after the MVP.

---

# ADR 005: No plain-text secret storage

**Status:** Superseded in part by ADR 011 for UI and credential entry details;
the shared security and persistence principles remain in force.

## Context

Requesting the password before every playback would significantly harm the
experience, but storing it in the configuration file is unacceptable.

## Decision

For the MVP, request the password once without echo at startup and keep it in
memory for the session only. Automated environments may use an environment
variable. A later version may use the operating system's secure credential
store when the user explicitly enables persistence.

The password must never appear in logs, error messages, or shell history.

---

# ADR 006: Short, configurable network timeouts

## Context

A TUI must report an unavailable server promptly without giving up too early
on a slow seedbox.

## Decision

Use these initial values:

- 10 seconds to establish a connection and receive response headers;
- 30 seconds at most for a navigation `PROPFIND` request;
- immediate cancellation when the user exits or starts a navigation action
  that supersedes the current request.

These values are configurable. Media playback does not use the navigation
timeout because its duration is managed by the external player.

---

# ADR 007: Loopback proxy for authenticated playback

## Context

Passing WebDAV credentials in a media URL or player command-line argument can
expose them through process inspection, logs, errors, or player history.
Different external players also support HTTP authentication differently.

## Decision

arag exposes each selected media URL through a temporary HTTP endpoint bound
only to `127.0.0.1`. The endpoint uses a random port and a cryptographically
random token. It adds Basic authentication only when requesting the fixed
remote media URL.

The proxy supports `GET`, `HEAD`, and HTTP byte ranges so that external players
can seek without downloading the complete file. It rejects cross-origin
redirects and never operates as a general-purpose proxy.

External players receive only the temporary loopback URL. They never receive
WebDAV credentials.

---

# ADR 008: Interactive connection as the default entry point

**Status:** Superseded in part by ADR 011 for UI and credential entry details;
the shared security and persistence principles remain in force.

## Context

Requiring WebDAV flags before the TUI starts makes initial use unnecessarily
technical. The application still needs a direct path for automation and
experienced users.

## Decision

Starting arag without a WebDAV URL displays a connection form inside the TUI.
Seedhost is the default preset and derives a read-only server URL from the
username. A Custom WebDAV option exposes an editable URL, preserving the
generic client. Both options collect a username and masked password. Submitting
the form creates and validates the session in a Bubble Tea command before
transitioning to the file browser.

Command-line connection options remain supported and bypass the form. The
password field is cleared after a successful connection, and credentials are
never persisted by the form.

---

# ADR 009: Local watched-video history

**Status:** Superseded in part by ADR 011 for UI and credential entry details;
the shared security and persistence principles remain in force.

## Context

WebDAV does not provide a portable watched-video state. Custom WebDAV
properties require write access and are not handled consistently by every
server, while sidecar files would clutter remote directories.

## Decision

Store watched state locally in the operating system's user configuration
directory. The TUI toggles a selected supported video or directory with `w` and
displays a textual `✓` marker in addition to any styling. Directory state is
explicit and does not propagate to parents or children.

The history file contains only opaque SHA-256 identifiers derived from the
connection scope, entry type, and normalized entry URL. It does not contain
credentials, remote URLs, paths, or file names. Writes are atomic and use
owner-only permissions. Renaming or moving a remote entry may cause it to be
treated as a new entry.

---

# ADR 010: Platform-aware player resolution

## Context

IINA uses the short-lived macOS `open` helper, while VLC may run as a direct,
long-lived process on macOS or Windows. Hard-coding either invocation in the
session factory would mix player selection, platform behavior, and WebDAV
credentials.

## Decision

Represent player selection with validated player kinds and resolve them during
session creation. `auto` chooses the preferred compatible launcher for the
current platform and currently resolves to IINA on macOS. Unsupported and
unknown selections use distinct errors.

Keep process execution behind an internal executor with synchronous helper and
non-blocking process modes. Every launcher passes arguments directly without a
shell, validates the loopback URL before execution, and must not include stream
tokens in returned errors. The player contract and authenticated streaming
proxy remain unchanged.


---

# ADR 011: Web interface as the sole UI

## Status

Accepted. Supersedes the terminal presentation and direct CLI connection paths
in earlier records, including the credential-entry details in ADR 005, the
startup flow in ADR 008, and terminal controls in ADR 009. Earlier references
to the TUI in ADR 001 and ADR 006 describe historical context, not a current UI.

## Context

Maintaining two interfaces duplicates presentation and interaction behavior.
The local web interface already provides browsing, watched state, catalog jobs,
metadata, and external-player playback while preserving generic WebDAV support.

## Decision

Use the local web interface as the only UI. `arag` starts a loopback-only server
and opens the browser by default. Supported startup options are `-no-browser`,
`-movies-source`, `-timeout`, `-player`, and `-version`. `-web` remains accepted
as a deprecated no-op for compatibility. Remove `-url`, `-user`, and
`ARAG_PASSWORD`; users enter all WebDAV connection details in the browser form.
The optional `ARAG_TMDB_TOKEN` metadata setting remains independent.

Keep assets embedded and business logic in Go services rather than rendering.
Run network requests and long-running work asynchronously with cancellation and
stale-result protection. Preserve arrow keys alongside `hjkl` and never rely on
color alone. Keep credentials in memory, protect the local API, sanitize errors,
and pass only temporary loopback URLs to interchangeable external players.

## Consequences

There is no terminal UI or direct CLI authentication path. Existing watched IDs
and useful WebDAV, streaming, player, and persistence contracts remain compatible.
Browser tabs share one local session; this is not a LAN-facing service. The
browser and IINA must run on the same Mac for MVP playback.
