"""Render the Faultline documentation as static HTML."""

from html import escape
from html.parser import HTMLParser
import json
from pathlib import Path
import posixpath
import re
from shutil import copyfile
import unicodedata
from urllib.parse import quote, unquote, urlsplit

from markdown_it import MarkdownIt

SITE = Path(__file__).resolve().parent
ROOT = SITE.parent
DIST = SITE / "dist"
REPO = "https://github.com/orivstelq/faultline"
README = "README.md"
ARCH = "docs/architecture.md"
REPORT = "docs/reporting.md"
RELEASE = "docs/release.md"

NAVIGATION = {
    "Get started": {
        "installation": "Installation",
        "quickstart": "Quickstart",
    },
    "Reference": {
        "scenarios": "Scenario configuration",
        "cli": "CLI commands and flags",
        "scheduling": "Scheduling and concurrency",
        "assertions": "State assertions",
        "reports": "JSON reports",
        "replay": "Deterministic replay",
        "inspector": "Local report inspector",
    },
    "Project": {
        "architecture": "Architecture and limitations",
        "security": "Security",
        "release": "Release verification",
        "contributing": "Contributing",
    },
}
TITLES = {slug: title for group in NAVIGATION.values() for slug, title in group.items()}
EXAMPLES = {
    "concurrent-duplicate.yaml": "Concurrent duplicates",
    "sequential-race.yaml": "Sequential control",
    "seeded-delays.yaml": "Seeded delays",
    "reordered-events.yaml": "Reordered events",
    "duplicate-buggy.yaml": "Duplicate delivery, buggy backend",
    "duplicate-fixed.yaml": "Duplicate delivery, fixed backend",
}
DOWNLOADS = {
    *[f"examples/{name}" for name in EXAMPLES],
    "docs/report-example.json",
    "docs/report-schema-v1.json",
    "LICENSE",
}


def section(source, heading):
    """Extract a Markdown introduction, a named H2 section, or an entire page."""
    text = (ROOT / source).read_text(encoding="utf-8")
    boundaries = list(re.finditer(r"^## (.+)$", text, re.MULTILINE))
    if heading == "":
        end = boundaries[0].start() if boundaries else len(text)
        return text[text.index("\n") + 1:end]
    if heading is None:
        return text.split("\n", 1)[1]
    for index, match in enumerate(boundaries):
        if match[1] == heading:
            end = boundaries[index + 1].start() if index + 1 < len(boundaries) else len(text)
            return text[match.start():end]
    raise ValueError(f"Missing section in {source}: {heading}")


def slugify(name):
    normalized = unicodedata.normalize("NFKC", name).lower()
    return re.sub(r"[^\w-]", "", re.sub(r"\s+", "-", normalized))


def target(source, fragment):
    pages = {
        README: {
            "repository-checkout": "quickstart",
            "try-concurrent-duplicate-delivery": "quickstart",
            "try-duplicate-delivery": "quickstart",
            "exit-codes": "cli",
            "json-reports-and-replay": "replay",
            "inspect-a-report-locally": "inspector",
        },
        ARCH: {
            "scenario-version-1": "scenarios",
            "planning-delivery-and-reporting": "scheduling",
            "verification": "assertions",
            "": "architecture",
        },
        REPORT: {"replay": "replay", "": "reports"},
        RELEASE: {"": "release"},
        "docs/standalone-quickstart.md": {"": "standalone"},
        "SECURITY.md": {"": "security"},
        "CONTRIBUTING.md": {"": "contributing"},
    }
    if source in DOWNLOADS:
        return source
    if source == ARCH and fragment == "local-report-inspector":
        return doc("inspector") + "#inspector-architecture"
    if source in pages:
        page = pages[source].get(fragment, pages[source].get(""))
        if page:
            return doc(page)
    if source == README and not fragment:
        return "index.html"
    if (ROOT / source).is_file():
        return f"{REPO}/blob/main/{quote(source)}"
    raise ValueError(f"Unknown documentation link: {source}")


def relative(page, url):
    parsed = urlsplit(url)
    if parsed.scheme or parsed.netloc:
        return url
    if not parsed.path:
        return url
    destination = posixpath.relpath(parsed.path, posixpath.dirname(page) or ".")
    return destination + (f"#{parsed.fragment}" if parsed.fragment else "")


