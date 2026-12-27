"""Local-only artifact inspection and deployment planning; never executes a transport."""
import argparse
import hashlib
import json
from pathlib import Path, PurePosixPath
import struct
import sys


def inspect_elf(path):
    """Structurally check a static Go ELF for either supported device ABI."""
    data = Path(path).read_bytes()
    if len(data) < 64 or data[:4] != b"\x7fELF" or data[5] != 1:
        raise ValueError("expected little-endian ELF executable")
    ei_class = data[4]
    if ei_class == 1:
        kind, machine, version = struct.unpack_from("<HHI", data, 16)
        if machine != 40 or kind != 2 or version != 1:
            raise ValueError("expected ARM executable ELF")
        if struct.unpack_from("<I", data, 36)[0] >> 24 != 5:
            raise ValueError("expected ARM EABI5")
        offset = struct.unpack_from("<I", data, 28)[0]
        size, count = struct.unpack_from("<HH", data, 42)
        header_fmt, expected_header, min_offset = "<IIIIII", 32, 52
        format_desc = "ELF32 little-endian ARM EABI5, no dynamic/interpreter headers"
        limitation = "structural check only; ARMv7 instruction compatibility requires trusted build provenance"
    elif ei_class == 2:
        kind, machine, version = struct.unpack_from("<HHI", data, 16)
        if machine != 183 or kind != 2 or version != 1:
            raise ValueError("expected AArch64 executable ELF")
        offset = struct.unpack_from("<Q", data, 32)[0]
        size, count = struct.unpack_from("<HH", data, 54)
        header_fmt, expected_header, min_offset = "<QQQQQQ", 56, 64
        format_desc = "ELF64 little-endian AArch64, no dynamic/interpreter headers"
        limitation = "structural check only; AArch64 instruction compatibility requires trusted build provenance"
    else:
        raise ValueError("expected ELF class 1 (32-bit) or 2 (64-bit)")
    if not count or size != expected_header or offset < min_offset or offset + size * count > len(data):
        raise ValueError("invalid or missing ELF program headers")
    load = False
    for n in range(count):
        header = offset + size * n
        if ei_class == 1:
            program, file_offset, _, _, file_size, memory_size = struct.unpack_from("<IIIIII", data, header)
        else:
            program = struct.unpack_from("<I", data, header)[0]
            file_offset = struct.unpack_from("<Q", data, header + 8)[0]
            file_size = struct.unpack_from("<Q", data, header + 32)[0]
            memory_size = struct.unpack_from("<Q", data, header + 40)[0]
        if program in (2, 3):
            raise ValueError("dynamic ELF unsupported by this static-Go planner; verify loader/libraries separately")
        if file_offset + file_size > len(data) or (program == 1 and file_size > memory_size):
            raise ValueError("invalid ELF segment")
        load |= program == 1
    if not load:
        raise ValueError("ELF has no loadable segment")
    return {"sha256": hashlib.sha256(data).hexdigest(), "size": len(data),
            "format": format_desc, "limitation": limitation}


def plan(artifact, target, identity, destination):
    for value in (target, identity, destination):
        if not value.strip() or any(ord(c) < 32 or ord(c) == 127 for c in value):
            raise ValueError("target, identity and destination must be explicit printable nonempty values")
    dest = PurePosixPath(destination)
    if not dest.is_absolute() or ".." in dest.parts or not str(dest).startswith("/data/techo5-addons/") or len(dest.parts) < 5:
        raise ValueError("destination must be an explicit artifact path below /data/techo5-addons/<id>/")
    return {"mode": "plan-only", "target_label": target, "identity_reference": identity,
            "identity_verified": False, "destination": str(dest), "artifact": inspect_elf(artifact),
            "pending": ["Confirm target identity/firmware and authorized transport",
                        "Verify API levels, manifest/catalog pins and owner consent",
                        "Confirm live ABI, free storage/memory and writable destination",
                        "Enroll through the supported signed catalog; copying cannot grant API access",
                        "Preserve previous release/state and test manager rollback",
                        "Obtain execution authorization; validate startup/UI/action/restart on hardware"],
            "rollback": "Use catalog manager rollback for enrolled updates; preserve old artifact and state first.",
            "executed": False}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--artifact", required=True, type=Path)
    p.add_argument("--target", required=True, help="explicit local target label, never contacted")
    p.add_argument("--identity", required=True, help="local inventory reference; live identity remains pending")
    p.add_argument("--destination", required=True)
    a = p.parse_args()
    print(json.dumps(plan(a.artifact, a.target, a.identity, a.destination), indent=2))


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError) as error:
        print(f"plan refused: {error}", file=sys.stderr)
        sys.exit(1)
