# Project overview

arag is a general-purpose WebDAV browser for exploring remote files from a
local web interface and quickly opening videos in an external player.

Seedhost is the first provided preset because it is the initial use case. A
preset supplies provider-appropriate defaults without locking the client to
that provider. Custom WebDAV configuration remains available at all times.

## Goals

- Browse files on any compatible WebDAV server.
- Provide a Seedhost preset, followed by other presets as needed.
- Provide a local web interface as the sole UI, with embedded assets.
- Open videos in an external player.
- Use IINA for the MVP without making it an architectural requirement.
- Provide fluid keyboard navigation with the arrow keys.

## Product principles

- the product must remain usable with standard keyboard navigation: arrow keys and
  discoverable controls are always available;
- important information must never be communicated through color alone;
- errors must explain their cause and, when possible, how to resolve them;
- directory loading must remain incremental and cancelable;
- passwords must never be stored in plain text.

## Outside the MVP scope

- persistent navigation history;
- official support for multiple players and platforms;
- persistent secret storage in operating system credential stores.