def markdown(page, source, text):
    md = MarkdownIt("commonmark", {"html": False}).enable("table")
    tokens = md.parse(text)
    for index, token in enumerate(tokens):
        if token.type == "heading_open":
            children = tokens[index + 1].children
            token.attrSet("id", slugify("".join(child.content for child in children)))
        if token.type == "table_open":
            token.attrSet("class", "reference-table")
        if token.type == "th_open":
            token.attrSet("scope", "col")
        for child in token.children or []:
            if child.type != "link_open":
                continue
            url = urlsplit(child.attrGet("href"))
            if url.scheme or url.netloc:
                continue
            if not url.path:
                continue
            linked_source = posixpath.normpath(posixpath.join(posixpath.dirname(source), unquote(url.path)))
            destination = target(linked_source, url.fragment)
            if url.fragment and "#" not in destination:
                destination += f"#{url.fragment}"
            child.attrSet("href", relative(page, destination))
            if linked_source in DOWNLOADS and linked_source.startswith("examples/"):
                child.attrSet("download", "")

    fence = md.renderer.rules["fence"]
    md.renderer.rules["fence"] = lambda *args: fence(*args).replace(
        "<pre>", '<pre class="scroll" tabindex="0">', 1
    )
    return md.renderer.render(tokens, md.options, {})


def excerpt(page, source, heading=None):
    text = section(source, heading)
    if source == README and heading == "Repository checkout":
        text = text.replace("The examples in the rest of this README", "These examples")
    if source == ARCH and heading == "Local report inspector":
        text = text.replace("## Local report inspector", "## Inspector architecture", 1)
    return markdown(page, source, text)


def content(page, name):
    source = f"site/content/{name}.md"
    return markdown(page, source, (ROOT / source).read_text(encoding="utf-8"))


def doc(slug):
    return f"docs/{slug}.html"


def a(page, href, label, *, current=False, download=False):
    active = ' aria-current="page"' if current else ""
    downloadable = " download" if download else ""
    return f'<a href="{escape(relative(page, href), quote=True)}"{active}{downloadable}>{escape(label)}</a>'


def nav_groups(page, navigation=NAVIGATION, *, heading="p"):
    return "".join(
        f'<div class="nav-group"><{heading}>{escape(label)}</{heading}><ul>'
        + "".join(f'<li>{a(page, doc(slug), title, current=doc(slug) == page)}</li>' for slug, title in group.items())
        + '</ul></div>'
        for label, group in navigation.items()
    )


class SectionHeadings(HTMLParser):
    def __init__(self):
        super().__init__()
        self.headings = []
        self.anchor = None
        self.text = []

    def handle_starttag(self, tag, attrs):
        if tag == "h2":
            self.anchor = dict(attrs).get("id")
            self.text = []

    def handle_data(self, data):
        if self.anchor:
            self.text.append(data)

    def handle_endtag(self, tag):
        if tag == "h2" and self.anchor:
            self.headings.append((self.anchor, "".join(self.text)))
            self.anchor = None


def section_navigation(page, body):
    outline = SectionHeadings()
    outline.feed(body)
    outline.close()
    if len(outline.headings) < 2:
        return ""
    links = "".join(f'<li>{a(page, "#" + anchor, title)}</li>' for anchor, title in outline.headings)
    return f'<nav class="section-nav" aria-label="On this page"><p>On this page</p><ul>{links}</ul></nav>'


