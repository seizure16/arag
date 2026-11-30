# Project

arag is a WebDAV browser.

## Stack

- Go
- Local web UI with embedded HTML, CSS, and JavaScript

## Goal

Build a remote file browser with the web interface as its sole UI.

## Product scope

- Compatible with standard WebDAV servers.
- Seedhost is the first preset, not a client dependency.
- IINA is the MVP player, but the player must remain interchangeable.
- Current-directory filtering is supported; persistent navigation history is outside the MVP scope.

## Architecture

Web UI -> Library -> WebDAV

Web UI -> Library -> Player -> IINA for the MVP

## Constraints

Never parse HTML.

Always use WebDAV.

Keep rendering free of network requests, I/O, and business logic.

Run network requests, scans, metadata jobs, and player launches asynchronously
outside rendering. Cancel obsolete work and prevent stale results from replacing
the current session.

Prefer small functions.

Always document public packages.

Avoid dependencies when the standard library is sufficient.

Never store or log a secret in plain text.

Important information must never depend on color alone.

Keep arrow-key navigation in addition to `hjkl` shortcuts.

Write code, identifiers, comments, user-facing text, documentation, and commit
messages in English.
