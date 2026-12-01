"""Validate the generated documentation's local links, fragments and assets."""

from html.parser import HTMLParser
from pathlib import Path
import sys
from urllib.parse import unquote, urlsplit

DIST = Path(__file__).resolve().parent / "dist"


class Page(HTMLParser):
    def __init__(self, text):
        super().__init__()
        self.ids = set()
        self.duplicates = set()
        self.references = []
        self.feed(text)
        self.close()

    def handle_starttag(self, tag, attrs):
        for name, value in attrs:
            if not value:
                continue
            if name == "id":
                if value in self.ids:
                    self.duplicates.add(value)
                self.ids.add(value)
            elif name in ("href", "src"):
                self.references.append(value)
            elif name == "srcset":
                for candidate in value.split(","):
                    if candidate.strip():
                        self.references.append(candidate.split()[0])


def check(root):
    pages = {path: Page(path.read_text(encoding="utf-8")) for path in sorted(root.rglob("*.html"))}
    if root / "index.html" not in pages:
        raise SystemExit("Missing generated index.html. Run site/build.py first.")

    errors = []
    checked = set()
    for path, page in pages.items():
        label = path.relative_to(root)
        errors.extend(f"{label}: duplicate id {anchor!r}" for anchor in sorted(page.duplicates))
        for reference in page.references:
            url = urlsplit(reference)
            if url.scheme or url.netloc:
                continue
            target = (path.parent / unquote(url.path)).resolve() if url.path else path
            if not target.is_relative_to(root):
                errors.append(f"{label}: reference escapes the site: {reference}")
                continue
            if target.is_dir():
                target /= "index.html"
            if not target.is_file():
                errors.append(f"{label}: missing file: {reference}")
                continue
            fragment = unquote(url.fragment)
            if fragment and target in pages and fragment not in pages[target].ids:
                errors.append(f"{label}: missing fragment: {reference}")
                continue
            checked.add((target, fragment))

    if errors:
        print("\n".join(errors), file=sys.stderr)
        return 1
    print(f"Checked {len(pages)} pages and {len(checked)} local destinations.")
    return 0


if __name__ == "__main__":
    sys.exit(check(DIST))