def layout(page, title, body, version, *, documentation=False, description=""):
    def asset(name):
        return relative(page, f"assets/{name}")

    def brand(name, width, height):
        return (
            f'<picture><source media="(prefers-color-scheme: dark)" srcset="{asset(name + "-light.svg")}">'
            f'<img src="{asset(name + "-dark.svg")}" alt="" width="{width}" height="{height}"></picture>'
        )

    stylesheet = asset("site.css")
    home_current = ' aria-current="page"' if page == "index.html" else ""
    meta = f'  <meta name="description" content="{escape(description, quote=True)}">\n' if description else ""
    if documentation:
        groups = nav_groups(page)
        body = f"""
<div class="docs-layout frame">
  <details class="mobile-nav"><summary>Documentation contents</summary>
    <nav aria-label="Documentation contents">{groups}</nav>
  </details>
  <nav class="side-nav" aria-label="Documentation">{groups}</nav>
  <main id="main" tabindex="-1" class="article">
    <h1>{escape(title)}</h1>
    {section_navigation(page, body)}{body}
  </main>
</div>"""
    return f"""<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="color-scheme" content="light dark">
{meta}  <title>{escape(title)} · Faultline</title>
  <link rel="icon" type="image/png" sizes="16x16" href="{asset("favicon-16.png")}">
  <link rel="icon" type="image/png" sizes="32x32" href="{asset("favicon-32.png")}">
  <link rel="icon" type="image/svg+xml" href="{asset("favicon.svg")}">
  <link rel="stylesheet" href="{stylesheet}">
</head>
<body>
<a class="skip" href="#main">Skip to content</a>
<header class="site-header">
  <div class="frame header-inner">
    <a class="wordmark" href="{relative(page, 'index.html')}" aria-label="Faultline home"{home_current}>{brand("wordmark", 126, 25)}</a>
    <nav class="global-nav" aria-label="Main">
      {a(page, doc("index"), "Documentation", current=page == doc("index"))}
      {a(page, doc("installation"), "Installation", current=page == doc("installation"))}
      {a(page, REPO, "GitHub")}
    </nav>
    <span class="version">{escape(version)}</span>
  </div>
</header>
{body}
<footer class="site-footer">
  <div class="frame footer-inner">
    {brand("mark", 20, 20)}
    {a(page, "LICENSE", "Apache License 2.0")}
  </div>
</footer>
</body>
</html>
"""


def output(text):
    return f'<pre class="scroll" tabindex="0"><code>{escape(text.rstrip())}</code></pre>'


def home(evidence):
    page = "index.html"
    scenario = evidence["scenario"]
    command = f"./faultline run {scenario}"
    blocks, screenshots = [], []
    for run in evidence["runs"]:
        mode = run["mode"]
        title = "Buggy backend" if mode == "race-buggy" else "Fixed backend"
        status = run["verdict"]
        clip = "\n".join(line for line in run["stdout"].splitlines()
                         if line.partition(" ")[0] in {"execution", "client", "verification"})
        orders = f'{run["orders"]} {"order" if run["orders"] == 1 else "orders"}'
        blocks.append(f"""
      <section class="run" aria-label="{title}">
        <div class="run-heading"><h3>{title}</h3><code>{escape(mode)}</code></div>
        <div class="run-result">
          <span>{run["events"]} events · {orders}</span>
          <span class="result-code"><strong class="{status.lower()}">{status}</strong> · exit {run["exit_code"]}</span>
        </div>
        <pre class="excerpt"><code>{escape(clip)}</code></pre>
        <details class="run-details"><summary>Full CLI output</summary>
          {output(run["stdout"])}
        </details>
      </section>""")
        description = (
            "Faultline inspector showing two overlapping client deliveries and "
            f'a {status} verification verdict for the {title.lower()}.'
        )
        image = f"assets/{mode}.png"
        screenshots.append(f"""
      <figure>
        <img src="{image}" width="2000" height="640" alt="{description}">
        <figcaption>
          <span>{title} · <code>{status}</code></span>
          <a href="{image}" aria-label="View full-size screenshot of the {title.lower()}">View full size</a>
        </figcaption>
      </figure>""")
    return f"""
<main id="main" class="frame home" tabindex="-1">
  <section class="intro">
    <h1>Reliability testing for event-driven backends.</h1>
    <p>Faultline schedules HTTP deliveries to a local service and checks the resulting state.
      Use it to test duplicate events, delivery order, and concurrency.</p>
    <p class="primary-action">{a(page, doc("quickstart"), "Quickstart")}</p>
  </section>

  <section class="demo" aria-labelledby="duplicate-delivery">
    <div class="section-heading">
      <h2 id="duplicate-delivery">Concurrent duplicate delivery</h2>
      {a(page, scenario, "Download scenario YAML", download=True)}
    </div>
    <pre class="command"><code>{escape(command)}</code></pre>
    <div class="comparison">{"".join(blocks)}
    </div>
    <p class="demo-note">Both backends return successful HTTP responses for both deliveries.
      The state assertion checks whether those two deliveries created exactly one order.</p>
  </section>

  <nav class="start-links" aria-label="Getting started">
    {a(page, doc("installation"), "Installation")}
    {a(page, doc("index"), "Technical documentation")}
  </nav>

  <section class="inspector" aria-labelledby="report-inspector">
    <div class="section-heading">
      <h2 id="report-inspector">Local report inspector</h2>
      {a(page, doc("inspector"), "Inspector documentation")}
    </div>
    <p>Inspect the same runs with <code>faultline ui</code>. The timeline shows client dispatch and completion.</p>
    <div class="comparison screenshots">{"".join(screenshots)}
    </div>
  </section>
</main>
"""


