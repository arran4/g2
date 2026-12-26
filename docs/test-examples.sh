#!/usr/bin/env bash
# Execute documented examples against disposable data. Never edit a host overlay.
set -euo pipefail
destination=${1:?supply built documentation destination}
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

g2() { go run ./cmd/g2 "$@"; }

fixture=test-repo/app-test/masked-pkg/masked-pkg-1.0.ebuild
[[ $(g2 ebuild query "$fixture" --key DESCRIPTION) == "A test package" ]]
[[ $(g2 versions bump 1.2.3 patch) == "1.2.4" ]]
[[ $(g2 ebuild next-revision "$(dirname "$fixture")" 1.0) == "1.0-r1" ]]
g2 ebuild explain "$fixture" > "$work/explain.txt"
g2 ebuild deps "$fixture" > "$work/deps.txt"
g2 lint list --format json > "$work/lints.json"
g2 help > "$work/help.txt"
[[ $(g2 versions compare 1.2-r1 gt 1.2) == "true" ]]
[[ $(g2 layout-conf --repo test-repo repo-name get) == "test-repo" ]]
g2 package index-overlay --out-dir "$work/index" test-repo
g2 package search --path "$work/index" masked-pkg > "$work/search.txt"
grep -Fx "app-test/masked-pkg" "$work/search.txt"
grep -Fx "  Version: 1.0" "$work/search.txt"
cp -r test-repo "$work/description-overlay"
g2 pkg-desc-index generate --repo "$work/description-overlay"
g2 pkg-desc-index verify --repo "$work/description-overlay"
grep -Fx "app-test/masked-pkg 1.0: A test package" "$work/description-overlay/metadata/pkg_desc_index"

mkdir -p "$work/overlay/profiles" "$work/overlay/metadata"
printf 'example-overlay\n' > "$work/overlay/profiles/repo_name"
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

python3 - "$work" <<'PY'
import json
from pathlib import Path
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
commands = set(re.findall(r"^\s{2,}(\S+)\s{2,}", (work / "help.txt").read_text(), re.M))
manual = Path("doc/g2.1.md").read_text()
missing = commands - set(re.findall(r"^## `([\w-]+)`$", manual, re.M)) - {"dev"}
assert not missing, f"Top-level commands missing from the canonical manual: {sorted(missing)}"
PY

g2 overlay site generate --out "$destination/demo" test-repo
test -s "$destination/demo/index.html"
test -s "$destination/demo/search/index.html"
test -s "$destination/demo/packages/index.html"
