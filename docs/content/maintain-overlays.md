---
title: "Maintain an overlay"
description: "Safely introduce ebuild revisions, manage Manifest checksums, metadata.xml, USE flags and caches."
weight: 20
---

The [repository concepts guide](../repository-concepts/) explains the files and masters. For a reproducible, end-to-end example including an actual apply and revision, follow the [package lifecycle tutorial](../package-lifecycle/).

## Choose the smallest operation

An **overlay** is a repository of recipes and accompanying metadata, not a directory of installed binaries. Check the root of your working checkout first. For a new empty checkout, `g2 overlay init --overlay-name example-overlay` creates initial repository profile files and attempts to fetch `metadata/layout.conf`; inspect the resulting layout and masters before using it. Do not assume the network fetch succeeded.

### Inspect and choose a revision

From an existing repository root:

```sh
g2 ebuild explain app-misc/example/example-1.2.0.ebuild
g2 ebuild next-revision app-misc/example 1.2.0
```

Gentoo revisions (`-r1`, `-r2`) describe changes to packaging of the same upstream version. A new upstream release keeps its new version. `next-revision --inspect candidate.ebuild` can detect unchanged content; exit 1 with the existing revision in this case is intentional rather than proof an update failed.

### Install a prepared ebuild into the overlay

Use the modern package-scoped installer rather than coordinating a series of partial writes:

```sh
g2 ebuild install --to . --atom app-misc/example \
  --manifest /path/to/Manifest --metadata /path/to/metadata.xml \
  --from /path/to/example-1.2.0.ebuild --dry-run --format json
```

Here the paths and atom are placeholders for your prepared files. `--manifest` and `--metadata` are optional explicit overrides; a source path containing a directory (including `./`) discovers its regular sibling files if present. A bare filename or stdin does not. `--to` accepts a local directory or configured repository; `--repo` remains a compatibility alias. The default apply mode does not install the package on the host, commit Git changes, push a branch, or create a PR.

To import a package directory or an individual version from another local overlay:

```sh
g2 ebuild install --from ./other-overlay/app-misc/example --to . --dry-run
g2 ebuild install --from dir:./other-overlay --to . --dry-run '=app-misc/example-1.2.0'
```

A package directory infers the category and name; an overlay requires a positional atom. Both select the highest matching non-live version unless an exact live version or `--include-live` is requested. The optional atom for a package directory must constrain that same package. Add `--file source[=relative/path]` for an explicit AUX file under the target package's `files/` tree. Existing differing AUX files cause a preflight failure. Use typed `file:`, `dir:` or `repo:` when paths and configured repository names are ambiguous. Git repository URLs are also supported as sources. A raw HTTP ebuild URL is not a supported source.

An example dry-run report (selected fields from a synthetic package with no DIST files):

```json
{
  "status": "changed",
  "action": "create",
  "target_version": "1.2.0",
  "validation_status": "passed",
  "cache_status": "updated",
  "apply_report": { "dry_run": true, "dirty": false }
}
```

This describes a proposed change, not a write: the dry-run leaves the destination untouched.

The result reports revision selection, validation, Manifest and cache status, and deferrals. Review it, then repeat without `--dry-run` to apply. Normal installation verifies or reconciles package-level files before writes, preserves valid existing revisions, and performs no implicit repository-wide generation. `--overwrite` is an explicit same-path replacement policy; avoid it for ordinary releases.

With `--verify-content none` (default), existing valid DIST facts are trusted; missing required entries may still need fetching or fail. `new` verifies incoming content and `all` verifies the target package's retained content too. Keep network access and archive provenance deliberate.

If cache computation cannot be completed, CI mode preserves existing valid cache and reports the deferral. Use strict mode for work that requires authoritative cache data, and supply the masters or native environment it needs. If applying fails part way through, inspect the reported paths and Git diff: there is no automatic multi-file rollback.

### Read a pinned Git source

Use a Git repository URL or `git:./local-repository` to read an immutable
snapshot, without modifying your local checkout:

```sh
g2 ebuild install --from git:https://example.org/overlay.git --from-ref refs/tags/v1 --to . --dry-run app-misc/example
```

The default is the source's advertised HEAD; select a branch, tag or exact
commit SHA with `--from-ref`. Qualify a branch or tag with `refs/heads/` or
`refs/tags/` when names collide. The source commit is reported and the
temporary snapshot removed. Embedded credentials are rejected. For private HTTPS sources, explicitly name an existing token environment variable with `--from-token-env`; supply `--from-token-user` for a host other than github.com or gitlab.com.

For a source that needs your native Git credential helpers, SSH configuration
or agent, select `git-cli:` explicitly:

