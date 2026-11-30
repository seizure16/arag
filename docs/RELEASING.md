# Releasing

Releases follow Semantic Versioning tags such as `v0.1.0`. A release tag starts
a GitHub Actions workflow that validates the repository, builds the supported
macOS binaries, and creates a draft GitHub release.

## Release assets

The release contains:

- `arag_<version>_darwin_arm64.tar.gz` for Apple Silicon;
- `arag_<version>_darwin_amd64.tar.gz` for Intel Macs;
- `checksums.txt` with SHA-256 checksums for both archives.

Each archive contains the `arag` binary, project documentation, contribution
and security guidance, and the license. The version tag is injected into the
binary and is available through `arag --version`.

Release binaries are currently unsigned and not notarized. This limitation
must remain visible in the release notes until a secure signing workflow is
implemented.

## Prepare a release

1. Update `main` and confirm that the worktree is clean.
2. Confirm that the CI workflow passes.
3. Review the roadmap and user-facing documentation. Confirm examples launch
   the web UI by default and do not require the deprecated `-web` flag.
4. Run the complete local validation:

   ```bash
   make check
   make test-race
   ```

5. Preview the release archives locally:

   ```bash
   make clean
   make release VERSION=v0.1.0
   ```

6. Inspect both archives and verify the native binary:

   ```bash
   tar -tzf dist/arag_0.1.0_darwin_arm64.tar.gz
   tar -xzf dist/arag_0.1.0_darwin_arm64.tar.gz -C /tmp
   /tmp/arag_0.1.0_darwin_arm64/arag --version
   ```

Smoke-test the native binary with `-no-browser`: open its printed loopback
address, connect through the browser form, browse with arrows and `hjkl`, and
validate playback on macOS with IINA. Stop Arag with Ctrl+C. Also run
`node --test internal/webui/assets_test.cjs` for frontend behavior coverage.

## Create the release

Create and push an annotated tag only after the release commit is on `main`:

```bash
git tag -a v0.1.0 -m "arag v0.1.0"
git push origin v0.1.0
```

The release workflow then:

1. runs formatting, module, vet, test, and race checks;
2. builds both macOS archives;
3. generates SHA-256 checksums;
4. verifies that the archives are readable;
5. creates a draft GitHub release with generated release notes and assets.

Review the draft on GitHub before publishing it. Add a concise feature summary,
installation notes, supported platforms, and known limitations, including the
absence of code signing and notarization. Test at least one downloaded archive
before making the release public.

Do not move or reuse a published release tag. Corrections after publication
must use a new patch version.
