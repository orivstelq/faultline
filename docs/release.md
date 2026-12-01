# Release candidates and installation

The application version is embedded from [VERSION](../internal/buildinfo/VERSION). JSON schema and planner versions follow their own compatibility rules.

## Build and verify a candidate

Use the same Go version as [CI](../.github/go-version) and Python 3.12 or later.

```sh
go mod verify
python scripts/release.py candidate
(cd candidate && sha256sum -c SHA256SUMS)
python scripts/smoke.py --archives candidate
```

The packaging script builds each of five targets twice in separate output directories using a pure Go build, trimmed paths, a cleared build ID, and disabled VCS stamping. It normalizes archive timestamps, entry order, ownership, and permissions, and compares archive bytes before emitting checksums. This tests repeatability under the same toolchain, inputs, and compression library. Independent builds across toolchain or compressor versions can differ.

The manual **Release candidate** workflow accepts only main. It stages archives and checksums as private Actions artifacts for seven days. A native job checks each matching archive, extracts the executable and license, and exercises version, help, safe seeded planning, and non-loopback target rejection. The workflow needs no release-write permission. It creates no tag, release, or public artifact.

Check main's CI and all candidate verification jobs before publishing. Keep any target with missing or failing native evidence out of a release. A successful cross-build only demonstrates compilation. Windows requires a passing native filesystem test before it can be listed as verified. Signing, attestations, and publication are separate steps. Standard hosted runner quotas apply to private repositories, and runner availability is account-dependent.

## Verify and install an asset

Obtain the archive and its SHA256SUMS from a trusted release channel. An unsigned checksum verifies the bytes against that list. Independent provenance requires a trusted source for the list.

On Linux run `sha256sum -c SHA256SUMS` if all listed archives are present. For one archive on Linux or macOS:

```sh
archive=faultline_0.1.0_darwin_arm64.tar.gz
shasum -a 256 "$archive"
# Compare the digest with the matching line in SHA256SUMS.
tar -xzf "$archive"
./faultline_0.1.0_darwin_arm64/faultline version
```

Choose the matching Linux or macOS filename for your architecture. On Windows PowerShell:

```powershell
$archive = 'faultline_0.1.0_windows_amd64.zip'
Get-FileHash -Algorithm SHA256 $archive
# Compare the digest with the matching line in SHA256SUMS.
Expand-Archive $archive -DestinationPath .
.\faultline_0.1.0_windows_amd64\faultline.exe version
```

Copy the executable to a directory on your PATH if desired. Archives include an Apache 2.0 license. macOS candidates are unsigned and unnotarized. Windows candidates are unsigned and may trigger OS application controls. Follow the applicable local policy for unsigned code.
