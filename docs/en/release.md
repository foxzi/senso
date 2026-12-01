# Building and releases

## What runs automatically

The repository has two GitHub Actions workflows.

**`.github/workflows/ci.yml`** runs on every push to `main` and on every pull
request. It checks formatting (`gofmt -l`), then runs `make vet`, `make test`
and `make build` on both architectures — `amd64` and `arm64`.

**`.github/workflows/release.yml`** runs when a tag matching `v*` is pushed.
For each architecture it runs the tests, builds the binary, verifies that
the output of `senso version` contains the tag name, and uploads the
artifacts.
The `publish` job then collects everything, computes `SHA256SUMS` and creates
a GitHub Release with generated release notes.

## Build matrix

| Platform     | Runner             | Artifacts                                                       |
|--------------|--------------------|-----------------------------------------------------------------|
| linux/amd64  | `ubuntu-22.04`     | `.tar.gz`, `senso_<v>_amd64.deb`, `senso-<v>-1.x86_64.rpm`      |
| linux/arm64  | `ubuntu-22.04-arm` | `.tar.gz`, `senso_<v>_arm64.deb`, `senso-<v>-1.aarch64.rpm`     |

Builds run on native runners rather than through cross-compilation: senso
requires CGO (the `mattn/go-sqlite3` driver and the vendored `internal/vecext`
extension are C code), so every architecture needs its own compiler.

`ubuntu-22.04` is chosen deliberately: it ships glibc 2.35, so the binary runs
on any distribution no older than that. Building on a newer image would raise
the minimum requirement for no benefit.

## Release artifacts

A release at <https://github.com/nemoagent/senso/releases> contains, for
each of `amd64` and `arm64`:

- `senso_<version>_linux_<arch>.tar.gz` — an archive with the `senso` binary
  at its root, plus `README.md`, `LICENSE` and the `docs` directory;
- `senso_<version>_<arch>.deb` and `senso-<version>-1.<rpm arch>.rpm`
  (`x86_64` or `aarch64`) packages;
- one `SHA256SUMS` file for all of the above.

For v0.4.0 these are `senso_0.4.0_amd64.deb`, `senso_0.4.0_arm64.deb`,
`senso-0.4.0-1.x86_64.rpm`, `senso-0.4.0-1.aarch64.rpm`,
`senso_0.4.0_linux_amd64.tar.gz`, `senso_0.4.0_linux_arm64.tar.gz` and
`SHA256SUMS`. In CI the package version is the tag name without the leading
`v` (the `version` step of `release.yml`). CI installs a pinned `nfpm`
(`NFPM_VERSION` in `release.yml`, currently 2.47.0) from its release
archive.

## Building the binary locally

`make build` builds `bin/senso` with the `sqlite_fts5` tag and
`-ldflags "-s -w ..."`: `-s -w` drop the symbol table and debug info, and
the rest of the flags set the version, commit and date. The version comes
from `git describe --tags --always --dirty`.

## Cutting a release

```sh
git tag -a vX.Y.Z -F notes.txt
git push origin main
git push origin vX.Y.Z
```

The annotated tag is made on `main`. Its message starts with
`Release vX.Y.Z`, followed by sections by area, in English. Pushing the tag
starts `release.yml` (it triggers on any `v*` tag and does not check the
branch). Nothing else is needed. The version embedded in the binary comes from the tag:
the `Makefile` feeds `git describe` into `-ldflags`, so `senso version` prints
exactly what the tag said.

A dedicated workflow step checks that the `senso version` output contains the
tag name (`grep -q`) and fails the build otherwise — a guard against
publishing a release with the wrong version.

## Building packages locally

```sh
go install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.47.0
make package
```

Packages appear in `dist/` for the current architecture. Their layout is
described in `packaging/nfpm.yaml`: the binary goes to `/usr/bin/senso`, the
documentation to `/usr/share/doc/senso/`.

For a local build the package version is derived from `VERSION` in the
`Makefile` (`PKGVERSION`): the leading `v` is stripped and hyphens are
replaced with `~`, because rpm does not allow a hyphen in the Version field.
A build off-tag yields something like `0.1.0~3~gabc1234`. CI does not do the
`~` replacement: it takes the tag name without the leading `v`.
