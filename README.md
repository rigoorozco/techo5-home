# TECHO5 Home

TECHO5 Home is a [TECHO5](https://github.com/HuskerMinion/techo5) add-on for
managing Matter devices from the device's screen. It connects to a local Matter
service over a private Unix socket, provides device and dashboard views, and can
commission accessories and send device controls. Device names and rooms are kept
in separate application metadata; Matter credentials remain in the backend's
private state.

The add-on uses the TECHO5 add-on API and requires screen support. Its manifest
is [`addon.json`](addon.json).

## Repository layout

The add-on sources live at the repository root:

- `main.go` — entry point and runtime configuration.
- `internal/` — Matter client, backend process supervision, storage, and UI code,
  with host tests alongside the implementation.
- `addon.json`, `go.mod`, and `go.sum` — add-on manifest and Go dependencies.
- `scripts/build-home.py` — host checks and ARMv7 cross-build against the pinned
  TECHO5 SDK.
- `scripts/publish_release.sh` — validated, explicit GitHub release publishing.
- `licenses/` — retained third-party notices and `dependency-inventory.json`,
  the full bundled-dependency inventory generated from the release archives.
- `LICENSE` — MIT license.

## Build and test

CI uses Go 1.22.2, checks out the pinned TECHO5 SDK, and prefetches the pinned
Gorilla WebSocket dependency. The build helper runs the SDK and application tests,
`go vet`, `gofmt`, race-enabled host tests, and static cross-builds for both device
ABIs: `techo5-home-arm` (ARMv7, GOARM=7) and `techo5-home-arm64` (AArch64). It
requires an existing clean SDK checkout at the documented revision and a pre-fetched
Go module cache:

```sh
python3 scripts/build-home.py \
  --source /path/to/techo5 \
  --module-cache /path/to/go-modules \
  --output /path/to/new-build-directory
```

The output directory must not already exist. The helper produces the two device
binaries, a host binary, `addon.json`, `SHA256SUMS`, notices, and provenance; on a tag
it stamps the release version into the binaries (`main.version`). Its result is a build
artifact, not an installable release; hardware validation is still required.

## Releases

Release artifacts are staged separately and are not tracked in Git. The binary
and provenance are taken from the CI artifact of the tag's build run; the
pinned runtime and backend archives are staged alongside them. Before
publishing, prepare the staged assets with a valid `SHA256SUMS` file. The release
helper validates those checksums and only publishes when explicitly invoked:

```sh
scripts/publish_release.sh -n -r OWNER/REPO -t v0.2.0 -a /path/to/release-assets
```

Use `-n` for a dry run. Omitting `-n` requires confirmation; see
`scripts/publish_release.sh -h` for the other options. The published
[v0.2.0 release](https://github.com/rigoorozco/techo5-home/releases/tag/v0.2.0)
assets are built from this tag's CI run.

## License

MIT; see [LICENSE](LICENSE). Retained direct third-party notices are in
[`licenses/`](licenses/).
