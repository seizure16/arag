# Security policy

arag handles WebDAV credentials and creates temporary local media streams.
Security reports must therefore avoid public disclosure of sensitive details.

Optional TMDB access uses `ARAG_TMDB_TOKEN` from the process environment. Arag
does not persist or return this token to the browser. Do not include it in shell
history, source control, screenshots, diagnostics, or issue reports. Environment
variables are not a credential vault and may be visible to local process tools
or inherited child processes. Searches send the requested title and year to TMDB;
selected associations and non-sensitive metadata are cached locally. Poster
requests use the fixed TMDB image origin without authentication.

## Reporting a vulnerability

Do not open a public issue for a suspected vulnerability.

Use GitHub's private vulnerability reporting feature from the repository's
**Security** tab. Include enough information to reproduce the problem, but
remove all real credentials, authorization headers, private WebDAV URLs, and
temporary stream tokens.

If the private reporting button is unavailable, open a public issue containing
no vulnerability details and request a private contact channel.

The report should contain:

- the affected commit or release;
- the operating system;
- a minimal reproduction;
- the expected and actual security behavior;
- any sanitized logs or error messages.

## Supported versions

arag does not have a stable release yet. Security fixes currently target the
latest revision of the default branch.
