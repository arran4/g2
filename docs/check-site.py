"""Validate built documentation navigation and local links under the /g2/ Pages prefix."""
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import unquote, urljoin, urlsplit
import sys

root = Path(sys.argv[1]).resolve()
prefix = "/g2/"
required = ("index.html", "getting-started/index.html", "maintain-overlays/index.html",
            "quality-and-ci/index.html", "find-packages/index.html", "portage-config/index.html",
            "agents/index.html", "reference/index.html", "demo/index.html", "style.css", "llms.txt",
            "repository-concepts/index.html", "package-lifecycle/index.html",
            "release-sources/index.html", "troubleshooting/index.html")
for path in required:
    assert (root / path).is_file(), f"Missing output: {path}"


class Page(HTMLParser):
    def __init__(self, path):
        super().__init__(convert_charrefs=True)
        self.ids = set()
        self.links = []
        self.feed(path.read_text())

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if "id" in attrs:
            self.ids.add(attrs["id"])
        for name in ("href", "src"):
            if attrs.get(name):
                self.links.append(attrs[name])


pages = [p for p in root.rglob("*.html") if "demo" not in p.relative_to(root).parts]
errors = []
demo_pages = sorted((root / "demo").rglob("*.html"))
assert demo_pages, "No generated overlay HTML"
# Check the entire generated fixture, not only its declared entry points.
# This cannot guarantee navigation for every possible overlay.
for path in pages + demo_pages:
    rel = path.relative_to(root).as_posix()
    url = prefix + (rel.removesuffix("index.html") if rel.endswith("index.html") else rel)
    page = Page(path)
    if path in pages and "https://pkg.go.dev/github.com/arran4/g2" not in page.links:
        errors.append(f"{rel}: missing Go package API reference link")
    for link in page.links:
        raw = urlsplit(link)
        if raw.scheme or raw.netloc:
            continue
        target = urlsplit(urljoin(url, link))
        if not target.path.startswith(prefix):
            errors.append(f"{rel}: link escapes project prefix: {link}")
            continue
        file = root / unquote(target.path.removeprefix(prefix))
        if file.is_dir():
            file /= "index.html"
        if not file.is_file():
            errors.append(f"{rel}: missing link target: {link}")
        elif target.fragment and file.suffix == ".html":
            if unquote(target.fragment) not in Page(file).ids:
                errors.append(f"{rel}: missing fragment: {link}")

if "https://pkg.go.dev/github.com/arran4/g2" not in (root / "llms.txt").read_text():
    errors.append("llms.txt: missing Go package API reference link")

reference = Page(root / "reference/index.html")
for command in ("ebuild", "manifest", "lint", "cache", "world", "maintenance", "skill", "versions", "layout-conf"):
    if command not in reference.ids:
        errors.append(f"Missing rendered manual heading: {command}")

if errors:
    raise SystemExit("\n".join(errors))
print(f"Verified {len(pages)} documentation pages and {len(demo_pages)} generated fixture pages, local links, fragments and rendered reference.")
