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

## Guided daily maintenance

Run `g2 lazy` in a Gentoo Linux terminal to configure Sync + merge, standalone
Sync, separate Emerge Update or Install, and Dispatch workflows with a continuously
visible exact command. Use Tab/Shift+Tab for sections, Space for flags, Enter for
choices and r to run. Portage still asks before merging by default. Local package
search prioritises names over partial categories; the native screenshot below
uses synthetic package metadata.

![Native daily update wizard](../images/g2-lazy-daily.png)

Package USE inspection requires Gentoolkit. Inherit/enable/disable applies only to
a separate G2-managed package-specific configuration file after explicit confirmation;
masked/forced flags remain read-only. Eselect discovers installed modules and their
available operations rather than guessing module settings.

![Native USE inspection, read-only synthetic fixture](../images/g2-lazy-use.png)

![Native eselect profile choices from fixture](../images/g2-lazy-eselect.png)

The existing world-file editor's ranked filter shares the wizard's search logic,
while edits still target the original file line. Saving preserves the original
order. These are actual terminal captures from isolated synthetic fixtures, not
a claim that a real Gentoo configuration was changed.

![Native world-file filter](../images/g2-world-ranked.png)

The optional boot/EFI cleanup only applies to mounts created by that run and
requires approval. Read the [manual reference](../reference/#lazy) for details.

## Run maintenance workflows

On a Gentoo Linux terminal, launch `g2 maintenance` without sudo. Unlike the world-file editor, this picker can actually invoke Portage and eselect, but it runs nothing simply by opening the menu or reviewing a workflow.

For a daily update, select **Sync and update world**, then Enter. The review shows the exact sync and update argument vectors. If required, opt into mounting configured, currently unmounted `/boot` or `/efi` with `b` or `e`. Use `p` for a preview of the world calculation against current metadata (without synchronizing or mounting), or `r` to run the combined workflow. The world update will not run after a nonzero sync status. Portage's own ask prompt and normal Ctrl-C work in the original terminal; review the output before returning to the picker.

A selected-repository workflow accepts repo names separated by spaces and reports each actual status separately. Use **List configured repositories** to find names. Use **Check world integrity** for `emaint --check world` when Portage reports stale or missing world entries; this reports findings without automatic repair. Other choices include package inspect/install/update/one-shot, Portage one-shot, depclean preview and an explicitly selected depclean with ask confirmation, preserved rebuild, resume, and eselect news/module operations. Module set is a deliberate system change; use list/show before choosing a value. Optional `notify-send` reports the exit status, not whether you accepted a merge prompt. No mount, privilege acquisition, installation or news read is performed by a mere preview or menu visit.

See the [maintenance command reference](../reference/#maintenance) for keyboard controls, exact scope and exit behavior. Workflows use the installed tools' normal configuration; this is not a separate dependency solver.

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
