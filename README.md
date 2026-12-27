# TECHO5 Home release distribution

This local staging repository contains the TECHO5 Home application source and
retained notices. Release artifacts are intentionally not tracked in Git; they are
staged separately for upload through GitHub Releases.

- `apps/home`: Go application source and host tests.
- `licenses`: retained direct third-party notices.
- `LICENSE`: MIT license.

GitHub Releases will contain the ARMv7 executable, candidate manifest, Node/Matter
extra files, provenance, and SHA256SUMS. No GitHub publication has been performed.
Catalog release URLs, measured resource reservations, ports review, and maintainer
catalog entry/signing remain pending. Host and fake checks do not establish hardware
validation.

The GitHub Actions build workflow checks out the pinned TECHO5 SDK, prefetches the
pinned Gorilla dependency, runs host tests/vet/race checks and the ARMv7 build, and
uploads a build artifact. It does not build ARM64 or publish a release.
