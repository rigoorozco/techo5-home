#!/usr/bin/env python3
"""Assemble the pinned private Node runtime from Alpine 3.24 packages.

Downloads only the hashed APKs named in a lock file (armv7 or aarch64), extracts
the runtime files without running any APK install scripts, and writes a
tarball whose top-level runtime/ directory matches the bundled backend layout.
Nothing is installed and no TECHO5 target is contacted.
"""
import argparse
import hashlib
import io
import json
import posixpath
from pathlib import Path
import tarfile
import urllib.request

ALPINE = "https://dl-cdn.alpinelinux.org/alpine/v3.24/main/"
ARCHES = ("armv7", "aarch64")


def extract(data, root):
    root = root.resolve()
    with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz', ignore_zeros=True) as archive:
        for member in archive:
            name = posixpath.normpath(member.name)
            if not (name == 'usr/bin/node' or name.startswith(('lib/', 'usr/lib/', 'usr/share/icu/'))):
                continue
            if name.startswith('/') or '..' in name.split('/'):
                raise ValueError('Unsafe archive path')
            target = root / name
            if not target.resolve().is_relative_to(root):
                raise ValueError('Archive path escapes output')
            target.parent.mkdir(parents=True, exist_ok=True)
            if member.isdir():
                target.mkdir(exist_ok=True)
            elif member.isfile():
                target.write_bytes(archive.extractfile(member).read())
                target.chmod(member.mode & 0o777)
            elif member.issym():
                link = member.linkname
                if link.startswith('/'):
                    link = posixpath.relpath(link.lstrip('/'), posixpath.dirname(name))
                if not (target.parent / link).resolve().is_relative_to(root):
                    raise ValueError('Archive symlink escapes output')
                target.symlink_to(link)
            else:
                raise ValueError('Unsupported archive entry')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--lock', type=Path, required=True, help='alpine-<arch>.lock.json')
    parser.add_argument('--output', type=Path, required=True, help='New, empty destination for the runtime tree')
    parser.add_argument('--tarball', type=Path, help='Optional node-runtime-<arch>.tar.gz to write')
    args = parser.parse_args()
    if args.output.exists():
        parser.error('Output must not already exist')
    lock = json.loads(args.lock.read_text())
    arch = lock['architecture']
    if arch not in ARCHES:
        parser.error(f'Unknown architecture {arch!r}; expected one of {ARCHES}')
    args.output.mkdir(parents=True)
    for package in lock['packages']:
        if not package['url'].startswith(ALPINE + arch + '/'):
            raise ValueError(f'Unexpected {arch} runtime source: {package["url"]}')
        with urllib.request.urlopen(package['url'], timeout=60) as response:
            data = response.read(64 * 1024 * 1024 + 1)
        if len(data) > 64 * 1024 * 1024 or hashlib.sha256(data).hexdigest() != package['sha256']:
            raise ValueError(f'Package size or SHA256 mismatch: {package["name"]}')
        extract(data, args.output)
        print(f"Verified {package['name']} {package['version']}")
    if args.tarball:
        if args.tarball.exists():
            parser.error('Tarball already exists')
        with tarfile.open(args.tarball, 'w:gz') as archive:
            archive.add(args.output, arcname='runtime')
        print(f'Wrote {args.tarball} ({args.tarball.stat().st_size} bytes)')
    print('Private runtime prepared; no packages installed and no target contacted.')


if __name__ == '__main__':
    main()
