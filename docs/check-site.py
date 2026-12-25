"""Validate built documentation navigation and local links under the /g2/ Pages prefix."""
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import unquote, urljoin, urlsplit
import sys

root = Path(sys.argv[1]).resolve()
prefix = "/g2/"
required = ("index.html", "getting-started/index.html", "maintain-overlays/index.html",
            "quality-and-ci/index.html", "find-packages/index.html", "portage-config/index.html",
            "agents/index.html", "reference/index.html", "demo/index.html", "style.css", "llms.txt")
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
demo_entrypoints = [root / "demo/index.html", root / "demo/search/index.html"]
# Verify the actual documented demo entry points. The generator's other routes
# have independent known bugs (G2 #682 / broader #595); never report this as
# an all-generated-site navigation audit.
for path in pages + demo_entrypoints:
    rel = path.relative_to(root).as_posix()
    url = prefix + (rel.removesuffix("index.html") if rel.endswith("index.html") else rel)
    for link in Page(path).links:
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

reference = Page(root / "reference/index.html")
for command in ("ebuild", "manifest", "lint", "cache", "world", "skill", "versions", "layout-conf"):
    if command not in reference.ids:
        errors.append(f"Missing rendered manual heading: {command}")

if errors:
    raise SystemExit("\n".join(errors))
print(f"Verified {len(pages)} documentation pages, local links and rendered reference; also checked the two documented demo entry points. Full generator navigation is tracked separately in #682/#595.")
