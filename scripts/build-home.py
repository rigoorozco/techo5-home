#!/usr/bin/env python3
"""Host-test and cross-build Home (arm and arm64) against the unchanged pinned TECHO5 SDK subset."""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
TOOLKIT = ROOT / "techo5-dev-toolkit"
APP_PATHS = ("addon.json", "go.mod", "go.sum", "main.go", "internal")


def application_files():
    for name in APP_PATHS:
        path = ROOT / name
        if path.is_dir():
            yield from (p for p in sorted(path.rglob("*")) if p.is_file())
        else:
            yield path


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--source", type=Path, required=True)
    p.add_argument("--output", type=Path, required=True, help="fresh output directory")
    p.add_argument("--module-cache", type=Path, required=True, help="pre-fetched Go cache; no downloads")
    p.add_argument("--version", default="", help="release version to stamp, e.g. v0.2.0 (must match addon.json)")
    a = p.parse_args()
    if a.output.exists():
        p.error("output already exists")
    manifest = json.loads((ROOT / "addon.json").read_text())
    version = a.version.lstrip("v") if a.version else "dev"
    if a.version and version != manifest["version"]:
        p.error(f"addon.json says version {manifest['version']}, not {version}: update it in the release's commit")
    spec = importlib.util.spec_from_file_location("sdk_build", TOOLKIT / "scripts/build-status.py")
    sdk_build = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(sdk_build)
    source = a.source.resolve()
    revision = subprocess.check_output(["git", "-C", str(source), "rev-parse", "HEAD"], text=True).strip()
    dirty = subprocess.check_output(["git", "-C", str(source), "status", "--porcelain"], text=True)
    if revision != sdk_build.REVISION or dirty:
        p.error("SDK checkout must be clean at the documented pin")
    env = dict(os.environ, GOTOOLCHAIN="local", GOPROXY="off", GOSUMDB="off", GOWORK="off", CGO_ENABLED="0",
               GOMODCACHE=str(a.module_cache.resolve()))
    for key in ("GOOS", "GOARCH", "GOARM", "GOFLAGS"):
        env.pop(key, None)
    with tempfile.TemporaryDirectory(prefix="techo5-home-build-") as temp:
        temp = Path(temp)
        env.update(GOCACHE=str(temp / "cache"), GOTMPDIR=str(temp), GOPATH=str(temp / "go"))
        sdk = temp / "sdk"
        hashes = sdk_build.stage_sdk(source, sdk)
        work = temp / "home"
        work.mkdir()
        for name in APP_PATHS:
            source_path = ROOT / name
            if source_path.is_dir():
                shutil.copytree(source_path, work / name)
            else:
                shutil.copy2(source_path, work / name)
        with (work / "go.mod").open("a") as f:
            f.write('\nreplace github.com/HuskerMinion/techo5/echod => ../sdk\n')
        def run(*cmd, cwd=work):
            subprocess.run(cmd, cwd=cwd, env=env, check=True)
        run("go", "test", "-mod=readonly", "./...", cwd=sdk)
        run("go", "test", "-mod=readonly", "./...")
        run("go", "vet", "-mod=readonly", "./...")
        unformatted = subprocess.run(["gofmt", "-l", "."], cwd=work, env=env, capture_output=True, text=True)
        if unformatted.stdout.strip():
            raise RuntimeError("gofmt needed: " + unformatted.stdout)
        # Race detection is a host check, with no target cgo dependency.
        env["CGO_ENABLED"] = "1"
        run("go", "test", "-race", "-mod=readonly", "./...")
        env["CGO_ENABLED"] = "0"
        ldflags = f"-s -w -X main.version={version}"
        def device_build(name, goarch, goarm=None):
            env.update(GOOS="linux", GOARCH=goarch)
            if goarm:
                env["GOARM"] = goarm
            else:
                env.pop("GOARM", None)
            run("go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags", ldflags, "-o", str(work / name), ".")
        run("go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-o", str(work / "home-host"), ".")
        device_build("techo5-home-arm", "arm", "7")
        device_build("techo5-home-arm64", "arm64")
        spec = importlib.util.spec_from_file_location("deploy_plan", TOOLKIT / "scripts/deploy_plan.py")
        deploy_plan = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(deploy_plan)
        provenance = {
            "version": version,
            "source_revision": revision,
            "go": subprocess.check_output(["go", "version"], text=True).strip(),
            "sdk_files_sha256": hashes,
            "application_files_sha256": {str(path.relative_to(ROOT)): hashlib.sha256(path.read_bytes()).hexdigest()
                                        for path in application_files()},
            "third_party": {"github.com/gorilla/websocket": "v1.5.3 (BSD-2-Clause; see go.sum)"},
            "installable": False,
            "artifacts": {name: deploy_plan.inspect_elf(work / name)
                          for name in ("techo5-home-arm", "techo5-home-arm64")},
        }
        a.output.mkdir(parents=True)
        for name in ("techo5-home-arm", "techo5-home-arm64", "home-host", "addon.json"):
            shutil.copy2(work / name, a.output / name)
        shutil.copy2(sdk / "LICENSE", a.output / "SDK-LICENSE.txt")
        shutil.copy2(a.module_cache / "github.com/gorilla/websocket@v1.5.3/LICENSE", a.output / "WEBSOCKET-LICENSE.txt")
        (a.output / "provenance.json").write_text(json.dumps(provenance, indent=2) + "\n")
        sums = ""
        for path in sorted(a.output.iterdir()):
            if path.name != "SHA256SUMS":
                sums += f"{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}\n"
        (a.output / "SHA256SUMS").write_text(sums)
    print(f"Host checks and arm/arm64 builds passed: {a.output}; not an installable release")


if __name__ == "__main__":
    main()
