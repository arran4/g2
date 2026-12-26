---
title: "Tutorial: package lifecycle"
description: "Follow a complete create, no-op, revised ebuild, metadata, cache, and search workflow on disposable data."
weight: 25
---

This walkthrough is a complete repository-maintenance example using an
intentionally synthetic package with no distfiles. It requires G2, a shell
and ordinary filesystem permissions, not Gentoo or root. It exercises the
actual command entry points in the documentation build. Nothing is added to
your system's `repos.conf` or world file.

Run the commands together in a fresh shell. All changes are under a single
temporary directory; keep it if you want to inspect the results afterwards.
Use your real ebuild, verified upstream archive and actual master repositories
when moving from this tutorial to a production overlay.

## Create a disposable repository and candidate

```sh
work=$(mktemp -d)
repo="$work/overlay"
candidate="$work/example-1.2.0.ebuild"
mkdir -p "$repo/profiles" "$repo/metadata"
printf 'example-overlay\n' > "$repo/profiles/repo_name"
printf 'app-misc\n' > "$repo/profiles/categories"
printf 'masters =\nrepo-name = example-overlay\n' > "$repo/metadata/layout.conf"

cat > "$candidate" <<'EBUILD'
# Copyright 2026 Gentoo Authors
# Distributed under the terms of the GNU General Public License v2

EAPI=8
DESCRIPTION="Example package"
HOMEPAGE="https://example.org"
SRC_URI=""
LICENSE="MIT"
SLOT="0"
KEYWORDS="~amd64"
S="${WORKDIR}"
EBUILD
```

This deliberately simple recipe has no upstream payload and is not intended
to be installed through Portage. It demonstrates the transfer and metadata
workflow, not a useful application or a full package build.

## Inspect and plan the package

```sh
g2 ebuild query "$candidate" --key DESCRIPTION
g2 ebuild install --repo "$repo" --atom app-misc/example \
  --dry-run --format json "$candidate"
```

The query prints `Example package`. Inspect the JSON plan before applying.
Selected fields from actual output:

```json
{
  "status": "changed",
  "action": "create",
  "target_version": "1.2.0",
  "validation_status": "passed",
  "cache_status": "updated",
  "apply_report": {
    "dry_run": true,
    "dirty": false
  }
}
```

The actual report also includes `pending` operations with their relative
paths and kinds. The cache status describes the planned result; no destination
files have been changed. Confirm with:

```sh
test ! -e "$repo/app-misc"
test ! -e "$repo/metadata/md5-cache"
```

## Apply and inspect the result

Only remove `--dry-run` once the target and plan are correct.

```sh
g2 ebuild install --repo "$repo" --atom app-misc/example \
  --format json "$candidate"
find "$repo" -type f | sort
```

New paths relative to the repository are:

```text
app-misc/example/example-1.2.0.ebuild
metadata/md5-cache/app-misc/example-1.2.0
```

The synthetic ebuild has no DIST entries; no Manifest is needed. An actual
release that downloads an archive has an additional package Manifest step.
The installer reconciles this package's required Manifest entries and cache,
rather than silently rebuilding the entire repository. It does not push or
create a PR. See [overlay maintenance](../maintain-overlays/) for content
verification options and the version-dependent legacy installer.

## Repeat unchanged, then make a packaging revision

```sh
g2 ebuild install --repo "$repo" --atom app-misc/example \
  --format json "$candidate"
```

The second identical installation returns `status: unchanged`,
`action: unchanged` and `target_version: 1.2.0`; the existing valid ebuild is
preserved. This is success, not a failed update. Now modify the candidate file,
not the installed repository copy:

```sh
sed -i 's/Example package/Example packaging revision/' "$candidate"
g2 ebuild install --repo "$repo" --atom app-misc/example \
  --dry-run --format json "$candidate"
g2 ebuild install --repo "$repo" --atom app-misc/example \
  --format json "$candidate"
```

The operation is a packaging revision, since the upstream version has not
changed. The actual result reports `action: revision`,
`target_version: 1.2.0-r1`. Both ebuilds and their independent cache files
remain. A new upstream release with a new filename/version would instead
create that new version.

## Add metadata and regenerate indexes explicitly

```sh
g2 metadata -longdescription "A local tutorial package" \
  "$repo/app-misc/example/metadata.xml"
g2 manifest verify --format json "$repo/app-misc/example"
g2 cache verify --repo "$repo" --mode strict
g2 pkg-desc-index generate --repo "$repo"
g2 pkg-desc-index verify --repo "$repo"
cat "$repo/app-misc/example/metadata.xml"
```

The metadata command creates the XML document if absent. A selected excerpt
from the resulting document:

```xml
<pkgmetadata>
    <longdescription lang="en">A local tutorial package</longdescription>
</pkgmetadata>
```

Manifest verification reports `status: verified` for the empty set of
distfiles. Strict cache verification succeeds for this literal recipe, and
description-index verification confirms that the generated summary matches
the two versions present. Metadata is separate from the filename/revision;
do not assume a metadata-only edit requires altering an ebuild.

You can index the checkout and search it:

```sh
g2 package index-overlay --out-dir "$work/index" "$repo"
g2 package search --path "$work/index" 'category:app-misc AND version:>=1.2.0'
```

Search results describe repository data rather than packages installed on
your host. The [search guide](../find-packages/) explains filtering and
publication of a static site.

## Take this pattern into a real overlay

| Stage | Decision |
|---|---|
| Source identity | Establish the expected upstream release, filename, provenance and genuine distfile contents. |
| Preflight | Scope the target package explicitly; verify the dry run and all pending paths. |
| Apply | Preserve existing valid versions; use a revision when needed, not forced overwrite. |
| Repository metadata | Generate only indexes or cache that your repository's policy requires. |
| Verification | Manifest entries/content, static lint, strict authoritative cache where possible, and actual scoped native build/install. |
| Review | Inspect the Git diff and workflow output; publication is a separate action. |
| Maintenance | Preview deduplication and clean stale files only after checking retained versions and source resolution. |

Do not copy the no-distfile example as an application ebuild. Use the
[quality and CI guide](../quality-and-ci/) and
[troubleshooting guide](../troubleshooting/) to deal with dynamic eclasses,
verification failures or partial filesystem writes.
