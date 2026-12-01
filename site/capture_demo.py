"""Capture the bundled concurrent duplicate demo using a freshly built CLI."""

import argparse
import json
import os
from pathlib import Path
import signal
import subprocess
from urllib.request import ProxyHandler, build_opener

ROOT = Path(__file__).resolve().parents[1]
SCENARIO = "examples/concurrent-duplicate.yaml"
ORIGIN = "http://127.0.0.1:8083"


def capture(binary, output, mode, expected_exit, expected_verdict, expected_orders):
    backend = subprocess.Popen(
        [binary, "demo", "--mode", mode, "--port", "8083"],
        cwd=ROOT, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
    )
    report_path = output / f"{mode}.json"
    try:
        if backend.stdout.readline().strip() != f"Demo ({mode}) listening on {ORIGIN}":
            raise RuntimeError(f"{mode} could not start on port 8083")
        run = subprocess.run(
            [binary, "run", SCENARIO, "--report", report_path],
            cwd=ROOT, capture_output=True, text=True, timeout=8,
        )
        with build_opener(ProxyHandler({})).open(f"{ORIGIN}/state", timeout=2) as response:
            state = json.load(response)
        report = json.loads(report_path.read_text(encoding="utf-8"))
        verdict = report["verification"]["verdict"]
        if (run.returncode, report["exit_code"], verdict) != (
            expected_exit, expected_exit, expected_verdict
        ) or run.stderr or state != {"events_received": 2, "orders": expected_orders}:
            raise RuntimeError(f"{mode} did not produce the expected demo result")
        if report["counts"]["status_mismatches"] or report["peak_client_in_flight"] != 2:
            raise RuntimeError(f"{mode} did not observe both overlapping successful deliveries")
        return {
            "mode": mode,
            "events": state["events_received"],
            "orders": state["orders"],
            "verdict": verdict,
            "exit_code": run.returncode,
            "stdout": run.stdout,
        }
    finally:
        if backend.poll() is None:
            backend.send_signal(signal.SIGINT)
        backend.communicate(timeout=5)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("workspace", type=Path, help="a new private directory under a physical path")
    args = parser.parse_args()
    output = args.workspace.resolve()
    os.umask(0o077)
    output.mkdir()
    binary = output / "faultline"
    subprocess.run(["go", "build", "-o", binary, "./cmd/faultline"], cwd=ROOT, check=True)
    version = subprocess.check_output([binary, "version"], text=True).strip()
    help_text = subprocess.check_output([binary, "help"], text=True)
    evidence = {
        "version": version.removeprefix("faultline "),
        "scenario": SCENARIO,
        "help": help_text,
        "runs": [
            capture(binary, output, "race-buggy", 3, "FAIL", 2),
            capture(binary, output, "race-fixed", 0, "PASS", 1),
        ],
    }
    (output / "capture.json").write_text(json.dumps(evidence, indent=2) + "\n", encoding="utf-8")
    print(f"Captured CLI output and synthetic reports in {output}")


if __name__ == "__main__":
    main()
