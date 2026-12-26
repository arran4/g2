---
title: "Troubleshooting and verification"
description: "Diagnose package, Manifest, cache, search, local configuration and CI failures without weakening verification."
weight: 65
---

Start with the command help for the installed release and preserve the exact
output and target. Many G2 commands write only diagnostics; other commands
can alter repository contents or host configuration. A missing dependency or
unavailable evaluation environment is different from an invalid recipe.

## Choose the next check

| Symptom | First check | What to avoid |
|---|---|---|
| Wrong version or unexpected revision | `g2 ebuild next-revision PACKAGE_DIR VERSION`; inspect dry-run action | Force overwriting valid revisions |
| Manifest entry missing | `g2 manifest verify PACKAGE_DIR` | Cleaning the Manifest before inspecting retained sources |
| Archive size or checksum differs | `g2 manifest verify --check content PACKAGE_DIR` | Replacing checksum facts without checking actual upstream content |
| Cache comparison skipped | `g2 cache verify --mode ci --discover-masters` | Treating skipped checks as verified |
| Lint exit nonzero | `g2 lint package --format json . CATEGORY/PACKAGE` | Disabling all rules or lowering failure severity |
| Search result absent | Check index path, rebuild when data changed, simplify query | Assuming package is unavailable from a zero-result search |
| Local mask seems unnecessary | `g2 masks audit --format json` | Removing all reported duplicate entries together |
| Installer failed during apply | Inspect completed/failed/pending operations and Git diff | Retrying a partial write blindly |
| Static site is blank or broken | Serve the generated output over HTTP and check correct prefix | Opening file URLs; publishing confidential metadata |
| CI succeeds, native install fails | Inspect real emerge log and actual target profile | Replacing native proof with static lint |

## Interpret machine-readable reports

Use JSON output where available. A valid machine-readable report is not always
a successful operation; check the exit status and result properties.

- An installer `action: unchanged` means the current valid recipe already
  matches the input. In a dry run, `status: changed` describes the plan, not
  an actual write.
- Version comparison exits 1 for a false expression. `next-revision --inspect`
  returns the current revision and exits 1 for an unchanged candidate.
- Manifest verification reports structural and coverage problems; fetching
  content is a distinct check. Apply flags are explicit.
- Cache verification in CI may report skipped checks because metadata is
  unavailable. Cache generation otherwise returns nonzero when it cannot
  produce authoritative data; the narrowly scoped skip option preserves cache.
- `g2 lint` exits according to the fail-severity threshold. A JSON diagnostic
  may represent one or more findings even when a broader check provides
  success for other packages.
- A pipeline may legitimately produce an empty result unless strict
  cardinality is requested.

## Cache and master repositories

Inspect repository identity and its declared policy:

```sh
g2 layout-conf --repo . list
g2 cache verify --repo . --mode ci --discover-masters
```

A CI runner can discover masters from explicit mappings, a selected
`repos.conf`, environment configuration or known local repository roots. It
does not fetch missing masters automatically. The declared master name must
match the discovered repository identity, not just the directory name.
The [reference](../reference/#cache-execution-modes) documents discovery order,
variables and details.

If the runner lacks a required master, obtain it through your approved checkout
or package-management process, then supply it explicitly:

```sh
g2 cache verify --repo . --mode strict \
  --master-repo gentoo=/var/db/repos/gentoo
```

Supply every required master when there are several. If an ebuild relies on
dynamic values (e.g. shell substitution or eclass functions), static parsing
may not be enough even when master sources exist. Strict verification requires
the actual metadata environment. For native Gentoo, use the
[manual acceptance procedure](../reference/#optional-real-gentoo-acceptance-procedure)
and an appropriately isolated test profile.

Existing cache is not a substitute for a new evaluation. Embedded checksum
snapshots, available in some release builds, compare particular known eclass
checksums; they do not verify actual installed eclasses or dynamic data.
`g2 cache snapshots` lists the embedded source provenance. An ordinary
source build can have no snapshots.

## Read the failure before making a repair

If an ebuild import fails before applying, check its scope, syntax, source
resolution, Manifest facts and metadata XML. Preflight failures leave the
destination unchanged. If a write fails after application starts, inspect the
report's completed/failed/pending paths and current Git diff. There is no
automatic multi-file rollback: restore only the paths affected by your
operation if rollback is needed, not unrelated work.

For missing licenses or category metadata on non-Gentoo CI, confirm which
masters/catalogues are available. A real invalid license is not made valid by
disabling a rule. Use the actual repository/license catalogue and run applicable
whole-repository or targeted checks.

## Reporting a reproducible issue

Include the G2 release/commit and invocation, selected repository (or a
minimal anonymized fixture), relevant `layout.conf` and declared master
identities, exact error and exit status, environment (native Gentoo or
repository-only), and whether files actually changed. Do not include private
tokens, source credentials or confidential repository contents. Use the
[issue tracker](https://github.com/arran4/g2/issues) for implementation defects;
the [manual](../reference/) covers supported interfaces.
