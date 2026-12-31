#!/usr/bin/env bash
# Execute documented examples against disposable data. Never edit a host overlay.
set -euo pipefail
destination=${1:?supply built documentation destination}
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

go build -o "$work/g2" ./cmd/g2
g2() { "$work/g2" "$@"; }

fixture=test-repo/app-test/masked-pkg/masked-pkg-1.0.ebuild
[[ $(g2 ebuild query "$fixture" --key DESCRIPTION) == "A test package" ]]
[[ $(g2 versions bump 1.2.3 patch) == "1.2.4" ]]
[[ $(g2 versions bump 1.2.3 revision) == "1.2.3-r1" ]]
if g2 versions compare 1.2 lt 1.1 > "$work/compare.txt"; then
  echo "Expected false comparison to exit nonzero" >&2; exit 1
fi
grep -Fx false "$work/compare.txt"
[[ $(g2 ebuild next-revision "$(dirname "$fixture")" 1.0) == "1.0-r1" ]]
g2 ebuild explain "$fixture" > "$work/explain.txt"
g2 ebuild deps "$fixture" > "$work/deps.txt"
g2 lint list --format json > "$work/lints.json"
g2 help > "$work/help.txt"
g2 maintenance --help > "$work/maintenance-help.txt" 2>&1
grep -F 'Interactive Portage workflow picker' "$work/maintenance-help.txt"
if g2 maintenance </dev/null > "$work/maintenance-noninteractive.txt" 2>&1; then
  echo 'Expected maintenance without a terminal to fail' >&2; exit 1
fi
grep -F 'requires an interactive terminal' "$work/maintenance-noninteractive.txt"
[[ $(g2 versions compare 1.2-r1 gt 1.2) == "true" ]]
[[ $(g2 layout-conf --repo test-repo repo-name get) == "test-repo" ]]
g2 package index-overlay --out-dir "$work/index" test-repo
g2 package search --path "$work/index" masked-pkg > "$work/search.txt"
grep -Fx "app-test/masked-pkg" "$work/search.txt"
grep -Fx "  Version: 1.0" "$work/search.txt"
g2 package search --path "$work/index" 'category:app-test AND version:>=1.0' > "$work/query.txt"
grep -Fx 'app-test/masked-pkg' "$work/query.txt"
g2 package search --path "$work/index" 'description:"test package"' > "$work/query.txt"
grep -Fx 'app-test/masked-pkg' "$work/query.txt"
g2 package search --path "$work/index" 'category:app-test AND (version:>=1.0 OR package:other)' > "$work/query.txt"
grep -Fx 'app-test/masked-pkg' "$work/query.txt"
g2 package search --path "$work/index" 'category:app-test AND NOT masked-pkg' > "$work/query.txt"
test ! -s "$work/query.txt"
cp -r test-repo "$work/description-overlay"
g2 pkg-desc-index generate --repo "$work/description-overlay"
g2 pkg-desc-index verify --repo "$work/description-overlay"
grep -Fx "app-test/masked-pkg 1.0: A test package" "$work/description-overlay/metadata/pkg_desc_index"

mkdir -p "$work/overlay/profiles" "$work/overlay/metadata"
printf 'example-overlay\n' > "$work/overlay/profiles/repo_name"
printf 'app-misc\n' > "$work/overlay/profiles/categories"
printf 'masters =\nrepo-name = example-overlay\n' > "$work/overlay/metadata/layout.conf"
cat > "$work/example-1.2.0.ebuild" <<'EBUILD'
# Copyright 2026 Gentoo Authors
# Distributed under the terms of the GNU General Public License v2

EAPI=8
DESCRIPTION="Example package"
HOMEPAGE="https://example.org"
SRC_URI=""
LICENSE="MIT"
SLOT="0"
KEYWORDS="~amd64"
S="${WORKDIR}"
EBUILD
g2 ebuild install --repo "$work/overlay" --atom app-misc/example \
  --dry-run --format json "$work/example-1.2.0.ebuild" > "$work/install.json"
test ! -e "$work/overlay/app-misc"
test ! -e "$work/overlay/metadata/md5-cache"

# The actual apply, no-op and revised ebuild from the lifecycle walkthrough.
g2 ebuild install --repo "$work/overlay" --atom app-misc/example \
  --format json "$work/example-1.2.0.ebuild" > "$work/applied.json"
