# g2

G2 is a command-line toolkit for preparing and maintaining Gentoo software repositories (overlays). Use it to inspect ebuilds without sourcing them, reconcile Manifests, check package metadata, compute revisions, generate repository caches and make a searchable overlay website.

## When to use G2

G2 is for Gentoo overlay maintainers, package authors and CI jobs, including many jobs on non-Gentoo systems. It complements [Portage](https://wiki.gentoo.org/wiki/Portage) and [pkgcheck](https://github.com/pkgcore/pkgcheck). Portage is still the authority for actually building and installing packages; static analysis cannot prove that a package builds on every profile.

| Goal | Start with |
|---|---|
| Inspect an ebuild | `g2 ebuild explain`, `g2 ebuild query` |
| Check an overlay | `g2 lint repo .`, `g2 manifest verify .` |
| Plan a scoped ebuild installation | `g2 ebuild install --dry-run` |
| Generate a searchable overlay website | `g2 overlay site generate` |

## Installation

- Gentoo users who already enabled Arran's overlay can check availability and install `sudo emerge -av app-admin/g2-bin`.
- Download the archive or supported native package for your architecture from [G2 releases](https://github.com/arran4/g2/releases). Verify the release checksums and place the executable in your PATH. Release binaries do not require Go.
- To build from source, use Go 1.26 or later:

```sh
go install github.com/arran4/g2/cmd/g2@latest
g2 help
```

Most command groups provide `--help`. Prefer flags before positional arguments unless the command supports them elsewhere.

## Quick start

Try the small public test overlay without root privileges, without registering it in Portage and without changing your system:

```sh
git clone --depth 1 https://github.com/arran4/g2.git
cd g2
g2 ebuild query test-repo/app-test/masked-pkg/masked-pkg-1.0.ebuild --key DESCRIPTION
g2 versions bump 1.2.3 patch
g2 ebuild next-revision test-repo/app-test/masked-pkg 1.0
```

Actual expected output, one line per G2 command:

```text
A test package
1.2.4
1.0-r1
```

These commands inspect the ebuild or calculate a version/revision; they do not install or modify a package.

Generate a local example site:

```sh
g2 overlay site generate --out "$PWD/sample-site" test-repo
python3 -m http.server --bind 127.0.0.1 --directory sample-site 8080
```

Open <http://127.0.0.1:8080/> to view the generated repository and search. Stop the server with Ctrl-C. The small fixture is not intended as a production overlay; some deeper generated links have known limitations ([#682](https://github.com/arran4/g2/issues/682)).

From the root of your own overlay, start with read-only checks:

```sh
g2 lint repo .
g2 manifest verify .
```

Inspect failures and missing data rather than suppressing them. Cache and eclass analysis may need configured masters and explicit Portage evaluation; static CI results are not a native installation test.

## Further documentation

- [User documentation and tutorials](https://arran4.github.io/g2/) (also [Markdown source](docs/content/))
- [Command reference / man page](doc/g2.1.md)
- [G2 agent skill](skills/g2/SKILL.md)
- [Go package documentation](https://pkg.go.dev/github.com/arran4/g2)

## Modules & Commands

### `lazy`

Run `g2 lazy` on a Gentoo Linux terminal for a keyboard-first daily maintenance wizard.
Choose Sync + merge, Sync, Emerge (Update or Install), or Dispatch. The exact command
sequence stays at the bottom while changing presets, flags, targets, and optional mounts.
Press Tab/Shift+Tab to change sections, arrows or j/k to move, Space to toggle, Enter to
choose, and r to run the visible plan. Native Portage ask prompts remain in control.

![Native daily update wizard](docs/static/images/g2-lazy-daily.png)

Search locally installed repository metadata for packages (name, complete atom, or description).
Partial category matches have lower priority than package-name matches; exact categories are
supported. The screenshots show real TUI output using synthetic Portage metadata.
Inspect package USE flags with Gentoolkit and manage only G2's dedicated package.use
file if supported; return to the merge plan separately. Eselect uses the installed
module's help and numbered choices to guide native list/show/read/set commands.

![Native package search](docs/static/images/g2-lazy-packages.png)

The existing world-file editor uses the same ranked package search in its display,
but saving still preserves original line order. The extra native screenshots in
the [Portage guide](docs/content/portage-config.md#guided-daily-maintenance) show
USE inspection, eselect choices and the world editor.

![Native world editor with ranked filter](docs/static/images/g2-world-ranked.png)

See [the manual](doc/g2.1.md#lazy) and [Portage configuration](docs/content/portage-config.md#guided-daily-maintenance).

### `maintenance`

Run `g2 maintenance` in a Linux terminal as your normal user to pick a Portage workflow without memorising a long command line. Use j/k or arrows to browse, Tab to jump categories, `/` to filter, and Enter to review the exact command. In the review, `p` runs an available non-merging preview, `r` runs the selected command, and Esc returns. The initial menu runs nothing.

The Daily group includes ordinary sync, selected repository sync, explicit all-repository sync, and world plans/updates and read-only world integrity checking. Packages includes install/update, one-shot and Portage one-shot. Maintenance includes depclean plans versus actual removal, preserved-library rebuild and resume. Eselect includes news and module commands. Actual merge/removal commands still ask through Portage; the original terminal handles prompts and Ctrl-C, and output stays in its scrollback. Optionally select configured, unmounted `/boot` and `/efi` in a world-update review; they are never automatically unmounted. Notifications report the actual command exit status.

See [Portage configuration and maintenance](docs/content/portage-config.md#run-maintenance-workflows) and the [manual](doc/g2.1.md#maintenance). `g2 world tui` remains the separate world-file editor.

### `manifest`

The `manifest` command group handles operations related to Manifest files.

**Usage:**

```bash
g2 manifest <subcommand> [flags]
```

**Subcommands:**

#### `upsert-from-url`

Updates or inserts a `Manifest` entry for a file downloaded from a URL. This command streams the file, calculates the specified checksums, and updates the `Manifest` file in the specified directory (or specific file path).

**Usage:**

```bash
g2 manifest [flags] upsert-from-url <url> <filename> <manifestFileOrDir>
```

**Arguments:**

* `<url>`: The HTTP/HTTPS URL of the file to download.
* `<filename>`: The filename to record in the `Manifest` (typically the distfile name).
* `<manifestFileOrDir>`: The path to the `Manifest` file or the directory containing it (e.g., the ebuild directory).

**Flags:**

* `-blake2b` (default: `true`): Calculate BLAKE2B checksum.
* `-blake2s` (default: `false`): Calculate BLAKE2S checksum.
* `-md5` (default: `false`): Calculate MD5 checksum.
* `-rmd160` (default: `false`): Calculate RMD160 checksum.
* `-sha1` (default: `false`): Calculate SHA1 checksum.
* `-sha256` (default: `false`): Calculate SHA256 checksum.
* `-sha3_256` (default: `false`): Calculate SHA3-256 checksum.
* `-sha3_512` (default: `false`): Calculate SHA3-512 checksum.
* `-sha512` (default: `true`): Calculate SHA512 checksum.

**Example:**

To download a package, calculate SHA256 in addition to defaults, and update the Manifest in the current directory:
```bash
g2 manifest -sha256=true upsert-from-url https://example.com/software-1.0.tar.gz software-1.0.tar.gz .
```

#### `verify`

Verifies one or more `Manifest` files against the local `.ebuild` files.

*   `--check <entries|content>` (default: `entries`):
    *   `entries`: Parses ebuilds, checks required `DIST` coverage, and validates Manifest entry syntax, hash formats, required hashes, and conflicts without downloading already-present entries.
    *   `content`: Downloads referenced `DIST` files for the targeted package(s) and verifies size and hashes against the Manifest.
*   `--fix`: Fetches/checksums missing `DIST` entries in `entries` mode (or updates mismatched records in `content` mode) and writes atomically only after validation succeeds.
*   `--clean`: Removes obsolete `DIST`/`EBUILD` entries when source resolution is complete and authoritative.
*   `--format <text|json>` (default: `text`): Output format.

Uncertain/incomplete source resolution causes mutating reconciliation (`--fix` / `--clean`) to abort without rewriting the `Manifest`. Missing entries, structural errors, conflicting records, and content mismatches exit non-zero.

**Usage:**

```bash
g2 manifest verify [--check entries|content] [--fix] [--clean] [--format text|json] [location...]
```

#### `clean`

Cleans up unused entries from the `Manifest` file, safely skipping directories containing any ebuild with incomplete or external sources (e.g., eclasses).

**Usage:**

```bash
g2 manifest clean [--repo dir]
```

### `metadata`

Commands relating to modifying `metadata.xml` files.

**Usage:**

```bash
g2 metadata [flags] [metadata.xml_file]
```

**Flags:**

* `-force`: Force overwrite if type mismatches or other errors
* `-l, -longdescription <string>`: Set long description
* `-m, -maintainer, -maintainer-add <email[:name[:type]]>`: Add/Update maintainer
* `-maintainer-remove <email>`: Remove maintainer
* `-u, -upstream-id, -upstream-add <type:id>`: Add upstream remote ID
* `-upstream-remove <type:id>`: Remove upstream remote ID
* `-use, -use-add <name:description>`: Add/Update USE flag
* `-use-remove <name>`: Remove USE flag

**Example Usage:**

Add a maintainer to `metadata.xml`:
```bash
g2 metadata -maintainer-add "dev@example.com:Developer Name:person" metadata.xml
```

Add a USE flag description:
```bash
g2 metadata -use-add "custom-flag:Enables a custom feature" metadata.xml
```

### `ebuild`

Tools for working with `.ebuild` files.

**Usage:**

```bash
g2 ebuild <subcommand>
```

**Subcommands:**

* `init <template_name>`: Initialize an ebuild from a template.
* `templates`: Manage ebuild templates.
* `sh-parse-to-json <ebuild_file>`: Parse an ebuild using the shell parser and output JSON.
* `as-json <ebuild_file>`: Parse an ebuild using the native parser and output JSON.
* `explain <ebuild_file>`: Output a human-readable summary of an ebuild.
* `check <ebuild_file>`: A lightweight structural validator for ebuild files (alias: lint).
* `deps <ebuild_file>`: Extract and format dependency fields.
* `query <ebuild_file> --key <key> [--format lines]`: Query specific fields from a parsed ebuild.
* `delete [--repo dir] <ebuild_file | atom>...`: Remove a recipe or exact matching package version; defaults to the current repository, fails on an unmatched target. Use a precise version and inspect the diff. An unversioned atom can remove all versions.
* `check-exists <ebuildDir> <version>`: Determine if any revision of a given version exists, returning exit code 0 if found and 1 if not.
* `next-revision [--inspect <new_ebuild_file>] <ebuildDir> <version>`: Generate the next revision name and optionally inspect contents for changes (preserving Bash heredocs and quoted strings).
* `upsert --dir <ebuildDir> --package <pkgName> [--version <version>] [--ignore-comments] [--overwrite] [--overwrite-if-invalid] [new_version|bump_type] [filename|-]`: Safely create, reuse, bump, repair, or overwrite an ebuild revision.
* `deduplicate [--dry-run] [--format text|json] [--mode ci|strict] [--master-repo name=path,...] [--repos-conf path] [--use-portage] [targets...]`: Safely deduplicate superseded ebuilds, obsolete Manifest entries, and stale cache entries, deferring packages with uncertain retained sources without deleting files.
* `install [--from <source>] [--from-ref <ref>] [--from-token-env <name>] [--from-token-user <user>] [--to <destination>] [--repo <dir>] [--file <source[=AUX-path]>] [--include-live] [--mode apply|commit|push|pr] [--git-backend go-git|git] [--message <text>] [--to-remote <remote>] [--to-base <branch>] [--to-expected-base <sha>] [--to-branch <new-review-branch>] [--to-provider github|gitlab] [--to-token-env <name>] [--to-token-user <user>] [--atom <cat/pkg>] [--category <cat>] [--manifest <path>] [--metadata <path>] [--verify-content none|new|all] [--overwrite] [--overwrite-if-invalid] [--cache-mode ci|strict|none] [--resolve-eclasses] [--master-repo name=path,...] [--repos-conf path] [--no-repo-discovery] [--use-portage] [--dry-run] [--format text|json] [ebuild_file | - <ebuild_filename> | package_atom]`: Transactionally validate, select a safe revision, reconcile package `Manifest`, update optional package `metadata.xml`, and update package-scoped `md5-cache`.

#### `ebuild install` sources, destinations and compatibility

Choose a source ebuild file, stdin, a package directory, or an overlay (local or Git snapshot). A destination may be a
directory or configured repository (default: current directory; legacy `--repo`
also works). Use `file:./foo-1.ebuild`, `dir:./overlay`, or
`repo:repo-name` to disambiguate a name that matches both a directory and a
configured repository. The `--repos-conf` flag selects a Portage repository
configuration; otherwise the local configuration is consulted unless
`--no-repo-discovery` is set.

```bash
g2 ebuild install --from ./example-1.2.ebuild --to repo:local-overlay --atom app-misc/example --file example.conf
g2 ebuild install --from ./other-overlay/app-misc/example --to repo:local-overlay
g2 ebuild install --from ./other-overlay/app-misc/example --to repo:local-overlay '=app-misc/example-1.2'
g2 ebuild install --from dir:./other-overlay --to dir:./local-overlay '=app-misc/example-1.2'
g2 ebuild install --from repo:gentoo --to ./local-overlay --dry-run app-misc/example
g2 ebuild install --from git:https://example.org/overlay.git --from-ref refs/tags/v1 --to ./local-overlay app-misc/example
```

For a source ebuild explicitly located in a directory (including `./`), its
parent is searched for regular sibling `Manifest` and `metadata.xml` files.
Explicit `--manifest` and `--metadata` take precedence; a missing implicit
sidecar is fine. Stdin and a bare filename do not discover siblings.
`--file path[=relative/path]` adds a regular file under the destination package's
`files/` directory, defaulting to its basename; it can be repeated.
A repository source requires one positional package atom. A directory containing
ebuilds is a package directory: its category and package name are inferred from
the path, and an optional positional atom selects a version of that same package.
Both select the highest matching version, excluding live PV=9999 unless explicitly requested with an
exact atom or `--include-live`. Its package-local `files/` tree is transferred
with relative paths preserved; conflicting AUX files fail before mutation.
Version constraints, not slots, USE requirements or repo qualifiers, are accepted.
For an explicit Git source, HTTPS and SSH URLs (or `git:./local-repository.git`)
are cloned read-only into a private temporary checkout. `--from-ref` selects
an exact commit SHA, branch or tag; use `refs/heads/name` or `refs/tags/name`
when those names coincide. The default is the advertised remote HEAD.
The selected commit is reported and the temporary checkout is removed.
HTTPS URLs must not contain credentials. Explicit `--from-token-env VARIABLE` reads a token already provided in your environment. For hosts other than github.com or gitlab.com, also pass `--from-token-user USER`.
Use `--from git-cli:https://example.org/overlay.git` (or
`git-cli:./local-repository.git`) to explicitly use native Git for the source
snapshot. This requires Git on PATH and uses the caller's Git configuration,
credential helpers and SSH agent; the token flags above are for Go Git only.
Selecting the backend never falls back to the other backend. Go Git's local file transport may itself require native Git. Source selection does not
change the destination backend. Native remote publication requires explicit
`--to git-cli:...` for push or hosted review. For an existing local
checkout choose a directory and `--mode commit --git-backend git`.
All flag arguments precede the positional ebuild filename or atom.
Local apply is the default and has no destination Git effects. Explicit
`--mode commit` commits only the successfully installed package files into an
existing local checkout; `--mode push` also pushes the exact resulting commit
to the configured `--to-remote` (default origin) and its advertised default
branch, or `--to-base`. Push requires the current local HEAD to equal the
remote destination base; `--to-expected-base SHA` additionally checks an exact
expected local commit. A dirty index or package working tree prevents writes.
Unrelated unstaged changes are preserved. No-op installs never commit or push.
A failed push leaves the local commit available for inspection; no force,
reset or automatic rollback is performed. The default backend is built-in Go
Git; `--git-backend git` expressly enables system Git for commit mode (e.g.
signed commits). The guarded push implementation uses Go Git's expected-remote-ref
check and normal fast-forward validation. Explicit native remote publication
uses the equivalent exact-ref lease described below.

A Git URL destination supports explicit `--mode push` or hosted review, not local apply or commit:

```bash
g2 ebuild install --from ./example-1.2.ebuild --to git:ssh://git@example.org/overlay.git --mode push --atom app-misc/example
```

The destination checkout is temporary; no existing local Git checkout is
changed. The default branch is discovered, or use `--to-base`; an SSH agent
or existing Go Git authentication is required for a private remote. Configure
a Git commit identity before using this mode. After a rejected push, G2 can
re-plan at most twice on a strictly advancing destination branch if the package
and its cache did not change. An explicit `--to-expected-base` forbids retry.
Overlapping changes or a rewritten history stop the operation. Dry run does
not push. A failed remote-destination install discards only its own temporary
checkout; local checkout push mode still retains its own commit.

For native Git transport and commit identity/signing (rather than the default
Go Git destination), explicitly select the remote endpoint:

```bash
g2 ebuild install --from ./example-1.2.ebuild --to git-cli:ssh://git@example.org/overlay.git --mode push --atom app-misc/example
```

This invokes the system Git CLI with configured credentials and signing.
No source backend change is implied. Native direct push uses configured
credential helpers and SSH instead of destination token flags. A native temporary clone
does not run checkout/commit/push hooks. G2 proves the new commit has exactly
one parent, the verified base, and contains only the planned paths and bytes.
Then it uses `--force-with-lease=<full-ref>:<verified-base-SHA>` solely as an
atomic comparison. It never allows a non-fast-forward, a deleted branch to be
recreated, a rewind to be silently accepted, or a different branch to be
updated. Dry runs and no-op installs never push. Retry and overlap protection
are the same as for Go Git. In hosted review mode the same guard is used
for a new review branch, not the primary branch.

For a GitHub or GitLab HTTPS destination, `--mode pr` opens a pull/merge request
instead of pushing to the primary branch. With an appropriate explicitly named
token this is the default for a supported remote destination, including
`git-cli:`; other Git hosts require explicit `--mode push`.

```bash
g2 ebuild install --from ./other-overlay --to https://github.com/example/overlay.git --to-token-env GH_TOKEN --mode pr --dry-run app-misc/example
g2 ebuild install --from git:https://example.org/source.git --from-ref stable --from-token-env SOURCE_TOKEN --from-token-user oauth2 --to https://gitlab.example.org/team/overlay.git --to-provider gitlab --to-token-env DEST_TOKEN --mode pr '=app-misc/example-1.2'
g2 ebuild install --from ./other-overlay --to git-cli:https://github.com/example/overlay.git --to-token-env GH_TOKEN --mode pr --dry-run app-misc/example
```

Review creation uses the destination's actual primary branch unless overridden
with `--to-base`. G2 creates a new branch at the verified base (a unique name by
default; use `--to-branch` to choose an absent ref), pushes only the verified
package commit without rewriting history, rechecks both the primary and review
refs together, and opens a review.
The primary branch is not modified or merged. If the branch was created but a
later step fails, G2 reports the partial publication rather than deleting the
branch. Explicit `--to-token-env VARIABLE` names an existing environment
credential for the Git/API operations with Go Git. For a `git-cli:` review
destination, this token authorizes only the provider API; configure the native
Git credential helper or SSH agent and commit identity/signing independently.
G2 does not inject the token into Git credentials, URLs or arguments.
`--to-token-user` is a Go Git option and is rejected for native Git. A custom host needs
`--to-provider gitlab` for review or `--to-token-user USER` for generic direct
HTTPS push. Credentials must authorize Git and review operations on the chosen
repository. They are not embedded in URLs. Choose a canonical HTTPS URL for
authenticated operations: credential-bearing Go Git and review API requests
refuse redirects. Native hosted review accepts only a canonical HTTPS repository
URL and the same effective Git repository (a rewrite to SSH for that repository
is permitted); native HTTPS transport is configured to reject redirects. Native
review pushes use an exact lease on the API-created branch and verify both refs
before and after pushing. The primary ref is not updated by that push. Git and
the hosting API do not offer a joint atomic transaction for the two refs and
review creation; a detected concurrent change stops the review instead of
retrying or deleting the branch. No credentials are requested interactively.
GitHub review currently supports github.com; GitLab supports gitlab.com and an
explicit self-hosted HTTPS URL at the domain root. Review mode is for a remote
URL destination; local checkout publication still supports commit or push.
A dry-run or unchanged installation does not create branches or reviews.
Review API writes are not retried automatically.

* `g2 ebuild install` is now **package-scoped by default**: it validates the candidate ebuild, `--manifest`, and `--metadata` in memory before touching destination files, propagates Manifest/validation errors strictly, leaves unrelated repository news validation to `g2 lint repo`, and no longer runs repository-wide `use discover`, `pkg_desc_index`, or whole-repo `cache generate` implicitly.
* Existing callers that previously relied on whole-repo side effects should run `g2 use discover --repo <repo>`, `g2 pkg-desc-index generate --repo <repo>`, and `g2 cache generate --repo <repo>` explicitly after package installation.
* `--verify-content=none` (default) trusts valid existing Manifest entries and `--manifest <path>` facts with zero remote verification requests, while still enforcing structural Manifest validation and static ebuild validation.
* Portage evaluation is opt-in via `--use-portage`. On mid-apply write failures, `g2` stops immediately, exits non-zero, and reports completed/failed/pending mutations without automatic rollback (use `git status` / `git checkout` / `git clean` to recover).

**Example Usage:**

Query a specific field from an ebuild:
```bash
g2 ebuild query my-package-1.0.ebuild --key SRC_URI --format lines
```

Parse an ebuild natively into JSON format:
```bash
g2 ebuild as-json my-package-1.0.ebuild
```

Initialize a new ebuild from the generic template:
```bash
g2 ebuild init generic my-new-package-1.0.ebuild
```

### `overlay site generate`

Generates a static site for a single overlay.

**Usage:**

```bash
g2 overlay site generate [-out <dir>] [-clear] [<location>]
```

**Arguments:**

* `<location>`: Path to the overlay directory, or a Git URL (defaults to `.`).

**Flags:**

* `-out`: Output directory for the generated site (default: `site_out`).
* `-clear`: Clear output directory before generation.
* `-fast-git-modtime`: Use fast (O(1)) but potentially less reliable go-git file log lookup.
* `-recent-duration`: Duration to consider an update 'recent' (e.g., 3mo, 14d, 72h) (default "3mo").

When the overlay contains news items, the generated news dashboard includes RSS 2.0 and Atom feeds at `news/index.rss` and `news/index.atom`. Aggregated sites also provide combined feeds there, while each repository has its own feeds under `repos/<repository>/news/`.

**Example:**

```bash
g2 overlay site generate -out my_site_dir .
```

### `overlay ebuild`

Tools to modify the overlay with ebuilds.

**Usage:**

```bash
g2 overlay ebuild <subcommand>
```

**Subcommands:**

* `move [--date YYYY-MM-DD] <from> <to>`: Record a package move in profiles/updates.
* `slotmove [--date YYYY-MM-DD] <package> <from> <to>`: Record a slot move in profiles/updates.
* `install [-category <string>] <ebuild.ebuild> [overlay_path] [-- <files...>]`: Legacy spelling for the transactional `g2 ebuild install` command (with optional category and AUX files). No implicit repository-wide regeneration.

**Example:**

Install a package into a specific category with some files:
```bash
g2 overlay ebuild install -category sys-apps my-app-1.0.ebuild . -- app.conf app.service
```

### `overlays site generate`

Generates an aggregated static site for multiple remote repositories from a `repositories.xml` file.

**Usage:**

```bash
g2 overlays site generate [-out <dir>] [-clear] <repositoriesFile>
```

**Arguments:**

* `<repositoriesFile>`: Path or URL to a Gentoo `repositories.xml` file, or `-` for stdin.

### `site serve`

Serves the generated static site locally for previewing.

**Usage:**

```bash
g2 site serve [-port <int>] [path_to_overlay]
```

**Example:**

```bash
g2 site serve -port 8080 .
```

### `lint`

Checks the repository for errors such as ebuild `IUSE` variables missing in `metadata.xml`, missing `md5-cache` files, orphaned `Manifest` entries, and invalid repository layout.

**Usage:**

```bash
g2 lint [flags] [<location>] [<target_package>...]
```

**Subcommands:**

* `g2 lint list`: Lists all available lint rules.
* `g2 lint repo [flags] [<location>]`: Lints an entire repository.
* `g2 lint package [flags] [<location>] <target_package>...`: Lints specific packages or categories.
* `g2 lint query [flags] [<location>] <query>`: Lints packages matching a query (e.g. `'>=app-misc/foo-v3::guru'`).

**Flags:**

* `-enable-layout-lint`: Enable repository layout linting (checks for stray files, unlisted categories, honoring `.g2ignore`).
* `-allow-github-api`: Allow fetching upstream Gentoo categories via GitHub API for layout linting.
* `-upstream-repo-path <path>`: Path to upstream repository on disk for layout linting (overrides GitHub API).
* `-format <string>`: Output format: `text`, `json`, or `github-actions` (default `text`).
* `-severity <string>`: Only show warnings of this severity (`error`, `warning`, `notice`, `info`).
* `-fail-severity <string>`: Fail on this severity and worse (`error`, `warning`, `notice`, `info`, default `warning`).
* `-only-source <string>`: Only show warnings from this source (`g2`, `pkgcheck`).
* `-only-tag <string>`: Only show warnings with this tag.
* `-disable-rule <string>`: Comma-separated list of rule IDs to ignore (case-insensitive).
* `-ignore-tag <string>`: Comma-separated list of tags to ignore.

**Example:**

```bash
g2 lint /var/db/repos/my-overlay
g2 lint --enable-layout-lint .
g2 lint package . app-misc/foo
g2 lint query '>=app-misc/foo-1.0'
```

### `use`

Manage and discover USE flags, `use.desc`, and `use.local.desc`.

**Usage:**

```bash
g2 use <subcommand>
```

**Subcommands:**

* `discover [--repo dir]`: Discover USE flags from ebuilds and `metadata.xml` to regenerate `use.desc`, `use.local.desc`, and `metadata.xml`.
* `desc-add --flag name --desc description`: Add a USE flag description to `use.desc`.
* `desc-remove --flag name`: Remove a USE flag description from `use.desc`.
* `desc-edit --flag name --desc description`: Edit a USE flag description in `use.desc`.
* `desc-list`: List all USE flag descriptions from `use.desc`.
* `local-desc-add --pkg atom --flag name --desc description`: Add a USE local flag description to `use.local.desc`.
* `local-desc-remove --pkg atom --flag name`: Remove a USE local flag description from `use.local.desc`.
* `local-desc-edit --pkg atom --flag name --desc description`: Edit a USE local flag description in `use.local.desc`.
* `local-desc-list`: List all USE local flag descriptions from `use.local.desc`.
* `expand-desc-add` / `expand-desc-edit` / `expand-desc-remove` / `expand-desc-list`: Manage USE_EXPAND description files. See [the manual](doc/g2.1.md#use) for required file, flag and description options.

**Example Usage:**

Discover and populate USE flags automatically:
```bash
g2 use discover --repo .
```

List all local USE descriptions:
```bash
g2 use local-desc-list
```

### `cache`

Manage `md5-dict` cache files.

**Usage:**

```bash
g2 cache <subcommand>
```

**Subcommands:**

* `verify`: Verify complete supported `metadata/md5-cache` entries.
* `generate [target-packages...]`: Generate complete supported cache entries. Optionally specify package atoms to only generate cache for them.
* `set-method <method>`: Set the cache method in `layout.conf`.
* `list-methods`: List available cache methods.
* `clean [--repo dir]`: Clean up unused cache entries.
* `reconcile`: Generate, conservatively clean, then verify cache entries.

`generate`, `verify`, and `reconcile` accept `--mode=ci` (the default) or
`--mode=strict`, `--repo=PATH`, `--master-repo=name=PATH[,name=PATH]`, and
`--repos-conf=PATH`, and `--discover-masters`. Without discovery, CI mode uses only the repository and master repositories
supplied through those options. A required eclass that could only be in an
unavailable declared master is reported as a skipped check by verification;
ordinary repository read, parse, and eclass-read failures are errors. Supply
all declared masters to make CI verification complete. Strict mode resolves
declared masters through the supplied `repos.conf` (or the system Portage
configuration) and fails if required context cannot be established.

For CI checkouts, use `g2 cache generate --discover-masters --skip-on-unavailable-metadata category/package`.
Discovery resolves declared masters from explicit options, G2_MASTER_REPOS,
PORTAGE_REPOS_CONF, system Portage configuration and local repository roots.
It checks repository identities, never downloads repositories, and never changes
profiles or layout.conf. See the manual for the precise search order.

Cache entries contain supported parsed metadata, the ebuild MD5, and the
transitive `_eclasses_` closure resolved through the repository stack. A
successful verification has checked every required entry. “Completed with
explicitly skipped checks” means CI could not establish the named master
context; it is not full verification. The parser does not execute ebuilds, so
metadata it cannot reliably derive is treated as an error rather than silently
accepted as canonical. In particular, eclasses which contribute cache variables
or contain unresolved cache-variable expressions require Portage evaluation.
When authoritative `INHERITED` evaluation is available, it drives local
repository/master eclass hashing without static semantic interpretation.

Dynamic evaluation is achieved by invoking `portageq metadata / ebuild <category/package-pvr::repo-name> <keys...>`,
which requires the repository to be properly qualified and an active Portage profile
to be configured on the host. In CI mode, missing evaluation context yields an
explicit skipped/unverified behavior, while in strict mode it causes a failure.
Actual evaluation, configuration, or repository failures result in errors across
both modes.

IDEPEND is fully supported.

## Optional real-Gentoo acceptance procedure

A manual validation procedure is supported for executing on an authentic Gentoo host:

1.  Ensure the target repository is registered in Portage under its declared `repo-name`, with masters available.
2.  Select an active profile.
3.  Choose a representative dynamic ebuild, e.g. using `llvm_gen_dep`.
4.  Optionally run `portageq metadata / ebuild <category/package-pvr::repo-name> BDEPEND IDEPEND INHERITED ...` and confirm materialized values natively.
5.  Execute `g2 cache generate --mode=strict` for the specific repository/package context.
6.  Run `g2 lint`.
7.  Run strict cache verification against the same context (`g2 cache verify --mode=strict`).
8.  Re-run generation/verification unchanged to verify idempotency.

**Pass Criteria:**
*   No raw `$(...)` survives within canonical dependency metadata.
*   Dynamic `BDEPEND`/`IDEPEND` values are appropriately materialized.
*   Authoritative `INHERITED` yields the correct eclass hashes.
*   Lint successfully accepts the generated cache.
*   Verify accurately reports the generated entry as matching.
*   Repeated execution performs no cache mutations.

## Limitations and Future Scope (Issue #564)

The initial phase of Portage-backed cache evaluation currently implements the isolated
generation boundaries. The following features remain scoped for future implementation:

*   **Active-profile applicability**, including broader master/eclass precedence and transitive inheritance coverage.
*   **Full metadata drift and reconcile coverage**.
*   **Automation of the optional real-Gentoo acceptance procedure** (if acceptance automation replaces the manual process).
*   **Propagation across all CLI boundaries**: Integrating the evaluation boundary beyond
    only the initial cache metadata layer (see #557).
*   **`INHERIT` canonical serialization**: Depending on design, `INHERIT` serialization
    behavior (currently intentionally ignored in serialization output) might require adjustments.

**Example:**

Generate the ebuild cache for the current overlay:
`g2 cache generate` parses and statically evaluates repository ebuilds into `md5-dict` entries. The process fails-closed for correctness: literal list multiline metadata is safely normalized to space-separated values. Unsupported multiline scalar metadata (e.g. multi-line `DESCRIPTION`) or dynamic ebuild execution (like unresolved shell or eclass function outputs) requires an active Portage (`portageq`) environment. In CI mode, unavailable authoritative evaluation leaves the entire package cache unchanged. Generation reports the unavailable evaluation and exits nonzero by default. Strict mode fails if required evaluation context is missing.

```bash
g2 cache generate
```

```bash
g2 cache reconcile
```

Generate the ebuild cache for specific packages:
```bash
g2 cache generate app-admin/sudoers-emerge app-test/app
```

To preserve a single package cache when authoritative evaluation is unavailable without failing a CI job:

```bash
g2 cache generate --skip-on-unavailable-metadata app-admin/sudoers-emerge
```

Other failures remain errors. Preserving the cache does not certify that its entries are current or complete.

To separately remove cache entries for ebuilds that no longer exist, preview then apply an explicit package-scoped cleanup:

```bash
g2 cache clean --repo . --dry-run app-admin/sudoers-emerge
g2 cache clean --repo . app-admin/sudoers-emerge
```

Scoped clean does not evaluate ebuild metadata or require masters. It retains existing recipes' caches and ambiguous, symlinked or sibling entries, and only deletes positively identified regular orphan files in `metadata/md5-cache`. Add `--include-legacy` to inspect/delete corresponding orphans in `metadata/md5-dict` too; flags precede the exact package. Run on a quiescent checkout; incomplete inventory or removal errors return nonzero. The historical unscoped `g2 cache clean` is still a deliberate whole-repository clean, not a substitute for the scoped command.

For CI verification of an already-skipped entry, `g2 cache verify` can compare
a known eclass checksum against a small embedded catalogue of native-tested
upstream checksums when the missing master is not available locally. Reports identify
the snapshot revision; a match is advisory, not verification of current
metadata or a substitute for sources in strict mode or cache generation.
Use `g2 cache snapshots` to list source revisions, checksums and the native
Portage version used by release CI. Release builds fetch pinned source files
for native evaluation and embed only checksums and provenance, not code.
Ordinary source builds have no embedded snapshots.

### `pkg-desc-index`

Tools relating to generating and verifying `pkg_desc_index`.

**Usage:**

```bash
g2 pkg-desc-index <subcommand> [--repo dir]
```

**Subcommands:**

* `generate [location]`: Generate `pkg_desc_index` file from the repository.
* `verify [location]`: Verify existing `pkg_desc_index` file matches the repository.

**Example:**

Generate the package description index for the current overlay:
```bash
g2 pkg-desc-index generate --repo .
```

### `package`

Commands relating to packages and search indexing.

**Usage:**

```bash
g2 package <subcommand>
```

**Subcommands:**

* `search`: Search packages.
* `index-overlay`: Index a single overlay.
* `index-repositories`: Index multiple repositories from an xml file.
* `index`: Index local repositories.
* `update`: Update the local index from a remote zip file.
* `deprecated`: Commands relating to deprecated packages.
* `masked`: Commands relating to masked packages within a repository.

## Masks Command
The `g2 masks` command provides tools for inspecting and modifying user-level and repository-level package mask configuration (`/etc/portage/package.mask` and `package.unmask`).

* `g2 masks list [<filter>]`: List all currently masked and unmasked packages across user config files and repository `profiles/package.mask` entries. An optional filter (like `::guru` or `sci-libs/onnxruntime`) can be provided.
* `g2 masks audit [--config-root <path>] [--repos-conf <path>] [--profile <path>] [--repository <name=path>] [--format text|json]`: Audit active user `package.unmask` entries without modifying configuration or executing ebuilds.
* `g2 masks mask <package>`: Add a package to the user's `package.mask` configuration. If `package.mask` is a directory, it creates or appends to a `g2.conf` file inside it. (e.g. `g2 masks mask sci-libs/onnxruntime::guru`)
* `g2 masks unmask <package>`: Add a package to the user's `package.unmask` configuration. If `package.unmask` is a directory, it creates or appends to a `g2.conf` file inside it. (e.g. `g2 masks unmask sci-libs/onnxruntime::guru`)
* `g2 masks reset <package>`: Remove all mentions of a package from the user's `package.mask` and `package.unmask` configurations, sweeping through configuration directories as well.

The audit reports `required`, `non-matching`, `no-change`, `duplicate/shadowed`, or `indeterminate` for each entry, including its source file and line, matching version count, and an explanation. Required entries show versions that would become masked and the mask's source. JSON output includes entries, summary counts, and warnings; progress messages go to stderr.

```bash
g2 masks audit
g2 masks audit --config-root /path/to/portage --profile /path/to/repo/profiles/selected --format json
g2 masks audit --config-root /path/to/portage --profile /path/to/profile --repository overlay=/path/to/overlay
```

By default, the audit reads `repos.conf` and `make.profile` under `--config-root`. Repeat `--repository name=path` to replace repository discovery, including every required master. Input directories are traversed in lexical order; dotfiles and filenames ending in `~` or `.bak` are ignored.

Classification is based on available ebuild versions, repository masks (including a single declared master), the active profile's parent cascade, and user mask/unmask rules. Exact negative rules and `-*` resets are supported. Repositories must declare their `masters` policy in `metadata/layout.conf`; use `masters =` for an independent repository. Portage profile extensions require an explicit `portage-1` profile format.

Unsupported atoms (including package-name globs and USE constraints), complex multiple-master/shared-profile inheritance, unavailable profiles, and unknown slot metadata produce `indeterminate` diagnostics. Slot metadata is used only when it can be established from literal, unconditional ebuild assignments without inheritance or shell execution. Keyword acceptance, licenses, and installed packages are outside this audit.

Each entry is evaluated independently. **Do not remove all duplicate/shadowed entries together:** two rules may cover each other. Re-audit after each removal. The command offers no apply/remove option.

### `pipeline`

Evaluate declarative data extraction pipeline expressions to safely fetch, parse, and filter URLs, HTML, JSON, and XML using a lightweight, deterministic operator chain. This provides a clean, auditable alternative to embedded scripting runtimes for automated workflow builders (such as `arrans_overlay_workflow_builder`) without requiring base64 encoding or eval workarounds.

**Usage:**

```bash
g2 pipeline [flags] <pipeline_string>
```

**Flags:**

* `-s <KEY>=<VALUE>`: Apply a variable substitution for `${KEY}` in the pipeline string. Can be specified multiple times. Missing required variables will cause a hard failure with non-zero exit code.

**Supported Operators:**

* `get(url)`: Fetches an HTTP/HTTPS URL with User-Agent `g2/pipeline`.
* `json(path)`: Parses JSON string input and navigates dot-separated paths (e.g. `releases.0.tag`).
* `xml`: Parses XML string input for subsequent XPath queries.
* `rss`: Parses RSS XML feeds and emits `<item>` entries as a list.
* `atom`: Parses Atom XML feeds and emits `<entry>` entries as a list.
* `xpath(query)`: Executes an XPath query against parsed XML documents.
* `regex(pattern)`: Evaluates a regular expression against scalar or list elements. Extracts first capture group if defined, otherwise full match.
* `trim`: Strips leading and trailing whitespace from scalar strings (leaves list inputs unchanged).
* `html_links`: Extracts and resolves all `<a href>` URLs from HTML content relative to the fetched URL.
* `replace('old', 'new')`: Replaces substrings in scalar strings (leaves list inputs unchanged). Both arguments must be fully quoted strings (single or double quotes with support for escaped quotes, escaped backslashes, and commas within strings).
* `url.basename`: Extracts the filename or path basename from a scalar URL string (leaves list inputs unchanged).
* `link`: Extracts the link URL from an RSS or Atom XML item.
* `first`: Selects the first item from a list.
* `last`: Selects the last item from a list.
* `single`, `exactly_one`: Enforces strict cardinality that the stage yields exactly one item.

**Stdout and Cardinality Semantics:**

* **Zero results without strict cardinality**: Exits cleanly with status 0 and produces no stdout.
* **Single scalar result**: Emitted to stdout followed by a newline.
* **Multiple results**: Emitted to stdout with each result on its own line (newline-separated).
* **Strict cardinality (`single` / `exactly_one`)**:
  * If zero items are produced, exits non-zero with an actionable error on stderr.
  * If multiple ambiguous items are produced, exits non-zero with an actionable error on stderr.
  * An empty scalar string `""` represents zero cardinality under strict checks and exits non-zero.
  * Legitimate zero/falsy values such as JSON numeric `0`, boolean `false`, and string `"0"` or `"false"` are preserved and succeed as valid single results.
* **Readable security model**: Expressions are written directly as human-readable shell pipeline arguments without needing base64 wrappers, dynamic evaluation, or shell subshell escapes.

**Examples:**

Fetch a release download page, resolve HTML links relative to the URL, filter for linux deb packages, and ensure exactly one package is found:
```bash
g2 pipeline "get(https://example.com/downloads) | html_links | regex(.*linux[.]deb$) | exactly_one"
```

Extract the download URL filename basename:
```bash
g2 pipeline "get(https://example.com/downloads) | html_links | regex(.*linux[.]deb$) | exactly_one | url.basename"
```

Extract the latest tag from a JSON API using dot-notation:
```bash
g2 pipeline "get(https://api.example.com/repos/tool/releases) | json(0.tag_name) | trim | exactly_one"
```

Extract all release archive links from an Atom feed (line-separated output):
```bash
g2 pipeline "get(https://example.com/releases.atom) | atom | link | regex(v(.*)\\.tar\\.gz)"
```

Extract and normalize version strings using substitutions and strict replacement:
```bash
g2 pipeline -s TAG=v1.2.3 -s RELEASE_FILENAME=app-1.2.3.tar.gz \
    "get(https://example.com/releases/${TAG}/${RELEASE_FILENAME}) | regex(app-(.*)\\.tar\\.gz) | replace('+', '.') | exactly_one"
```

Execute XPath query against an XML document:
```bash
g2 pipeline "get(https://example.com/project.xml) | xml | xpath(//download/url) | first | trim"
```

### `eclass`

Commands relating to eclasses.

**Usage:**

```bash
g2 eclass <subcommand>
```

**Subcommands:**

* `list`: List available eclasses.
* `install`: Install an eclass from gentoo stable.
* `explain`: Human-readable summary output of an eclass.
* `remove`: Remove an eclass.

### `arch`

Commands relating to architectures.

**Usage:**

```bash
g2 arch <subcommand> [options]
```

**Subcommands:**

* `list-add`: Add or edit an architecture in arch.list.
* `list-remove`: Remove an architecture from arch.list.
* `list-ls`: List all architectures in arch.list.
* `desc-add`: Add or edit an architecture in arches.desc.
* `desc-remove`: Remove an architecture from arches.desc.
* `desc-ls`: List all architectures in arches.desc.

### `profile`

Commands relating to profiles.

**Usage:**

```bash
g2 profile <subcommand>
```

**Subcommands:**

* `list`: List profiles.
* `describe`: Describe a profile.


### `conf`

Commands relating to portage configuration.

**Usage:**

```bash
g2 conf all [--repo <path>] [--profile <profile_path>] [--make-conf <make.conf_path>] [--config-root <config_root_path>]
```
Outputs a complete overview of the system's Portage configuration, parsing variables from `make.conf` and the active profile's `make.defaults` cascade.

#### `conf overlay`

Manage repository-scoped local Portage policies (masks and unmasks) beneath `/etc/portage` (or `--config-root`).

* `g2 conf overlay list [--repos-conf <path>] [--config-root <path>]`: List configured, enabled repositories from `repos.conf`.
* `g2 conf overlay <repo> list [--config-root <path>] [--repos-conf <path>]`: List package masks and unmasks scoped to the selected repository across all Portage configuration files.
* `g2 conf overlay <repo> mask <atom> [--config-root <path>] [--repos-conf <path>]`: Add a repository-qualified mask to the local Portage configuration (`package.mask`).
* `g2 conf overlay <repo> unmask <atom> [--config-root <path>] [--repos-conf <path>]`: Add a repository-qualified unmask to the local Portage configuration (`package.unmask`).
* `g2 conf overlay <repo> mask-reset <atom> [--config-root <path>] [--repos-conf <path>]`: Remove a repository-scoped mask rule from local Portage configuration.
* `g2 conf overlay <repo> unmask-reset <atom> [--config-root <path>] [--repos-conf <path>]`: Remove a repository-scoped unmask rule from local Portage configuration.


## GitHub Action

You can use the [g2 GitHub Action](https://github.com/arran4/g2-action) to integrate `g2` into your CI/CD workflows. It automatically downloads and installs `g2` for use in your workflow steps.

`arran4/g2-action@v1` installs a published g2 release. Its `version` input accepts `latest` or an explicit release tag such as `v0.0.103`; merging a fix does not update the binary until a release containing it is published. To deploy a particular fix, select its release tag explicitly and check the action's `Found release tag` log entry.

### Example Usage

```yaml
name: Example workflow
on: [push]

jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - name: Install g2
        uses: arran4/g2-action@v1
        with:
          # Optional: specify a version. Defaults to 'latest'
          version: 'latest'

      - name: Use g2
        run: |
          g2 lint .

      - name: Use g2 Action
        uses: arran4/g2-action@v1.2
        with:
          # Optional: specify an action
          action: 'lint .'
          # Optional: skip installation if already installed
          mode: 'run'
```

### Search Features
`g2 site` features a fully integrated browser-side search accessible from the main dashboard.
Search indexes are emitted automatically to `search/data`.
Users can query package names, descriptions, use flags, and numerous field filters (`category`, `license`, `mask`, `version`, `depends`, etc.).
Advanced queries support boolean logic (AND, OR, NOT), grouping `()`, and sequence matching (`'sequence of words'`).
Gentoo version ordering is natively supported for range queries like `version:>1.2.3`.

**Flags:**

*   `-format <string>`: Output format: `text` or `json` (default `text`).
*   `-severity <string>`: Only show warnings of this severity (`Error`, `Warning`, `Notice`, `Info`).
*   `-fail-severity <string>`: Fail on this severity and worse (`Error`, `Warning`, `Notice`, `Info`, default `Warning`).
*   `-only-source <string>`: Only show warnings from this source (`g2`, `pkgcheck`).
*   `-only-tag <string>`: Only show warnings with this tag (e.g., `site-quality`, `metadata.xml`).

**Example JSON Output:**

```bash
g2 lint -format=json /var/db/repos/my-overlay
```
### `lint list`

Lists all available lint rules.

**Usage:**

```bash
g2 lint list
```

## Agent Skills

`g2` supports an agent-skill subcommand system to let users install, inspect, update, remove, and manage AI agent skills that teach coding agents (like Claude, Cursor, Copilot) how to use this CLI correctly.

### Installation Syntax

Skills can be installed from a local path:
```bash
g2 skill install ./skills/g2
```

### Scopes and Agents
By default, skills are installed into the `project` scope (the current working directory) under `.agents/skills`.

You can modify the scope and agent target using flags:
```bash
# Install to the global user home directory (~/.agents/skills/g2)
g2 skill install --scope user ./skills/g2

# Install specifically for a given agent tool (e.g. ~/.cursor/skills/g2)
g2 skill install --scope user ./skills/g2 --agent cursor
```

### Managing Skills
List installed skills:
```bash
g2 skill list --scope all
```

Inspect an installed skill's metadata:
```bash
g2 skill inspect g2
```

Update an installed skill (uses source checksums to detect manual modifications):
```bash
g2 skill update g2

# Overwrite local modifications
g2 skill update --force g2
```

Remove a skill:
```bash
g2 skill remove g2
```
