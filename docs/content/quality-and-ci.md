---
title: "Quality and CI"
description: "Use G2 in normal development and CI, interpret lints, and distinguish static checks from native Portage tests."
weight: 30
---

## Check before changing

From an overlay root:

```sh
g2 lint list --format json
g2 lint repo .
g2 lint package . app-misc/example
g2 lint query . '>=app-misc/example-1.2'
g2 lint changed --base origin/main .
g2 manifest verify .
g2 pkg-desc-index verify --repo .
```

The repository lint checks more than `g2 ebuild check` (the latter validates an individual ebuild's structure). Package selection, atom query and changed-file commands focus on a subset. Lint can combine G2's rules with pkgcheck when available. Use `g2 lint list` to inspect a rule and its purpose, not to silence failed checks.

A short excerpt of `g2 lint list --format json`:

```json
[
  {
    "id": "AbsoluteSymlink",
    "title": "Absolute symbolic link targets"
  }
]
```

This is an excerpt of fields, not the complete result. JSON and GitHub Actions formatters make it possible to consume diagnostics without scraping human-readable text. `--severity` filters displayed severity; `--fail-severity` determines the exit threshold (warning by default). An automation should not silently change the threshold just to get a green run.

## Use the released CLI in GitHub Actions

Include checks in a job after checkout:

```yaml
steps:
  - uses: actions/checkout@v5
  - uses: arran4/g2-action@v1.3
    with:
      version: latest
  - name: Check overlay
    run: |
      g2 lint repo --format github-actions .
      g2 manifest verify .
      g2 cache verify --repo . --mode ci --discover-masters
```

See the [G2 action](https://github.com/arran4/g2-action) for supported release inputs and action version. Pin an exact released tool version for reproducible CI when appropriate; `latest` tracks current releases. Use a separate native test job for ebuild builds/installations. This documentation's Pages workflow builds docs; G2's generated overlay pages are a separate feature.

## Static versus authoritative cache evaluation

G2 can parse many ebuilds without executing arbitrary shell code or requiring Portage. Dynamic expressions and eclass functions can require the actual masters or a Gentoo metadata environment.

- `g2 cache verify --mode ci --discover-masters` checks available data and may explicitly skip comparisons that need unavailable metadata.
- `g2 cache generate --discover-masters --skip-on-unavailable-metadata app-misc/example` allows a narrow CI generation exception for one valid qualified package. The exception preserves existing cache if authoritative evaluation is unavailable; it is not equivalent to generation success.
- `g2 cache verify --mode strict --master-repo gentoo=/var/db/repos/gentoo` is a strict check using a named explicit master mapping. Supply all required masters when relevant.
- `g2 ebuild install --resolve-eclasses --use-portage ...` requests staged Portage evaluation explicitly, in a suitably isolated Gentoo environment. Do not pass this option blindly on a non-Gentoo host.

CI mode is not a promise of native correctness. Missing or unavailable data is different from malformed configuration, stale cache, or real checksum errors. Do not rewrite authoritative files based on guesses. See the [manual's cache modes and limitations](../reference/#cache-execution-modes) for details.

## CI action versus native tests

A typical packaging pipeline discovers/downloads a candidate, validates and applies its scoped ebuild/Manifest/cache delta, checks Git differences, then uses native Gentoo builds to exercise the package (including sandbox and permissions). Publication is a separate workflow decision. A repository-only runner cannot replace an actual installation test.
