---
title: "Inspect Portage configuration"
description: "Understand local repositories, profile metadata, mask entries and the world file without confusing them with repository updates."
weight: 50
---

## Start read-only

The following commands target your local Gentoo configuration by default:

```sh
g2 conf overlay list
g2 repos-conf list
g2 make-conf ACCEPT_KEYWORDS
g2 masks list
g2 masks audit --format json
```

G2 can parse repository configuration and user settings without executing the shell. Some commands accept `--location`, `--config-root`, `--repos-conf`, `--repository` or `--profile` so you can supply a test configuration. Check the corresponding command help. Do not use root unless changing a file deliberately requires it.

Mask audit classifies active user unmask entries as required, non-matching, no-change, duplicate/shadowed or indeterminate. It does not modify the system. It is not a full Portage dependency solver and does not assess keyword or licence acceptance. An unknown or indeterminate entry is not permission to remove it. Apply any approved edits separately, then repeat the audit: duplicate entries can depend on one another.

## Repository metadata versus host settings

```sh
g2 layout-conf --repo . list
g2 profile list --repo .
g2 arch list-ls --file profiles/arch.list
```

These commands inspect repository metadata. `g2 layout-conf ... set`, `g2 arch ... add`, `g2 package masked ...` and `g2 package deprecated ...` can alter repository files. Local `g2 masks mask/unmask/reset` and `g2 conf overlay REPO mask/unmask` operate on your host configuration instead. Check paths and the Git diff of the affected scope rather than treating these as interchangeable.

## Inspect a copy of the world file

Use a disposable copy to learn the interface:

```sh
g2 world --location /path/to/world-copy list
g2 world --location /path/to/world-copy query app-misc
```

World `add`, `delete`, `enable` and `disable` change that file. `g2 world --location /path/to/world-copy tui` is an interactive terminal application; do not invoke it in unattended scripts. None of these commands actually resolves dependencies or merges packages.
