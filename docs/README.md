# G2 user documentation

This directory contains the source of the [G2 documentation site](https://arran4.github.io/g2/). Hugo renders these Markdown guides and the canonical `doc/g2.1.md` directly; do not maintain a second copy of the manual.

From the repository root, using Go 1.26 or later and Hugo 0.119.0:

```sh
work=$(mktemp -d)
out="$work/g2"
hugo --config docs/hugo.toml --destination "$out" --minify --noBuildLock
bash docs/test-examples.sh "$out"
python3 docs/check-site.py "$out"
python3 -m http.server --bind 127.0.0.1 --directory "$work" 8080
```

Open `http://127.0.0.1:8080/g2/` and stop the local server with Ctrl-C. The automated link checker expects the real GitHub Pages `/g2/` URL prefix. The demo is built from the existing sample overlay, not the user's machine. The link checker validates all local links and fragments in this generated fixture and the documentation; broader site behavior for arbitrary overlays remains separate ([#595](https://github.com/arran4/g2/issues/595)).

Pull requests build and upload a review preview. To publish after merging, repository Settings → Pages → Build and deployment → Source must be **GitHub Actions**. The main-branch workflow deploys via the official Pages actions; no personal access token or branch-publishing script is needed. The repository owner must set the source once if it has not been enabled.

Keep task guides concise and link to the manual for flags. Each command family should explain why/when, inputs and options, output and exit behavior, examples, and read/write or network effects. If a contribution improves the level of detail, bring its relevant siblings or entire section to the same standard. Integrate new behavior into the existing guide/reference rather than appending a change journal. Update `doc/g2.1.md` with CLI changes and run the executable examples before changing their displayed outputs. For AI-agent operational instructions, edit `skills/g2/SKILL.md` and link to these guides instead of copying the manual.

The [repository concepts](content/repository-concepts.md), [package lifecycle](content/package-lifecycle.md), [release sources](content/release-sources.md) and [troubleshooting](content/troubleshooting.md) guides complement the command reference. Add tests for executable examples rather than hardcoding unverified output.
