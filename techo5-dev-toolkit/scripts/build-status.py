#!/usr/bin/env python3
"""Stage the pinned TECHO5 SDK subset used by scripts/build-home.py."""
import hashlib
from pathlib import Path

REVISION = "34e64cba124c992a920d012e9ecba7eb2f687721"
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