```sh
g2 ebuild install --from git-cli:https://example.org/overlay.git --from-ref refs/tags/v1 --to . --dry-run app-misc/example
```

Native Git must be installed; G2 never silently falls back to the other backend. Go Git's local file transport may itself require native Git.
Use the configured Git credentials rather than the source token flags.
`git-cli:./local-repository` also reads a private temporary clone, not the
working tree. The destination backend is unchanged; choose it separately.

### Opt in to a Git commit or push

If you want to commit the actual installation, use an existing Git checkout and
choose `--mode commit`. To also publish to its configured remote, choose
`--mode push`.

```sh
g2 ebuild install --from ./example-1.2.ebuild --to . --atom app-misc/example --mode commit --message 'Install example-1.2'
g2 ebuild install --from ./other-overlay --to . --mode push --dry-run '=app-misc/example-1.2'
```

The index and affected package paths must be clean; unrelated unstaged edits are
preserved. The installer commits only the verified paths. Push requires local
HEAD to equal the remote's advertised default branch (or `--to-base`); use
`--to-remote` to select a configured remote and `--to-expected-base` to guard a
full commit SHA. A dry run never commits or pushes, and a no-op never writes to
Git. A failed push retains the local commit; no force, reset, or automatic rollback
occurs. For signed commits in an existing local checkout opt into native Git
with `--git-backend git` (commit only). A Git URL destination can instead use
explicit push or hosted review mode.

### Push an installation directly to a remote overlay

Use an explicit Git URL and `--mode push` to avoid touching an existing checkout.
Set up a Git commit identity and SSH agent for a private SSH remote. The
destination is cloned into a temporary checkout; it is removed after the run.

```sh
g2 ebuild install --from ./example-1.2.ebuild --to git:ssh://git@example.org/overlay.git --mode push --atom app-misc/example --dry-run
```

An unpinned remote can be re-planned at most twice following a strictly
non-overlapping branch advancement. Rewritten history, changes to the same
package or cache, or a supplied expected base stop instead of overwriting a
concurrent writer. No non-fast-forward update is permitted. Remote apply or commit alone is
rejected because it would discard the result. A remote dry-run performs read
operations only.

To use native Git for a remote destination, use explicit `git-cli:` and
`--mode push`:

```sh
g2 ebuild install --from ./example-1.2.ebuild --to git-cli:ssh://git@example.org/overlay.git --mode push --atom app-misc/example --dry-run
```

Native Git must be installed; it uses your configured identity, signing and
credential helpers or SSH agent instead of the destination token flags.
Temporary clones do not execute local checkout/commit/push hooks. G2 checks
that the exact package commit is a direct child of the verified remote base,
then supplies Git an exact full-reference lease
(`--force-with-lease=<full-ref>:<verified-base-SHA>`) solely to compare the
remote base atomically. The proven direct-parent relationship means no history
can be rewritten. A changed, rewound or deleted destination head is rejected,
not recreated or overwritten. The same bounded non-overlapping replan and
explicit expected-base rules apply. Hosted review uses the same native
transport for the new review branch rather than modifying the primary.

### Open a hosted review instead of changing the primary branch

An authorized GitHub/GitLab HTTPS destination supports pull/merge request mode.
Choose a canonical repository URL and explicitly name a token already supplied
through the environment, with Git and review permissions for Go Git:

```sh
g2 ebuild install --from ./other-overlay --to https://github.com/example/overlay.git --to-token-env GH_TOKEN --mode pr --dry-run app-misc/example
g2 ebuild install --from ./other-overlay --to git-cli:https://github.com/example/overlay.git --to-token-env GH_TOKEN --mode pr --dry-run app-misc/example
```

Repeat without `--dry-run` to create a new branch at the verified base, push
the exact package commit, then open a review. The destination's primary branch
is not changed or merged. For GitLab.com the provider is automatically
recognized; for self-hosted GitLab at a domain root use `--to-provider gitlab`
and a token for that host. If desired choose a new, absent branch name using
`--to-branch`; otherwise a unique one is generated. A supported remote URL
defaults to review mode with an explicitly supplied credential. Generic Git
remotes require explicit push. Existing local checkout review is not yet
supported; select its remote HTTPS URL instead. Dry-run and no-op never create
a review branch. Successful output contains the review URL, and partial failures
report the created or pushed branch without rolling it back or retrying writes.

For `git-cli:`, the named token authorizes the provider API only. Native Git
uses the caller's credential helpers, configured SSH agent and commit identity
(including signing); G2 never injects the API token into Git arguments or URLs.
The native review destination must be the canonical credential-free HTTPS
repository URL. Native Git may rewrite its transport to SSH for the same
repository, but a different repository or HTTP downgrade is refused.
Credential-bearing Go Git and provider API requests refuse redirects; native
HTTPS review transport also refuses redirects.

