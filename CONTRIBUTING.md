# Contributing

Thanks for helping improve arag.

## Before starting

For a bug fix, provide a minimal reproduction. For a significant feature or
architectural change, open an issue first so that its product scope and
security implications can be discussed before implementation.

Never include real credentials, private WebDAV URLs, authorization headers, or
temporary stream tokens in an issue, test fixture, screenshot, or commit.

## Development setup

Requirements:

- Go 1.26.5 or later;
- Make;
- macOS and IINA only when manually validating MVP video playback.

Clone the repository and run the required checks:

```bash
git clone https://github.com/16ur/arag.git
cd arag
make check
make test-race
```

Use `make run` to start the local web interface from source. Use
`go run ./cmd/arag -no-browser` to open the printed address manually. `make help` lists all
available development commands.

## Design principles

- prefer simplicity and explicit names;
- avoid premature abstractions and unnecessary dependencies;
- give each package a clear responsibility;
- prefer small functions and avoid functions longer than 100 lines;
- document every public package and exported identifier;
- write code, identifiers, comments, user-facing text, documentation, and
  commit messages in English.

## Product constraints

- preserve compatibility with generic WebDAV servers;
- implement provider-specific behavior as presets;
- always use WebDAV and never parse HTML directory listings;
- never store or log a secret in plain text;
- keep rendering free of network requests, I/O, and business logic;
- run network and long-running work asynchronously, cancel obsolete work, and
  prevent stale results from replacing current session state;
- accompany new WebDAV parsing behavior with XML tests;
- preserve arrow-key navigation and discoverable controls;
- do not communicate information through color alone;
- keep the player contract independent from IINA.

## Tests

Node.js is required for frontend behavior tests, but not to build or run Arag.

Add tests at the same level as the changed behavior:

- library and HTTP handler tests for session state and API behavior;
- frontend behavior tests for keyboard interactions (`node --test internal/webui/assets_test.cjs`);
- rendering tests for responsive or visual behavior;
- XML and HTTP tests for WebDAV changes;
- loopback integration tests for streaming changes;
- command-runner tests for external player launchers.

All changes must pass:

```bash
make check
make test-race
```

Manual WebDAV testing must use a private test account. Sanitize screenshots and
diagnostics before sharing them.

## Commits and pull requests

Use Conventional Commits with an English subject, for example:

```text
feat(webui): improve keyboard navigation
fix(webdav): preserve escaped directory paths
docs: clarify source installation
```

Keep commits focused. A pull request should explain the user-facing problem,
the chosen solution, and how the behavior was validated. Update documentation
and architecture decisions when behavior or project constraints change.
