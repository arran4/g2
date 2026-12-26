---
title: "Extract upstream release data"
description: "Use the pipeline language to select releases and archive names from JSON, HTML, RSS and Atom, with strict cardinality."
weight: 35
---

Package automation often needs one version string or a particular asset URL
from an upstream release feed. G2's `pipeline` command extracts data with a
declarative chain of operators, rather than requiring an embedded script or
shell evaluation. It does not generate or publish an ebuild itself.

## Try a predictable local example

Create a miniature upstream release API served by a local HTTP server.
These example names and addresses are fictional and are never downloaded from
a real upstream. In one terminal:

```sh
fixture=$(mktemp -d)
cat > "$fixture/releases.json" <<'JSON'
[{"tag_name":"v1.2.3","assets":[
  {"name":"example-1.2.3-linux-amd64.tar.gz"},
  {"name":"example-1.2.3-linux-arm64.tar.gz"}
]}]
JSON
printf 'sample data\n' > "$fixture/README.txt"
tar -czf "$fixture/example-1.2.3.tar.gz" -C "$fixture" README.txt
python3 -m http.server --bind 127.0.0.1 --directory "$fixture" 8080
```

In a second terminal, run:

```sh
g2 pipeline 'get(http://127.0.0.1:8080/releases.json) | json(0.tag_name) | trim | exactly_one'
g2 pipeline 'get(http://127.0.0.1:8080/releases.json) | json(0.assets.0.name) | regex(example-(.*)-linux-amd64[.]tar[.]gz) | exactly_one'
```

Expected output, one line per command:

```text
v1.2.3
1.2.3
```

Both commands read HTTP resources and write results to stdout, not to the repository. Keep the server running for the next exercise, or stop it with Ctrl-C if you are finished.

## Build an extraction one stage at a time

| Stage | Typical operators | Result |
|---|---|---|
| Fetch | `get(url)` | Response text; network access |
| Parse | `json(path)`, `xml`, `rss`, `atom`, `html_links` | Selected value or list |
| Select | `xpath(query)`, `regex(pattern)`, `link` | Matching values |
| Normalize | `trim`, `replace('old', 'new')`, `url.basename` | Transformed value |
| Enforce | `exactly_one`, `first`, `last` | Deliberate result selection |

The first capture group of a matching regular expression is returned when
present. `html_links` resolves links relative to the initial URL. JSON path
components separated by dots include numeric array indices. An explicit
`first` or `last` chooses by the supplied data's order, not Gentoo version
ordering; establish the publisher's ordering contract before relying on it.

Supply variable substitutions using the `-s` flag and a single-quoted
expression so that your shell does not expand G2's variables first:

```sh
g2 pipeline -s BASE=http://127.0.0.1:8080 \
  'get(${BASE}/releases.json) | json(0.tag_name) | exactly_one'
```

The command reports an error when a required substitution is missing. Avoid
placing secrets in URLs or command-line expressions.

## Use strict cardinality before accepting a release

A raw filter may match no assets or more than one. Without a strict selector,
zero results can exit successfully with empty output; multiple results are
printed one per line. That is appropriate when discovering candidates, but
not when a packaging job expects one new version or one source archive.

Use `exactly_one` when you genuinely expect a unique result. It rejects zero,
blank or multiple results. Valid scalars such as `0` and `false` are not empty.
Do not hide an ambiguous match with `first` only to make CI green. Diagnose by
running the earlier stages, then tighten the selector.

A release URL is still untrusted input: confirm host, version and file name,
verify distfile content and publisher provenance, and use the
[package lifecycle](../package-lifecycle/) to prepare a scoped update.
An extracted version is neither proof of a successful release nor permission
to publish. The [pipeline reference](../reference/#pipeline) describes every
operator; [troubleshooting](../troubleshooting/) explains missing and failed
results.

## Exercise: verify a real archive against a Manifest

With the same local server running (restart it if necessary), create a second
disposable recipe whose source points at the fixture archive:

```sh
work=$(mktemp -d)
package="$work/example"
mkdir "$package"
cat > "$package/example-1.2.3.ebuild" <<'EBUILD'
EAPI=8
DESCRIPTION="Sample"
SRC_URI="http://127.0.0.1:8080/example-1.2.3.tar.gz"
SLOT="0"
EBUILD
g2 manifest verify --format json "$package"
```

The first verification fails deliberately with a missing required DIST
entry. It has not written a Manifest. Supply the known archive directly:

```sh
g2 manifest upsert-from-url http://127.0.0.1:8080/example-1.2.3.tar.gz \
  example-1.2.3.tar.gz "$package"
cat "$package/Manifest"
g2 manifest verify --check content --format json "$package"
```

The Manifest is a real record with the filename, byte count, BLAKE2B and
SHA512 hashes. Its shape is shown below; the number and hashes depend on the
archive you made.

```text
DIST example-1.2.3.tar.gz <bytes> BLAKE2B <128 hex digits> SHA512 <128 hex digits>
```

Content verification downloads those bytes again and reports
`status: verified`, `check: content`, and `modified: false`. If served
bytes change, the same verification fails rather than rewriting the checksum
record. Investigate that discrepancy before considering an intentional
`--fix`; a changed archive at an established URL can represent republishing,
corruption or a compromised source.

Stop the local server with Ctrl-C. For a real package, use the actual trusted
source URL and the verified artifact; see [Manifest maintenance](../maintain-overlays/#verify-archives-before-repair).
