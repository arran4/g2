---
title: "Getting started"
description: "Install G2, inspect a package, and generate a small overlay website without changing your machine."
weight: 10
---

## Install G2

- On Gentoo, if Arran's overlay is already enabled, check availability and install its binary package with `emerge -av app-admin/g2-bin`.
- Download the archive or native package for your architecture from [G2 releases](https://github.com/arran4/g2/releases). Verify the release checksums and place the executable in a directory on your PATH. Release archives include the man page.
- Build from source with Go 1.26 or later:

```sh
go install github.com/arran4/g2/cmd/g2@latest
```

A published binary does not need a Go compiler. Commands below are written for a Unix-like shell. For a checkout, `go run ./cmd/g2` is equivalent to invoking its locally built CLI.

```sh
g2 help
```

Most command groups accept `-help` or `--help` to list their options. Unless a command explicitly supports interleaved options, put flags before positional arguments.

## Try it without a Gentoo installation

Clone the public G2 source to a new directory and inspect its small test overlay. Nothing in this exercise needs root access; it does not register a repository or install software.

```sh
git clone --depth 1 https://github.com/arran4/g2.git
cd g2
g2 ebuild query test-repo/app-test/masked-pkg/masked-pkg-1.0.ebuild --key DESCRIPTION
```

Actual output:

```text
A test package
```

Look at the full parsed ebuild and its dependencies:

```sh
g2 ebuild explain test-repo/app-test/masked-pkg/masked-pkg-1.0.ebuild
g2 ebuild deps test-repo/app-test/masked-pkg/masked-pkg-1.0.ebuild
```

Work with versions without rewriting any files:

```sh
g2 versions bump 1.2.3 patch
g2 ebuild next-revision test-repo/app-test/masked-pkg 1.0
```

Actual output, one line per command:

```text
1.2.4
1.0-r1
```

The first changes an upstream version string; the second computes a Gentoo package revision. Neither creates an ebuild.

## See the overlay website

```sh
g2 overlay site generate --out "$PWD/sample-site" test-repo
python3 -m http.server --bind 127.0.0.1 --directory sample-site 8080
```

Open [http://127.0.0.1:8080/](http://127.0.0.1:8080/) in your browser. Stop the server with Ctrl-C.

The generated pages list repositories, packages and categories, provide package search, and expose available metadata. [View the generated sample homepage](../demo/) or [its search page](../demo/search/). The sample’s generated local links and all documentation links are checked in CI. The example intentionally uses a small fixture rather than a real person's system configuration. It is not intended to be a production overlay, and missing optional external category metadata may be reported during site generation.

## Next steps

- [Understand repository files and version identity](../repository-concepts/) before applying changes.
- [Walk through a complete disposable package lifecycle](../package-lifecycle/).
- [Maintain ebuilds and metadata](../maintain-overlays/) in your actual repository.
- [Check an overlay in CI](../quality-and-ci/) without silently weakening checks.
- [Find and inspect package information](../find-packages/) or generate a searchable website.
- [Command reference](../reference/) for exact syntax.
