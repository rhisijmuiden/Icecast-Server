#!/usr/bin/env python3
"""Write manifest.json and SHA256SUMS for the packages in a directory.

usage: make-manifest.py <dir> <version> <production|test> <commit>
"""
import hashlib, json, pathlib, sys

d, version, channel, commit = pathlib.Path(sys.argv[1]), *sys.argv[2:5]
prefix = f"icecast-server_{version.replace('~', '.')}_"
assets = []
for f in sorted(d.glob("*.deb")):
    if not f.name.startswith(prefix):
        sys.exit(f"unexpected package {f.name}")
    codename, arch = f.name[len(prefix):-4].split("_")
    data = f.read_bytes()
    assets.append(dict(codename=codename, arch=arch, file=f.name, sha256=hashlib.sha256(data).hexdigest(), size=len(data)))
if not assets:
    sys.exit("no packages found")
(d / "manifest.json").write_text(json.dumps(dict(version=version, channel=channel, commit=commit, assets=assets), indent=2) + "\n")
(d / "SHA256SUMS").write_text("".join(f"{a['sha256']}  {a['file']}\n" for a in assets))
