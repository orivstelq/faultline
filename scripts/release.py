#!/usr/bin/env python3
"""Build and verify byte-identical Faultline release archives."""
import argparse
import gzip
import hashlib
import io
import os
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile
import zipfile


ROOT = Path(__file__).resolve().parents[1]
PUBLIC_TARGETS = (
    ("linux", "amd64"),
    ("linux", "arm64"),
    ("windows", "amd64"),
)
CANDIDATE_TARGETS = (("darwin", "amd64"), ("darwin", "arm64")) + PUBLIC_TARGETS
ASSETS = {
    "LICENSE": "LICENSE",
    "QUICKSTART.md": "docs/standalone-quickstart.md",
    "examples/duplicate-buggy.yaml": "examples/duplicate-buggy.yaml",
    "examples/duplicate-fixed.yaml": "examples/duplicate-fixed.yaml",
    "examples/seeded-delays.yaml": "examples/seeded-delays.yaml",
}


def version():
    value = (ROOT / "internal/buildinfo/VERSION").read_text().strip()
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", value):
        raise SystemExit("VERSION must be a three-part release number")
    return value


def archive(base, target, files):
    output = io.BytesIO()
    if target == "windows":
        with zipfile.ZipFile(output, "w") as zipped:
            for name, data, mode in files:
                entry = zipfile.ZipInfo(f"{base}/{name}", (1980, 1, 1, 0, 0, 0))
                entry.create_system = 3  # Store Unix permission bits consistently.
                entry.external_attr = (0o100000 | mode) << 16
                zipped.writestr(entry, data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
    else:
        with gzip.GzipFile(filename="", mode="wb", mtime=0, fileobj=output) as compressed:
            with tarfile.open(fileobj=compressed, mode="w", format=tarfile.USTAR_FORMAT) as tar:
                for name, data, mode in files:
                    entry = tarfile.TarInfo(f"{base}/{name}")
                    entry.size = len(data)
                    entry.mode = mode
                    tar.addfile(entry, io.BytesIO(data))
    return output.getvalue()


def build(target, arch, base):
    with tempfile.TemporaryDirectory(prefix="faultline-build-") as directory:
        name = "faultline.exe" if target == "windows" else "faultline"
        binary = Path(directory) / name
        env = {**os.environ, "GOOS": target, "GOARCH": arch, "CGO_ENABLED": "0",
               "GOFLAGS": "", "GOTOOLCHAIN": "local", "GOEXPERIMENT": ""}
        env["GOAMD64" if arch == "amd64" else "GOARM64"] = "v1" if arch == "amd64" else "v8.0"
        subprocess.run(
            ["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
             "-ldflags=-s -w -buildid=", "-o", str(binary), "./cmd/faultline"],
            check=True, cwd=ROOT, env=env,
        )
        files = [(name, binary.read_bytes(), 0o755)]
        files.extend((name, (ROOT / source).read_bytes(), 0o644) for name, source in ASSETS.items())
        return archive(base, target, files)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="new output directory")
    parser.add_argument("--public", action="store_true", help="package only Linux and Windows public assets")
    args = parser.parse_args()
    release = version()
    args.output.mkdir()
    hashes = []
    for target, arch in PUBLIC_TARGETS if args.public else CANDIDATE_TARGETS:
        base = f"faultline_{release}_{target}_{arch}"
        name = base + (".zip" if target == "windows" else ".tar.gz")
        result = build(target, arch, base)
        if result != build(target, arch, base):
            raise SystemExit(f"two independent builds differ for {target}/{arch}")
        (args.output / name).write_bytes(result)
        digest = hashlib.sha256(result).hexdigest()
        hashes.append(f"{digest}  {name}")
        print(f"{target}/{arch}: independent archives are byte-identical ({digest})", flush=True)
    (args.output / "SHA256SUMS").write_text("\n".join(sorted(hashes, key=lambda row: row.split()[1])) + "\n",
                                             encoding="ascii", newline="\n")


if __name__ == "__main__":
    main()
