# Web-only MVP

- [x] custom WebDAV URL configuration
- [x] interactive WebDAV connection screen
- [x] Seedhost preset
- [x] HTTP Basic authentication with hidden input once per session
- [x] WebDAV connection with timeout and cancellation
- [x] parse `PROPFIND` XML responses
- [x] normalize URLs and paths returned by the server
- [x] lazy navigation with `Depth: 1`
- [x] arrow-key and `hjkl` navigation
- [x] return to the parent directory
- [x] loading, empty, and error states
- [x] discoverable web controls and keyboard navigation
- [x] responsive browser layout for long names
- [x] details panel for the selected file or directory
- [x] explicit Play in IINA action in video details
- [x] player contract connected to the web playback action
- [x] authenticated loopback streaming proxy with byte-range support
- [x] validated and testable IINA loopback URL launcher
- [x] connect selected videos to IINA without exposing credentials
- [x] validate playback and seeking with IINA against a real WebDAV server
- [x] unit tests for the XML parser
- [x] integration tests with a local fake WebDAV server
- [x] installation and configuration documentation

- [x] web interface as the sole UI with embedded assets
- [x] default browser launch and optional `-no-browser` startup
- [x] background Movies catalog scans and optional TMDB identification

---

# V1

- [x] platform-aware player registry and automatic selection
- [ ] external player selection
- [ ] VLC support
- [ ] optional storage in the operating system's secure credential store
- [ ] additional WebDAV presets
- [x] prebuilt binaries for supported platforms
- [ ] signed and notarized macOS binaries
- [x] search within the current directory
- [x] local watched-state filtering
- [x] persistent local watched state for videos
- [x] explicit watched state for directories
- [ ] persistent navigation history

## Quality criteria

- [x] no network requests, I/O, or business logic during rendering
- [x] no secrets in files, logs, or error messages
- [x] no information communicated through color alone
- [x] distinct errors for invalid URLs, rejected authentication, unavailable
      servers, and invalid WebDAV responses
- [x] navigation usable without knowing Vim shortcuts
