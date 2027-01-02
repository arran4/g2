---
title: "Command reference"
description: "Reference for G2 command groups and the canonical g2(1) manual, including flags, modes and limitations."
weight: 70
manual: true
---

The manual below is rendered directly from [`doc/g2.1.md`](https://github.com/arran4/g2/blob/main/doc/g2.1.md), the same source used for the command-line man page. Read the help for your installed release if its syntax differs from the current development documentation. For Go callers, see the separate [Go package and API reference](https://pkg.go.dev/github.com/arran4/g2), generated from Go source and documentation comments.

| Task | Command groups |
|---|---|
| Recipes, revisions and metadata | [ebuild](#ebuild), [versions](#versions), [manifest](#manifest), [metadata](#metadata), [eclass](#eclass) |
| Repository upkeep | [overlay](#overlay), [lint](#lint), [cache](#cache), [use](#use), [pkg-desc-index](#pkg-desc-index), [layout-conf](#layout-conf), [arch](#arch), [profile](#profile) |
| Search and websites | [package](#package), [overlays](#overlays), [site](#site), [pipeline](#pipeline) |
| Host maintenance | [lazy](#lazy), [maintenance](#maintenance) |
| Local Portage configuration | [conf](#conf), [repos-conf](#repos-conf), [make-conf](#make-conf), [masks](#masks), [world](#world) |
| Agent tooling | [skill](#skill) |

`g2 dev` is a developer-only utility, not an overlay workflow. For machine-readable rule descriptions, use `g2 lint list --format json`.

{{< manual >}}
