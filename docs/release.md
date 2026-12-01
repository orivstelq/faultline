# Release candidates and installation

The application version comes from [VERSION](../internal/buildinfo/VERSION). The JSON schema and planner versions follow their own compatibility rules.

## Build and verify a candidate

Build from the repository root with the same Go version as [CI](../.github/go-version) and Python 3.12 or later. The output directory must be new.

```sh
go mod verify
python3 scripts/release.py candidate
(cd candidate && shasum -a 256 -c SHA256SUMS)
python3 scripts/smoke.py --archives candidate
```

On Linux, `sha256sum -c SHA256SUMS` also verifies the manifest. The script builds each target twice in separate output directories using a pure Go build, trimmed paths, a cleared build ID, and disabled VCS stamping. Archive timestamps, entry order, ownership, and permissions are normalized. The script compares both archives before writing their checksums. Independent builds across toolchain or compressor versions can differ.

The manual **Release candidate** workflow runs on private main. It retains five candidate archives and their checksums as an Actions artifact for seven days. Each native smoke job verifies its archive and uses the packaged binary and scenarios to check version, help, seeded planning, and rejection of non-loopback targets. Check CI and the native candidate jobs for the exact commit before approving a public release. Keep targets with missing or failing native evidence out of distribution.

## macOS source installation

Use Go 1.25 or later with the latest patch available for your Go release. The following command becomes available once the repository is public and the `v0.1.0` tag exists.

```sh
go install github.com/orivstelq/faultline/cmd/faultline@v0.1.0
faultline version
```

Put `GOBIN` on PATH, or the `bin` directory of the first `GOPATH` entry when `GOBIN` is unset. Before the public tag is available, use a repository checkout and `go build -o ./faultline ./cmd/faultline`. The Go installation contains the executable. Obtain a checkout for the README examples.

macOS amd64 and arm64 archives remain internal candidates. The public workflow excludes both until Developer ID signing and notarization are available. Follow local security policy for internal candidates.

## Prepare a public release

The [public release workflow](../.github/workflows/public-release.yml) stays inactive while `FAULTLINE_PUBLIC_RELEASE_ENABLED` is unset or differs from `true`. Leave it unset until launch is approved. Before activating it, configure the `public-release` environment with required reviewers.

Before changing repository visibility, let any running internal candidate workflow finish and ensure all retained artifacts containing macOS binaries have expired or been removed. The internal workflow skips public repositories.

Dispatch manually on main with `v0.1.0` after the repository and tag are public. The workflow checks the canonical repository, visibility, and that the existing tag resolves to the workflow commit and matches VERSION. It builds Linux amd64, Linux arm64, and Windows amd64 with the candidate build settings, then generates GitHub build provenance attestations for the archives and `SHA256SUMS`. The reviewer-gated job rechecks the tag and visibility, verifies those attestations and checksums, and stages a draft release. Review the draft before publishing it manually.

## Verify and use a standalone archive

Use a current GitHub CLI for provenance verification. Use the expected full commit SHA for the release tag if you have it through a trusted channel. The following example verifies a Linux amd64 asset and the checksum manifest against the official workflow.

```sh
archive=faultline_0.1.0_linux_amd64.tar.gz
workflow=orivstelq/faultline/.github/workflows/public-release.yml
gh attestation verify SHA256SUMS --repo orivstelq/faultline --signer-workflow "$workflow" --source-ref refs/heads/main
gh attestation verify "$archive" --repo orivstelq/faultline --signer-workflow "$workflow" --source-ref refs/heads/main
sha256sum "$archive"
# Compare the digest with the matching line in SHA256SUMS before extracting.
tar -xzf "$archive"
cd faultline_0.1.0_linux_amd64
./faultline version
```

When pinning the expected commit, add `--source-digest FULL_COMMIT_SHA` to both verification commands. A matching checksum checks integrity against the manifest. The attestation verifies GitHub workflow provenance for the bytes. Repeat builds establish reproducibility. For an internal candidate, use its authenticated Actions artifact and checksum manifest.

On Windows, use the same attestation commands with `faultline_0.1.0_windows_amd64.zip` as the archive, then check the digest and extract in PowerShell.

```powershell
$archive = 'faultline_0.1.0_windows_amd64.zip'
Get-FileHash -Algorithm SHA256 $archive
# Compare the digest with the matching line in SHA256SUMS.
Expand-Archive $archive -DestinationPath .
Set-Location faultline_0.1.0_windows_amd64
.\faultline.exe version
```

The extracted `QUICKSTART.md` uses only files shipped with the archive. Windows candidates and public binaries are unsigned and may be blocked by application controls. Atomic `--report` publication remains unavailable on Windows. Capture JSON stdout as UTF-8 without a byte order mark in a private directory.

On Unix, `--report` requires an existing safe directory whose path has no symlink components. It publishes only a new file, with mode `0600`, and refuses overwrite. On macOS, use a physical path under `/private/tmp` or another trusted parent instead of the symlinked `/tmp`. A private directory from `mktemp -d`, resolved with `cd "$report_dir" && pwd -P`, works on both macOS and Linux. See the [report contract](reporting.md).
