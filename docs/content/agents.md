---
title: "Use G2 with AI agents"
description: "Give coding assistants task-oriented guidance, machine-readable outputs and links to the current command reference."
weight: 60
---

## Discover commands and choose the correct scope

Use these docs as human-readable guidance and as a linked reference for LLMs. The [command reference](../reference/) covers the current CLI; [llms.txt](../llms.txt) provides a compact map of documentation and raw Markdown source links. It is a discovery aid, not a replacement for documentation or for verifying installed-version help.

Prefer read-only operations first. Pass explicit repository and package paths and ask for JSON where supported. Never treat deferred metadata as authoritative or run untrusted recipes on the host.

## Install the project skill

The [G2 skill source](https://github.com/arran4/g2/tree/main/skills/g2) is part of the repository and is also embedded in the G2 codebase. Clone or download the repository, then, from the project where you need the skill, use a distinct local skill source:

```sh
g2 skill install /path/to/g2/skills/g2
g2 skill list --scope all
g2 skill inspect g2
```

The default project scope is `.agents/skills/g2`. To choose an agent-specific path, use `--agent codex`, `--agent claude`, `--agent copilot` or `--agent cursor` before the source path; `--scope user` selects the user scope. Verify that your agent supports the selected skill dialect and location. Existing installed skill content should be reviewed before reinstallation: the installer can replace the destination. Local sources are supported; remote Git skill sources are not currently implemented. Do not pass a URL as an install source.

Use `g2 skill update g2` to update a supported local source, or `g2 skill remove g2` to remove it deliberately. No agent requires access to your private overlay or credentials merely to learn how G2 works.

## Common automation routes

| Agent task | Recommended first operation |
|---|---|
| Check a proposed ebuild | `g2 ebuild check FILE` plus repository lint |
| Extract a field | `g2 ebuild query FILE --key DESCRIPTION` |
| Verify Manifest facts | `g2 manifest verify PACKAGE_DIR` |
| Plan an ebuild update | `g2 ebuild install --dry-run --format json ...` |
| Explain a cache deferral | `g2 cache verify --mode ci --discover-masters` |
| Inspect active local overrides | `g2 masks audit --format json` |

Use the smallest operation that answers the task; do not turn a read-only review into a mutation simply because a command offers a repair flag.

## Ask for an action with a verification boundary

For a repository-only maintenance task, an appropriate agent request is:

> Inspect app-misc/example in this checkout. Identify the current version and
> relevant Manifest/metadata/cache files, plan the new candidate with G2, show
> whether the action is create/revision/unchanged and list the intended paths.
> Do not apply, push or publish until asked. Distinguish a missing master or
> unavailable native evaluation from failed validation.

Point the agent at the [package lifecycle tutorial](../package-lifecycle/),
[repository concepts](../repository-concepts/), [quality and CI](../quality-and-ci/)
and current [manual](../reference/). If you want changes rather than planning,
specify the exact intended scope and ask for the actual Git diff and test
results. For extraction scripts, use [release data extraction](../release-sources/)
and explicitly decide what to do when there are zero or multiple matching
assets. Avoid undocumented aliases or flags; read current help.
