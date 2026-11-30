# arag

A local web app for browsing your WebDAV files and watching remote movies in IINA.
Connect to any standard WebDAV server or use the built-in Seedhost preset.

- Browse folders or view your movies in a poster grid.
- Identify movies with TMDB: synopsis, genres, cast, and ratings.
- Play videos in IINA and keep track of watched movies.

Arag is in active development. Playback currently requires macOS and IINA on
the same Mac as Arag.

## Run locally

You need **Go 1.26.5+**, access to a **WebDAV server**, and **IINA** for playback.
No Node.js or frontend setup is required.

```bash
git clone https://github.com/16ur/arag.git
cd arag
go run ./cmd/arag
```

Arag opens your browser automatically. Enter your WebDAV URL and credentials,
or select **Seedhost** and enter your username and password.

The app runs only on `127.0.0.1`. Keep it running during playback; press
**Ctrl+C** in the terminal to stop it. WebDAV credentials stay in memory and
are not saved. Your catalog and watched status are saved locally.

## Use it

- **Folders**: browse your server and filter the current directory.
- **Movies**: browse videos under `films/`, relative to your WebDAV root.
- **TV Shows**: recursively scan `series/` and browse shows, seasons, and episodes.
  Episode names using `S01E03` or `1x03` are grouped locally, including seasons in
  separate folders. Unrecognized videos remain accessible. Mark episodes watched
  manually, individually or for a whole season; season actions affect only episodes
  currently present. Progress counts only episodes present in your catalog, not all aired episodes.
  TMDB identification and manual corrections are independent of Movies.
- **Sync library**: update the catalog and identify missing movies when TMDB is configured.
- Open a movie and select **Play in IINA**. Mark it watched manually.
- Correct a match with **Reidentify movie**. Use **Library options → Refresh movie metadata**
  to update existing details without changing matches or watched status.

To use a different movie folder:

```bash
go run ./cmd/arag -movies-source 'media/films/'
```

Use `-tv-shows-source 'media/series/'` to select a different TV source relative
to the WebDAV root. Scanning and identification never rename, move, or modify
remote files: all grouping and associations stay in the local catalog, so seeded
torrents are left untouched.

Add `-no-browser` to print the local address without opening it. Use `-help`
for all options. To build a reusable binary: `go build -o ./bin/arag ./cmd/arag`,
then run `./bin/arag`.

## Automatic startup on macOS

From the project directory, install the per-user background service:

```bash
sh scripts/macos-service.sh install
```

The script builds and copies Arag into `~/Library/Application Support/arag/service`,
starts it immediately, and registers it to start at login without opening a browser.
Bookmark `http://127.0.0.1:8484`. The service listens only on this Mac and restarts
if it exits, with a restart throttle. Port 8484 must be available.
Run the install command again after source changes to build and deploy an update.

```bash
sh scripts/macos-service.sh status
sh scripts/macos-service.sh restart
sh scripts/macos-service.sh uninstall
```

Uninstalling preserves the catalog and watched history. Sleep and shutdown still
make Arag unavailable. WebDAV credentials must be entered again after a restart.
The LaunchAgent does not load your shell profile or copy `ARAG_TMDB_TOKEN`. It
reads the optional TMDB token from the macOS keychain instead (see below). Never
put secrets in the LaunchAgent plist. Service output is discarded rather than written to log files.
For startup troubleshooting, uninstall the service, build a local binary, and run
it manually with `-no-browser -port 8484` to see startup errors.

For manual startup at a fixed address, use `arag -no-browser -port 8484`.

## Optional: TMDB metadata

Set `ARAG_TMDB_TOKEN` to your TMDB **API Read Access Token** before starting
Arag. For an interactive Bash or Zsh session, enter it at the hidden prompt:

```bash
read -r -s ARAG_TMDB_TOKEN
export ARAG_TMDB_TOKEN
go run ./cmd/arag
unset ARAG_TMDB_TOKEN
```

For the macOS background service, save the token in the login keychain:

```bash
sh scripts/macos-service.sh configure-tmdb
```

Run this command in your own terminal: the password prompt hides your input.
Paste the **API Read Access Token**, not the API key. The command saves it under
service `com.arag.tmdb`, account `tmdb`, and restarts the running service. Updating
an older installation first requires `sh scripts/macos-service.sh install`.
The secret is not placed in process arguments, the plist, or a plaintext file.
macOS may request permission to read the keychain item. Access uses Apple's
`security` tool; other processes running as your user may also invoke that tool.
If the keychain is locked or access is denied, Arag starts without TMDB.
For manual startup, `-tmdb-keychain` enables the same lookup; an explicit
`ARAG_TMDB_TOKEN` takes precedence. Uninstalling the service preserves this item.
To remove it, use Keychain Access or run
`security delete-generic-password -s com.arag.tmdb -a tmdb`, then restart Arag.

Without a token, browsing, playback, and watched status still work. Do not put
the token in source files or shell history. The environment-variable method does not save it; environment
variables are not a secure vault.

This product uses the TMDB API but is not endorsed or certified by TMDB.

---

See the [documentation](docs/README.md), [contribution guide](CONTRIBUTING.md),
and [security policy](SECURITY.md) for more details.