The provider creates an absent review branch at the verified primary base.
Native Git verifies both refs before the exact lease push to the review branch,
and the installer verifies both refs again in one remote advertisement before
opening a review. The primary ref is never updated by the push. A changed,
rewound or deleted review branch cannot be rewritten or recreated. The separate
Git and API calls cannot be made a single atomic transaction, so a detected
concurrent change stops the operation and reports any partial branch.

The older `g2 overlay ebuild install` spelling now delegates to the same package-scoped installer. If you relied on its earlier whole-repository side effects, explicitly run the maintenance commands in the relevant sections below.

## Verify archives before repair

```sh
g2 manifest verify app-misc/example
g2 manifest verify --check content app-misc/example
```

The first validates required entries, structure, and hash formats without re-downloading already-present DIST entries. The second downloads referenced files and verifies actual sizes/hashes. Neither rewrites a Manifest unless explicitly given write options.

When authoritative sources are known, `g2 manifest verify --fix app-misc/example` can update missing entries. Use `--clean` only once you have checked retained ebuilds and no source resolution is uncertain. Hashes prove downloaded bytes match the recorded bytes, not that the source publisher was authentic.

To generate records without modifying an existing Manifest, use `g2 manifest generate --type DIST URL`, optionally `--name FILENAME` for a rename and `--output PATH` for atomic output. With no type, a single file produces just filename, byte size and hashes. Local files are accepted too. `g2 manifest generate --ebuild PACKAGE.ebuild` produces sorted DIST-only records from a statically resolvable local or remote ebuild, or supply an expanded list with `--src-uri 'URL -> FILENAME'`. No downloaded distfiles are retained. Unresolved/eclass sources or ambiguous different URLs with the same name fail without partial output. Use `verify` separately to check package completeness.

To supply a known archive URL directly, use `g2 manifest upsert-from-url URL FILENAME PACKAGE_DIRECTORY` (downloads and updates that Manifest).

## Maintain associated files

```sh
g2 metadata -longdescription "An example package" app-misc/example/metadata.xml
g2 use discover --repo .
g2 pkg-desc-index generate --repo .
g2 cache generate --repo . --discover-masters app-misc/example
```

These are write operations. Review repository-wide commands separately: USE discovery and `pkg-desc-index generate` cover the repository, whereas the cache example targets one package. G2's `md5-dict` format is stored in `metadata/md5-cache`; do not confuse the ebuild metadata checksum with cryptographic distfile verification.

For cache entries whose ebuild was removed, run `g2 cache clean --repo . --dry-run app-misc/example` to list retained and orphan entries; apply with `g2 cache clean --repo . app-misc/example`. This requires no master metadata, does not generate or verify metadata, and never modifies another package. Add `--include-legacy` before the package to intentionally include orphan entries from `metadata/md5-dict`. Keep the checkout quiescent; errors return nonzero. The unqualified `g2 cache clean` still performs historical repository-wide maintenance, so don't use it for a package update.

When cleaning old revisions start with `g2 ebuild deduplicate --dry-run --format json app-misc/example`. Retained unknown sources cause a deferral/failure instead of guessing which entries can safely be deleted. Review the exact deletion plan before applying; don't turn a whole overlay into an implicit retention policy.

## Finish with real validation

```sh
git status --short
git diff
g2 lint package . app-misc/example
g2 manifest verify app-misc/example
```

Use native Gentoo package tests before publication when the ebuild, dependencies or ports changed. See [Quality and CI](../quality-and-ci/) for checks on other platforms and [the manual](../reference/) for flags.

## Maintain USE and eclass metadata deliberately

Repository-wide discovery can be convenient after a number of changes, but it
can also modify files outside the package you intended to update. For one local
flag, work directly with its package metadata:

```sh
g2 metadata -use-add "example:Enable the example component"   app-misc/example/metadata.xml
```

Use the [USE reference](../reference/#use) to select global, local or
USE_EXPAND descriptions, and check the actual `IUSE` value before removing
metadata. A local description does not enable the flag on a user's machine.

Inspect an existing inherited eclass with `g2 eclass explain eclass/example.eclass`.
Install or remove eclasses only as a deliberate source change: the installer
can download a Gentoo eclass and place it in the repository, and changes to
an eclass can affect every recipe that inherits it. Reevaluate consumers and
their caches using the appropriate masters. [Troubleshooting](../troubleshooting/#cache-and-master-repositories)
explains how to distinguish missing evaluation context from a real cache
defect.