def write(page, html):
    destination = DIST / page
    destination.parent.mkdir(parents=True, exist_ok=True)
    destination.write_text(html, encoding="utf-8")


def main():
    evidence = json.loads((SITE / "demo/capture.json").read_text(encoding="utf-8"))
    version = (ROOT / "internal/buildinfo/VERSION").read_text(encoding="utf-8").strip()
    heading = re.search(rf"^## {re.escape(version)} \(([^)]+)\)$",
                        (ROOT / "CHANGELOG.md").read_text(encoding="utf-8"), re.MULTILINE)
    if not heading or evidence["version"] != version:
        raise ValueError("Update the release label and demo capture for the current CLI version")
    release_label = f'v{version} {heading[1]}'

    write("index.html", layout("index.html", "Reliability testing for event-driven backends", home(evidence),
                              release_label, description="Faultline schedules local HTTP deliveries and checks business state."))

    for name in (*TITLES, "index", "standalone"):
        page = doc(name)
        if name == "index":
            title = "Documentation"
            groups = {label: group for label, group in NAVIGATION.items() if label != "Get started"}
            body = (
                f'<p>Start with {a(page, doc("installation"), "installation")}, then run the concurrent '
                f'duplicate scenario in the {a(page, doc("quickstart"), "quickstart")}.</p>'
                f'<div class="docs-index">{nav_groups(page, groups, heading="h2")}</div>'
            )
        elif name == "standalone":
            title = "Standalone archive quickstart"
            body = excerpt(page, "docs/standalone-quickstart.md")
        else:
            title = TITLES[name]
            body = documentation(name, page, evidence)
        write(page, layout(page, title, body, release_label, documentation=True))

    assets = ["site.css", "mark-dark.svg", "mark-light.svg", "wordmark-dark.svg",
              "wordmark-light.svg", "favicon.svg", "favicon-16.png", "favicon-32.png",
              "race-buggy.png", "race-fixed.png"]
    for path in (*DOWNLOADS, *(f"assets/{name}" for name in assets)):
        destination = DIST / path
        destination.parent.mkdir(parents=True, exist_ok=True)
        copyfile((SITE if path.startswith("assets/") else ROOT) / path, destination)


def documentation(name, page, evidence):
    excerpts = {
        "installation": [(RELEASE, "macOS source installation")],
        "quickstart": [(README, "Repository checkout"),
                       (README, "Try concurrent duplicate delivery"), (README, "Try duplicate delivery")],
        "scenarios": [(ARCH, "Scenario version 1")],
        "cli": [(README, "Exit codes")],
        "scheduling": [(ARCH, "Planning, delivery, and reporting")],
        "assertions": [(ARCH, "Verification")],
        "reports": [(REPORT, ""), (REPORT, "JSON schema v1")],
        "replay": [(REPORT, "Replay"), (README, "JSON reports and replay")],
        "inspector": [(README, "Inspect a report locally"), (ARCH, "Local report inspector")],
        "architecture": [(ARCH, ""), (ARCH, "Target policy"), (ARCH, "Demo backend")],
        "security": [("SECURITY.md", None)],
        "release": [(RELEASE, "Verify and use a standalone archive"), (RELEASE, "Build and verify a candidate")],
        "contributing": [("CONTRIBUTING.md", None)],
    }
    body = "".join(excerpt(page, source, heading) for source, heading in excerpts[name])
    if name in ("installation", "cli", "release"):
        body = content(page, name) + body
    if name == "cli":
        body = output(evidence["help"]) + body
    if name == "quickstart":
        body += content(page, "quickstart")
    if name == "scenarios":
        links = "".join(f'<li>{a(page, f"examples/{file}", label, download=True)}</li>'
                        for file, label in EXAMPLES.items())
        body += f'<h2 id="examples">Example YAML</h2><ul>{links}</ul>'
    return body


if __name__ == "__main__":
    main()