test -f "$work/overlay/app-misc/example/example-1.2.0.ebuild"
test -f "$work/overlay/metadata/md5-cache/app-misc/example-1.2.0"
g2 ebuild install --repo "$work/overlay" --atom app-misc/example \
  --format json "$work/example-1.2.0.ebuild" > "$work/unchanged.json"
sed -i 's/Example package/Example packaging revision/' "$work/example-1.2.0.ebuild"
g2 ebuild install --repo "$work/overlay" --atom app-misc/example \
  --dry-run --format json "$work/example-1.2.0.ebuild" > "$work/revision-plan.json"
test ! -e "$work/overlay/app-misc/example/example-1.2.0-r1.ebuild"
g2 ebuild install --repo "$work/overlay" --atom app-misc/example \
  --format json "$work/example-1.2.0.ebuild" > "$work/revised.json"
test -f "$work/overlay/app-misc/example/example-1.2.0.ebuild"
test -f "$work/overlay/app-misc/example/example-1.2.0-r1.ebuild"
test -f "$work/overlay/metadata/md5-cache/app-misc/example-1.2.0-r1"
g2 metadata -longdescription "A local tutorial package" "$work/overlay/app-misc/example/metadata.xml"
g2 manifest verify --format json "$work/overlay/app-misc/example" > "$work/manifest.json"
g2 cache verify --repo "$work/overlay" --mode strict
cache_dir="$work/overlay/metadata/md5-cache/app-misc"
cp "$cache_dir/example-1.2.0" "$work/retained-cache"
printf 'old metadata\n' > "$cache_dir/example-1.1.0"
printf 'sibling metadata\n' > "$cache_dir/example-other-1.0"
g2 cache clean --repo "$work/overlay" --dry-run app-misc/example
test -f "$cache_dir/example-1.1.0"
g2 cache clean --repo "$work/overlay" app-misc/example
test ! -e "$cache_dir/example-1.1.0"
cmp "$cache_dir/example-1.2.0" "$work/retained-cache"
grep -Fx 'sibling metadata' "$cache_dir/example-other-1.0"
rm "$cache_dir/example-other-1.0"
g2 pkg-desc-index generate --repo "$work/overlay"
g2 pkg-desc-index verify --repo "$work/overlay"
g2 package index-overlay --out-dir "$work/lifecycle-index" "$work/overlay"
g2 package search --path "$work/lifecycle-index" 'category:app-misc AND version:>=1.2.0' > "$work/lifecycle-search.txt"
grep -Fx 'app-misc/example' "$work/lifecycle-search.txt"

# Host configuration examples must only operate on disposable copies.
printf '[example-overlay]\nlocation = /tmp/example-overlay\n' > "$work/repos.conf"
printf 'ACCEPT_KEYWORDS="~amd64"\n' > "$work/make.conf"
printf 'app-misc/example\n' > "$work/world"
g2 repos-conf --location "$work/repos.conf" list > "$work/repos.txt"
grep -F 'Section: example-overlay' "$work/repos.txt"
[[ $(g2 make-conf --location "$work/make.conf" ACCEPT_KEYWORDS) == '~amd64' ]]
g2 world --location "$work/world" disable app-misc/example
grep -Fx '# app-misc/example' "$work/world"
g2 world --location "$work/world" enable app-misc/example
grep -Fx 'app-misc/example' "$work/world"

python3 - "$work" <<'PY'
import json
from pathlib import Path
from xml.etree import ElementTree
import http.server
import io
import tarfile
import subprocess
import threading
import re
import sys
work = Path(sys.argv[1])
rules = json.loads((work / "lints.json").read_text())
assert any(r["id"] == "AbsoluteSymlink" and r["title"] == "Absolute symbolic link targets" for r in rules)
result = json.loads((work / "install.json").read_text())
assert result["action"] == "create" and result["target_version"] == "1.2.0"
assert result["validation_status"] == "passed"
assert result["apply_report"]["dry_run"] and not result["apply_report"]["dirty"]
assert {op["kind"] for op in result["apply_report"]["pending"]} == {"ebuild", "cache"}
for name, action, version, dry in (
    ("applied", "create", "1.2.0", False),
    ("unchanged", "unchanged", "1.2.0", False),
    ("revision-plan", "revision", "1.2.0-r1", True),
    ("revised", "revision", "1.2.0-r1", False),
):
    result = json.loads((work / f"{name}.json").read_text())
    assert result["action"] == action and result["target_version"] == version
    assert result["apply_report"]["dry_run"] is dry
    assert not result["apply_report"]["dirty"]
