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

## Practice safely on a copy

Build a tiny independent configuration to see the actual command behavior.
No root permissions or real Portage installation are needed.

```sh
work=$(mktemp -d)
printf '[example-overlay]\nlocation = /tmp/example-overlay\n' > "$work/repos.conf"
printf 'ACCEPT_KEYWORDS="~amd64"\n' > "$work/make.conf"
printf 'app-misc/example\n' > "$work/world"
g2 repos-conf --location "$work/repos.conf" list
g2 make-conf --location "$work/make.conf" ACCEPT_KEYWORDS
g2 world --location "$work/world" disable app-misc/example
cat "$work/world"
g2 world --location "$work/world" enable app-misc/example
cat "$work/world"
```

The repository list reports the `example-overlay` section and location;
the make-conf query prints `~amd64`. Disabling the selection produces
`# app-misc/example` in the copy, and enabling restores
`app-misc/example`. No installed package is removed or installed. The same
commands pointed at real configuration have real consequences: review a
copy and verify the target before making host-level changes.

## Interpret mask audit output

| Classification | Meaning for the proposed unmask | Follow-up |
|---|---|---|
| Required | Removing it would leave one or more matching versions masked | Read the reported mask source and decide if you still need the exception |
| Non-matching | No current matching versions found | Check repository/version scope; a future version might match |
| No-change | It does not change current visibility in the evaluated configuration | Review the evidence before removal |
| Duplicate/shadowed | Another exception already covers the effect | Remove at most one deliberately, then re-audit |
| Indeterminate | Incomplete/unsupported inputs prevent a reliable answer | Supply missing repository/profile or inspect manually |

This is an audit, not an automatic removal routine. In production, validate
your proposed system change with Portage itself. See [repository concepts](../repository-concepts/)
for where repository policy ends and machine configuration begins.
