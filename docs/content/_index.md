---
title: "Maintain Gentoo overlays with G2"
description: "Get started with G2 and find reproducible ebuild maintenance, quality checks and overlay website examples."
---

G2 is a command-line toolkit for keeping Gentoo software repositories (overlays) useful and consistent. Inspect ebuilds, maintain Manifests and caches, check package metadata, and turn an overlay into a searchable website.

## Why use it?

If you maintain an overlay, a release might require selecting an ebuild revision, checking archive hashes, updating metadata, generating cache entries and testing your changes. G2 combines reusable operations for these tasks without requiring a full Gentoo installation for many static checks.

| Your goal | Start with |
|---|---|
| Inspect a candidate ebuild without sourcing it | `g2 ebuild explain`, `g2 ebuild query` |
| Check package metadata and referenced archives | `g2 lint package`, `g2 manifest verify` |
| Make a scoped ebuild installation into a repository | `g2 ebuild install --dry-run` |
| Build a searchable site describing an overlay | `g2 overlay site generate` |
| Inspect locally configured repositories and masks | `g2 conf overlay list`, `g2 masks audit` |

## How G2 fits into Gentoo

Use G2 alongside, not instead of, [Portage](https://wiki.gentoo.org/wiki/Portage) and [pkgcheck](https://github.com/pkgcore/pkgcheck). G2 is particularly useful for repository preparation and repeatable repository-only CI. Portage remains the authority for building and installing packages on a configured Gentoo system; pkgcheck provides complementary QA checks. A successful static check does not guarantee an ebuild will build on all profiles.

[Start with a hands-on example](getting-started/) or browse the command reference below. The [generated sample homepage](demo/) and [search page](demo/search/) show actual output from a small test repository. They are distinct from this user documentation. The example is a small test repository, not a general guarantee about every overlay. The documentation build checks its local generated navigation as well as the manual.

## Learn by doing

New to Gentoo packaging? Start with [repository concepts](repository-concepts/)
to understand the files and package identity, then follow the complete
[package lifecycle tutorial](package-lifecycle/) from a candidate ebuild to
a new revision and verified indexes. If you automate upstream releases,
[release data extraction](release-sources/) shows how to obtain one reliable
version or asset from structured data.

Use [troubleshooting](troubleshooting/) when a result differs from your
expectations. The [reference](reference/) is the authoritative command and
flag catalogue; the guides explain the tasks you can accomplish with it.

Using G2 from Go code rather than the CLI? The [Go package and API reference](https://pkg.go.dev/github.com/arran4/g2) on pkg.go.dev covers exported types, functions, methods and Go doc comments. Select a version or browse the module’s packages there. The CLI guides on this site explain how to run G2; the Go reference is for programmatic integration.
