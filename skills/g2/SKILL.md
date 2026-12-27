---
name: g2
description: Operate G2's Gentoo overlay CLI for ebuild inspection and maintenance, Manifest and cache verification, repository lint, Portage configuration, package search and static websites.
---

# G2 overlay operations

Use the smallest operation appropriate for the task. See [getting started and command reference](https://arran4.github.io/g2/) and the [canonical manual](https://github.com/arran4/g2/blob/main/doc/g2.1.md). Inspect the installed release's help when flags differ. In the G2 source checkout, use `go run ./cmd/g2 ...`.

## Inspect and validate first

| Task | Command |
|---|---|
| Inspect an ebuild | `g2 ebuild explain FILE` or `g2 ebuild as-json FILE` |
| Extract one field | `g2 ebuild query FILE --key DESCRIPTION` |
| Determine next package revision | `g2 ebuild next-revision PACKAGE_DIR VERSION` |
| Lint repository or one package | `g2 lint repo .` or `g2 lint package . app-misc/example` |
| Find lint rule descriptions | `g2 lint list --format json` |
| Check Manifest entries | `g2 manifest verify PACKAGE_DIR` |
| Verify archive contents (downloads) | `g2 manifest verify --check content PACKAGE_DIR` |
| Verify cache | `g2 cache verify --mode ci --discover-masters` |
| Review active unmask entries | `g2 masks audit --format json` |
| Inspect local repository configuration | `g2 conf overlay list` |
| Generate a browsable overlay site | `g2 overlay site generate --out SITE_DIR .` |

## Safe mutation and CI

- Prefer explicit repository, category/package and file paths. Preserve unrelated packages and existing revisions. `g2 ebuild install --repo DIR --atom CATEGORY/PACKAGE --dry-run --format json FILE` plans a scoped update. Supply `--manifest` and `--metadata` when available. Inspect the plan before applying; partial write failures require reviewing exact paths/Git changes. This installs a recipe into a checkout, not a binary on the host; no automatic Git commit/push occurs. For local targets use explicit `--mode commit` or `push`; remote hosted review can use `--mode pr` with an explicitly selected environment credential, without modifying the primary branch. Use `git-cli:` explicitly for native Git source snapshots and configured credentials; `--from-token-env` belongs to the Go Git source transport. For native remote push, use explicit `--to git-cli:... --mode push`; this compares the exact old branch SHA atomically and will never rewrite history or recreate a deleted branch. Native hosted review uses `--to git-cli:https://HOST/REPO --mode pr --to-token-env NAME`; the token authorizes the provider API, not an injected Git credential. Native Git must identify the same repository and uses an exact lease on the API-created review branch, checking both primary and review refs before opening a review; it never writes the primary branch. Native local commit uses `--git-backend git`. Review the scoped dry-run first. The older `g2 overlay ebuild install` delegates to the same package-scoped installer.
- Manifest verify is read-only unless `--fix`/ `--clean` is explicitly selected. Do not remove retained DIST facts when sources are unresolved.
- G2 uses the Gentoo `md5-dict` metadata cache format under `metadata/md5-cache`. CI may defer checks if masters or authoritative Portage metadata are unavailable. Report deferrals separately; don't suppress genuine errors. Use explicit masters, strict mode and native isolated Gentoo tests when authoritative validation is needed. `--skip-on-unavailable-metadata` is restricted to scoped CI generation of one package.
- G2's native static parser and lint are not a Portage resolver or a native build. Preserve sandboxing; don't evaluate arbitrary ebuilds on the host.
- Commands that write include install/upsert/delete/deduplicate, Manifest fix/clean, metadata edits, USE discovery, cache generation/clean/reconcile, repository profile and configuration edits. Keep them within authorized scope. World TUI is interactive; use world list/query in scripting.
- Use `--format json` or `--format github-actions` where supported. Verify changes with Git, current lints and relevant native tests before publication.
