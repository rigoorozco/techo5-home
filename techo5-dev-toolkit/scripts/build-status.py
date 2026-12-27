#!/usr/bin/env python3
"""Build the reference app offline from a pinned, existing TECHO5 SDK checkout."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

REVISION = "34e64cba124c992a920d012e9ecba7eb2f687721"
ROOT = Path(__file__).resolve().parents[1]
SDK_PACKAGES = ("pkg/addonapi", "pkg/tzrule", "internal/lib/palette", "internal/lib/skinpack")


def stage_sdk(source, destination):
    """Copy the pinned SDK closure unchanged; never lower the firmware module version."""
    hashes = {}
    for package in SDK_PACKAGES:
        files = sorted((source / "echod" / package).glob("*.go"))
        if not files:
            raise ValueError(f"SDK package missing: {package}")
        target = destination / package
        target.mkdir(parents=True, exist_ok=True)
        for path in files:
            data = path.read_bytes()
            (target / path.name).write_bytes(data)
            hashes[f"{package}/{path.name}"] = hashlib.sha256(data).hexdigest()
    license_data = (source / "LICENSE").read_bytes()
    (destination / "LICENSE").write_bytes(license_data)
    hashes["LICENSE"] = hashlib.sha256(license_data).hexdigest()
    (destination / "go.mod").write_text("module github.com/HuskerMinion/techo5/echod\n\ngo 1.22.2\n")
    return hashes


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--source", type=Path, required=True, help="existing TECHO5 checkout")
    p.add_argument("--output", type=Path, required=True, help="new output directory (must not exist)")
    a = p.parse_args()
    source = a.source.resolve()
    if a.output.exists():
        p.error("output already exists; choose a fresh directory")
    if not shutil.which("go"):
        p.error("Go unavailable; existing Go >=1.22.2 required; nothing installed")
    revision = subprocess.check_output(["git", "-C", str(source), "rev-parse", "HEAD"], text=True).strip()
    dirty = subprocess.check_output(["git", "-C", str(source), "status", "--porcelain"], text=True)
    if revision != REVISION or dirty:
        p.error("SDK checkout must be clean at the documented revision; review compatibility before changing the pin")
    env = dict(os.environ, GOTOOLCHAIN="local", GOPROXY="off", GOSUMDB="off", GOWORK="off", CGO_ENABLED="0")
    # Host test configuration is independent of the caller's cross-compilation settings.
    for key in ("GOOS", "GOARCH", "GOARM", "GOFLAGS"):
        env.pop(key, None)
    with tempfile.TemporaryDirectory(prefix="techo5-build-") as temp:
        work = Path(temp) / "status"
        shutil.copytree(ROOT / "apps/status", work, ignore=shutil.ignore_patterns("go.sum"))
        env.update(GOCACHE=str(Path(temp) / "cache"), GOTMPDIR=temp,
                   GOMODCACHE=str(Path(temp) / "modules"))
        sdk = Path(temp) / "sdk"
        sdk_hashes = stage_sdk(source, sdk)
        def run(*cmd):
            subprocess.run(cmd, cwd=work, env=env, check=True)
        # JSON string quoting is valid for these TOML-like Go mod path strings.
        with (work / "go.mod").open("a") as f:
            f.write("\nreplace github.com/HuskerMinion/techo5/echod => " + json.dumps("../sdk") + "\n")
        subprocess.run(["go", "test", "-mod=readonly", "./..."], cwd=sdk, env=env, check=True)
        run("go", "test", "-mod=readonly", "./...")
        run("go", "vet", "-mod=readonly", "./...")
        run("go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-o", str(work / "status-host"), ".")
        env.update(GOOS="linux", GOARCH="arm", GOARM="7")
        artifact = work / "toolkit-status"
        run("go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-o", str(artifact), ".")
        sys.path.insert(0, str(ROOT / "scripts"))
        from deploy_plan import inspect_elf
        provenance = inspect_elf(artifact)
        provenance.update(source_revision=revision, go=subprocess.check_output(["go", "version"], text=True).strip(),
                          goos="linux", goarch="arm", goarm="7", cgo_enabled="0",
                          sdk_packages=list(SDK_PACKAGES), sdk_files_sha256=sdk_hashes,
                          sdk_module_go="1.22.2")
        a.output.mkdir(parents=True, exist_ok=False)
        for name in ("toolkit-status", "status-host", "addon.json"):
            shutil.copy2(work / name, a.output / name)
        shutil.copy2(sdk / "LICENSE", a.output / "SDK-LICENSE.txt")
        (a.output / "provenance.json").write_text(json.dumps(provenance, indent=2) + "\n")
    print(f"Built and host-tested: {a.output}; hardware unverified")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        print(f"build failed: {error}", file=sys.stderr)
        sys.exit(1)
