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
- **Sync library**: update the catalog and identify missing movies when TMDB is configured.
- Open a movie and select **Play in IINA**. Mark it watched manually.
- Correct a match with **Reidentify movie**. Use **Library options → Refresh movie metadata**
  to update existing details without changing matches or watched status.

To use a different movie folder:

```bash
go run ./cmd/arag -movies-source 'media/films/'
```

Add `-no-browser` to print the local address without opening it. Use `-help`
for all options. To build a reusable binary: `go build -o ./bin/arag ./cmd/arag`,
then run `./bin/arag`.

## Optional: TMDB metadata

Set `ARAG_TMDB_TOKEN` to your TMDB **API Read Access Token** before starting
Arag. For an interactive Bash or Zsh session, enter it at the hidden prompt:

```bash
read -r -s ARAG_TMDB_TOKEN
export ARAG_TMDB_TOKEN
go run ./cmd/arag
unset ARAG_TMDB_TOKEN
```

Without a token, browsing, playback, and watched status still work. Do not put
the token in source files or shell history. Arag does not save it; environment
variables are not a secure vault.

This product uses the TMDB API but is not endorsed or certified by TMDB.

---

See the [documentation](docs/README.md), [contribution guide](CONTRIBUTING.md),
and [security policy](SECURITY.md) for more details.
