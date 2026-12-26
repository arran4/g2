---
title: "Repositories, packages and versions"
description: "Understand Gentoo repository layout, package identity, revisions, masters and the boundaries of G2."
weight: 15
---

## Start with the repository, not the installed package

A Gentoo overlay is a directory tree of package recipes. Portage chooses an
eligible recipe from configured repositories and builds or installs the package
on your machine. G2 primarily works on the recipe tree and its metadata. It
also has separate commands for inspecting and editing local Portage
configuration.

A typical small overlay looks like this:

```text
example-overlay/
  profiles/
    repo_name
    categories
    package.mask
  metadata/
    layout.conf
    md5-cache/
      app-misc/example-1.2.0
    pkg_desc_index
  app-misc/
    example/
      example-1.2.0.ebuild
      example-1.2.0-r1.ebuild
      Manifest
      metadata.xml
      files/
        example.conf
  eclass/
    example.eclass
```

Not every file must exist in every repository or package. A package without
distfiles and using a thin Manifest may not have a Manifest at all. The cache
and description index are generated data; they are not alternative sources of
package truth.

| File | Meaning | G2 task |
|---|---|---|
| Ebuild | Versioned recipe: source, dependencies, build, install and policy | Inspect, check, choose a revision, install into repository |
| Manifest | Archive sizes and required checksums (and other entries according to repository policy) | Verify, rebuild known missing entries, clean unused records |
| metadata.xml | Package maintainer, upstream IDs and local USE descriptions | Edit or discover |
| files/ | Patches and other package-local inputs | Preserve referenced files and inspect changes |
| md5-cache/ | Parsed/evaluated ebuild metadata and checksum provenance | Generate, verify, reconcile |
| pkg_desc_index | Package names, versions and descriptions for consumers | Generate and verify |
| profiles/ | Repository-wide policy, categories, masks and profiles | Inspect or edit selected policy files |
| layout.conf | Repository identity, masters and cache/Manifest policy | Read or deliberately change configuration |

[Maintain an overlay](../maintain-overlays/) describes the day-to-day
operations, and [the lifecycle tutorial](../package-lifecycle/) shows what
each generated file looks like.

## Identify a package precisely

`app-misc/example` identifies a category and package (CP). The filename
`example-1.2.0-r1.ebuild` identifies the version and packaging revision (PVR).
A dependency atom can constrain those, the slot or the repository.

| Example | Meaning |
|---|---|
| `app-misc/example` | Any version of the package |
| `=app-misc/example-1.2.0-r1` | Exactly that version and revision |
| `>=app-misc/example-1.2.0` | At least that version |
| `app-misc/example:0` | A selected slot |
| `app-misc/example::example-overlay` | That repository |

Quote atoms containing comparison operators in the shell. Commands differ in
which atom expressions they accept: `g2 lint query` is designed for query
selection, while a package-scoped installer expects an identity and
`g2 ebuild delete` must be given a deliberately narrow, supported target.
Do not use an unversioned atom when intending to delete only one ebuild.

`1.2.0-r1` is revision one of upstream version `1.2.0` in Gentoo packaging;
it is not an upstream release called 1.2.1. Create a new upstream version for
a new source release, and a new revision for a material change to packaging of
the same upstream version. Live ebuilds such as `9999` follow development
sources and have different update semantics from an immutable release.

## Read and compare versions without mutating files

```sh
g2 versions compare 1.2-r1 gt 1.2
g2 versions bump 1.2.3 patch
g2 versions bump 1.2.3 revision
```

The first prints `true` and exits 0, the second prints `1.2.4`, and the third
calculates the next Gentoo revision. A false comparison prints `false` and exits
1: a meaningful Boolean result rather than an exception. Use the
[version reference](../reference/#versions) for comparison operators and
conversion between version representations. Validate conversions before using
them as filenames; upstream version syntax and Gentoo syntax are not identical.

## Understand masters and eclasses

A master is another repository declared in `metadata/layout.conf`. A child
overlay can reuse metadata and eclasses from its masters. An eclass is reusable
shell code inherited by an ebuild; it is not itself a master. A local
repository can declare `masters =` (none) or, commonly, `masters = gentoo`.

From the G2 checkout:

```sh
g2 layout-conf --repo test-repo list
```

Actual output:

```text
repo-name = test-repo
masters = gentoo
```

The distinction matters on a lightweight Linux runner. G2 can inspect a
literal ebuild without executing it, while calculating authoritative inherited
metadata may require the master repository and a working Portage environment.
See [cache verification and diagnosis](../troubleshooting/#cache-and-master-repositories)
for the difference between an explicit deferred check and a real failure.

## Choose the correct boundary

- A repository checkout is usually writable without root; use Git to inspect
  changes and preserve a reviewable diff.
- Host `/etc/portage` configuration changes affect your machine rather than
  the repository. Use [configuration inspection](../portage-config/) first.
- A package index or generated website reflects the indexed repositories, not
  your machine's full dependency solver, keyword acceptance or installed state.
- A source-only lint is not a successful build. Test native package
  installations on Gentoo with the actual profile and dependencies.