assert json.loads((work / "manifest.json").read_text())[0]["status"] == "verified"
metadata = ElementTree.parse(work / "overlay/app-misc/example/metadata.xml")
assert metadata.findtext("longdescription") == "A local tutorial package"

# A local immutable release response tests the exact pipeline examples, without
# depending on a third-party web page or leaving a server running.
payload = b'[{"tag_name":"v1.2.3","assets":[{"name":"example-1.2.3-linux-amd64.tar.gz"},{"name":"example-1.2.3-linux-arm64.tar.gz"}]}]'
buffer = io.BytesIO()
with tarfile.open(fileobj=buffer, mode="w:gz") as tar:
    data = b"sample data\n"
    info = tarfile.TarInfo("README.txt")
    info.size = len(data)
    tar.addfile(info, io.BytesIO(data))
archive = buffer.getvalue()
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        body = archive if self.path.endswith(".tar.gz") else payload
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    def log_message(self, *_):
        pass

server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
thread = threading.Thread(target=server.serve_forever, daemon=True)
thread.start()
try:
    base = f"http://127.0.0.1:{server.server_port}"
    def run(*args):
        return subprocess.run([str(work / "g2"), "pipeline", *args],
                              text=True, capture_output=True, timeout=10)
    result = run(f"get({base}/releases.json) | json(0.tag_name) | trim | exactly_one")
    assert result.returncode == 0 and result.stdout.strip() == "v1.2.3", result
    result = run(f"get({base}/releases.json) | json(0.assets.0.name) | regex(example-(.*)-linux-amd64[.]tar[.]gz) | exactly_one")
    assert result.returncode == 0 and result.stdout.strip() == "1.2.3", result
    result = run("-s", f"BASE={base}", "get(${BASE}/releases.json) | json(0.tag_name) | exactly_one")
    assert result.returncode == 0 and result.stdout.strip() == "v1.2.3", result
    result = run(f"get({base}/releases.json) | json(0.tag_name) | regex(impossible-match) | exactly_one")
    assert result.returncode != 0 and not result.stdout.strip(), result

    # Real archive verification: failed coverage check must not write;
    # upsert records exact bytes; later changed bytes fail without rewriting.
    package = work / "distfile-fixture" / "example"
    package.mkdir(parents=True)
    url = f"{base}/example-1.2.3.tar.gz"
    (package / "example-1.2.3.ebuild").write_text(
        f'EAPI=8\nDESCRIPTION="Sample"\nSRC_URI="{url}"\nSLOT="0"\n')
    def manifest(*args):
        return subprocess.run([str(work / "g2"), "manifest", *args],
                              text=True, capture_output=True, timeout=10)
    result = manifest("verify", "--format", "json", str(package))
    assert result.returncode != 0 and not (package / "Manifest").exists(), result
    assert json.loads(result.stdout)[0]["result"]["missing"][0]["Filename"] == "example-1.2.3.tar.gz"
    result = manifest("upsert-from-url", url, "example-1.2.3.tar.gz", str(package))
    assert result.returncode == 0, result
    saved = (package / "Manifest").read_bytes()
    result = manifest("verify", "--check", "content", "--format", "json", str(package))
    assert result.returncode == 0, result
    record = json.loads(result.stdout)[0]
    assert record["status"] == "verified" and not record["result"]["modified"]
    expected = record["result"]["manifest"]["Entries"][0]
    assert expected["Size"] == len(archive)
    import hashlib
    assert {h["Type"]: h["Value"] for h in expected["Hashes"]} == {
        "BLAKE2B": hashlib.blake2b(archive).hexdigest(),
        "SHA512": hashlib.sha512(archive).hexdigest(),
    }
    archive += b"changed"
    result = manifest("verify", "--check", "content", "--format", "json", str(package))
    assert result.returncode != 0 and (package / "Manifest").read_bytes() == saved, result
finally:
    server.shutdown()
    server.server_close()
    thread.join()

commands = set(re.findall(r"^\s{2,}(\S+)\s{2,}", (work / "help.txt").read_text(), re.M))
manual = Path("doc/g2.1.md").read_text()
missing = commands - set(re.findall(r"^## `([\w-]+)`$", manual, re.M)) - {"dev"}
assert not missing, f"Top-level commands missing from the canonical manual: {sorted(missing)}"
PY

g2 overlay site generate --out "$destination/demo" test-repo
test -s "$destination/demo/index.html"
test -s "$destination/demo/search/index.html"
test -s "$destination/demo/packages/index.html"
