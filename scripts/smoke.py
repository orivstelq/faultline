#!/usr/bin/env python3
"""Smoke-test the CLI, optionally from a verified release archive."""
import argparse
import hashlib
import json
from pathlib import Path
import platform
import subprocess
import tempfile
import tarfile
import zipfile


ROOT = Path(__file__).resolve().parents[1]


def check(binary, *args, expected=0):
    run = subprocess.run([str(binary), *map(str, args)], text=True, capture_output=True, timeout=10)
    if run.returncode != expected:
        raise SystemExit(f"{args[0]}: expected exit {expected}, got {run.returncode}: {run.stderr}")
    return run.stdout


def smoke(binary, version):
    if check(binary, "version").strip() != f"faultline {version}":
        raise SystemExit("unexpected application version")
    if "faultline ui" not in check(binary, "help"):
        raise SystemExit("UI command missing from help")
    scenario = ROOT / "examples/seeded-delays.yaml"
    plan = json.loads(check(binary, "plan", scenario))
    if (plan["execution_outcome"] != "planned" or
            plan["counts"]["attempted"] != 0 or
            plan["plan"]["seed"] != "42" or
            plan["faultline_version"] != version):
        raise SystemExit("unexpected seeded plan")
    with tempfile.TemporaryDirectory(prefix="faultline-smoke-") as path:
        unsafe = Path(path) / "invalid.yaml"
        unsafe.write_text(scenario.read_text().replace("127.0.0.1", "example.invalid"))
        check(binary, "plan", unsafe, expected=1)
    print(f"{platform.system()} {platform.machine()}: version, help, safe planning and non-loopback rejection passed")


def archive_smoke(artifacts, version):
    os_name = {"Darwin": "darwin", "Linux": "linux", "Windows": "windows"}[platform.system()]
    arch = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}[platform.machine().lower()]
    base = f"faultline_{version}_{os_name}_{arch}"
    name = base + (".zip" if os_name == "windows" else ".tar.gz")
    sums = {filename: digest for digest, filename in
            (line.split() for line in (artifacts / "SHA256SUMS").read_text().splitlines())}
    archive = artifacts / name
    if hashlib.sha256(archive.read_bytes()).hexdigest() != sums.get(name):
        raise SystemExit(f"checksum mismatch: {name}")
    exe = "faultline.exe" if os_name == "windows" else "faultline"
    allowed = {f"{base}/{item}" for item in (exe, "LICENSE", "README.md")}
    with tempfile.TemporaryDirectory(prefix="faultline-extract-") as path:
        if os_name == "windows":
            with zipfile.ZipFile(archive) as zipped:
                if set(zipped.namelist()) != allowed or len(zipped.namelist()) != len(allowed):
                    raise SystemExit("unexpected ZIP contents")
                zipped.extractall(path)
        else:
            with tarfile.open(archive) as tar:
                members = tar.getmembers()
                if {member.name for member in members} != allowed or len(members) != len(allowed) or not all(
                    member.isfile() for member in members
                ):
                    raise SystemExit("unexpected tar contents")
                tar.extractall(path, filter="data")
        target = Path(path) / base
        if (target / "LICENSE").read_bytes() != (ROOT / "LICENSE").read_bytes():
            raise SystemExit("archive license differs")
        smoke(target / exe, version)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_mutually_exclusive_group(required=True)
    modes.add_argument("--binary", type=Path)
    modes.add_argument("--archives", type=Path)
    args = parser.parse_args()
    version = (ROOT / "internal/buildinfo/VERSION").read_text().strip()
    if args.archives:
        archive_smoke(args.archives.resolve(), version)
    else:
        smoke(args.binary.resolve(), version)


if __name__ == "__main__":
    main()
