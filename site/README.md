# Faultline documentation website

The site builds its documentation pages directly from the repository’s Markdown, including `README.md` and the guides in `docs/`. It copies the original example YAML files and report schema into `site/dist/` alongside the generated HTML, CSS, and local images.

## Build and preview

From the repository root with Python 3.10 or later:

```sh
python3 -m venv site/.venv
site/.venv/bin/python -m pip install -r site/requirements.txt
site/.venv/bin/python site/build.py
site/.venv/bin/python site/check.py
site/.venv/bin/python -m http.server 8000 --bind 127.0.0.1 --directory site/dist
```

Open `http://127.0.0.1:8000/`. Build dependencies are separate from the Go module. Navigation and assets use relative URLs so the output can live under a path prefix.

## GitHub Pages

In the canonical `orivstelq/faultline` repository, set **Settings → Pages → Build and deployment → Source** to **GitHub Actions**. In **Settings → Environments → github-pages**, restrict deployment branches to `main`.

The [Pages workflow](../.github/workflows/pages.yml) runs on pushes to `main` or can be run manually from **Actions → Deploy documentation to GitHub Pages** with `main` selected. It builds the site, runs `site/check.py`, and deploys only `site/dist/`. After a successful deployment, the job links to [the project site](https://orivstelq.github.io/faultline/).

To preview the `/faultline/` prefix locally, build and check the site as above, then serve the output from a subdirectory:

```sh
preview=$(mktemp -d)
cp -R site/dist "$preview/faultline"
python3 -m http.server 8000 --bind 127.0.0.1 --directory "$preview"
```

Open `http://127.0.0.1:8000/faultline/`.

## Refresh the homepage demonstration

Use Go 1.25 or later and a free local port 8083. From the repository root:

```sh
work=$(mktemp -d "${TMPDIR:-/tmp}/faultline-site.XXXXXXXX")
work=$(cd "$work" && pwd -P)
python3 site/capture_demo.py "$work/demo"
cp "$work/demo/capture.json" site/demo/capture.json
"$work/demo/faultline" ui --report "$work/demo/race-buggy.json"
```

Open the address printed by the inspector and capture the deliveries view at a 1000 × 320 CSS pixel viewport and 2× scale. Save it to `site/assets/race-buggy.png` in dark mode. Repeat with `race-fixed.json` and save `site/assets/race-fixed.png` in light mode. Use only the freshly captured synthetic demo reports. The raw reports stay in the temporary workspace.
