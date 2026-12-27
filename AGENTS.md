# g2 Agent Instructions

## CLI and documentation

- Run and inspect the actual CLI with `go run ./cmd/g2 ...` rather than building a temporary binary or trusting stale documentation.
- Update `doc/g2.1.md` (canonical man-page source) and `readme.md` for command and feature changes. Local developer utilities under `g2 dev` (e.g. `update-txtar-tests`) need not appear in the README.
- Maintain user-facing documentation in `docs/content/` and the canonical manual. Describe why/when to use each command, inputs/options, output and exit behavior, examples, side effects and limitations. When a change establishes a deeper documentation standard for one command, bring its relevant sibling commands or whole section to that standard; do not append a one-off developer journal entry. Prefer shared canonical references and runnable examples rather than duplicate manuals or speculative unreleased flags. Run the documentation example and link checks for affected sections.
- Write precise, factual, reference-oriented man pages with conventional Unix sections (NAME, SYNOPSIS, DESCRIPTION, OPTIONS, FILES, ENVIRONMENT, EXAMPLES, EXIT STATUS, SEE ALSO where applicable). Let lookup needs determine length; split only to improve navigation or maintenance. Do not commit generated `md2man` output.
- Keep generic templates and generated sites overlay-neutral: derive remote URLs and repository/policy links from variables or configuration, not hardcoded Gentoo links.
- Preview generated sites over HTTP: `file://` does not resolve directory URLs to `index.html`. Use `python3 -m http.server -d <output_dir>` or `go run ./cmd/g2 site serve -port 8080`.
- Treat generated output as reproducible: update its source template, verify and inspect the exact output, and do not hand-edit generated READMEs.

## Code and side effects

- Wrap errors only for useful context or caller-relevant classification; preserve identity with `%w` when required by `errors.Is`/`errors.As`. Log actionable operation/path context and intentional skips at the command boundary, not the same returned error repeatedly.
- Dry runs and verification without write flags must not mutate user state, tracked templates or destination overlays. Render and compare separately in temporary storage; apply only in explicit write modes (e.g. manifest verification `--fix` or `--clean`).
- Apply dependency injection to all new and materially changed code. Resolve environment, working directory and process streams at application boundaries. Pass values, `io.Reader`/`io.Writer`, `fs.FS` or narrow consumer-owned write interfaces as needed; reuse existing adapters, preserve public APIs (compatible optional dependencies where appropriate), and avoid broad wrappers or mutable global test hooks.

## Tests

- Keep fixtures small, named, deterministic and readable. Prefer literals, `fstest.MapFS` or txtar; place necessary on-disk fixtures in `testdata/`. Anonymize people and use example domains instead of real email addresses.
- For serialized, generated or rendered text, prefer txtar input and complete expected-output members over substring assertions. Compare exact content (including whitespace), account only for the fixture format's framing, and show a useful line diff when it differs. Use substring assertions only when substring presence is itself the intended behavior.
- Keep generated test output in test-owned temporary or git-ignored paths; never commit it. Update golden fixtures only via an explicit update operation.
- Retain focused real Gentoo/Portage/filesystem integration tests for native semantics, permissions, atomic writes and on-disk layout. Use `t.TempDir()` for OS contracts and `t.Setenv()` for actual environment wiring; do not mutate process globals in parallel tests.
- Cover every changed side-effect boundary with meaningful positive and negative/failure-injection tests. For migration PRs report baseline/resulting coverage and new scenarios without weakening tests or inflating metrics.

## Engineering references

Use the [suggested coding standards](https://arran4.github.io/blog/post/2026/055-suggested-coding-standards-for-repositories-and-agents/) selectively; these project-specific rules take precedence. See [filesystem fixtures](https://arran4.github.io/blog/post/2026/033-testing-fs-with-mapfs-mockfs/), [process-state dependencies](https://arran4.github.io/blog/post/2026/053-go-tests-treat-process-state-time-and-standard-io-as-dependencies/) and [environment injection](https://arran4.github.io/blog/post/2026/054-stop-rebuilding-xdg-directories-in-go-tests/).

Inspect implementation and tests before claiming a fix; distinguish verified gaps from hypotheses. Record engineering-audit findings and existing issue overlap in [#577](https://github.com/arran4/g2/issues/577); instruction changes alone do not complete the audit. Broader fixture/process-state cleanup: #572; legacy dependency-injection migration: [#646](https://github.com/arran4/g2/issues/646). Do not merge automatically.
