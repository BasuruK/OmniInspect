#!/usr/bin/env python3
"""Smoke test for OmniTracer.app and the .dmg that carries it.

Usage: python3 -I scripts/smoke_test_macos_dmg.py <dmg> <freshly-built OmniTracer.app> <version-tag>

Proves, on the app the packaging script just built and on the copy inside the image:
  1. the image attaches and holds OmniTracer.app plus an "Applications" symlink to /Applications;
  2. bundle layout: Contents/{Info.plist, MacOS/OmniTracer, MacOS/omniview, Resources/AppIcon.icns},
     both executables are arm64 Mach-O, Info.plist version and executable name are right;
  3. `codesign --verify --strict` passes on the fresh app and on the app inside the image;
  4. omniview inside the app gets past dyld (`--version` prints the tag; only system libraries linked).
Does NOT prove: Gatekeeper behaviour (needs a person), that Terminal opens (needs a GUI session),
or that a database connection works.
"""
import os
import plistlib
import re
import subprocess
import sys
import tempfile

DYLD_ERR = re.compile(r"dyld\[|Library not loaded|image not found|Symbol not found", re.I)
problems = []


def run(*cmd, check=False):
    r = subprocess.run(cmd, capture_output=True, text=True)
    if check and r.returncode != 0:
        raise SystemExit(f"{' '.join(cmd)} failed: {r.stderr or r.stdout}")
    return r


def check_app(app, version, label):
    print(f"[{label}] {app}")
    macos = os.path.join(app, "Contents", "MacOS")
    need = [
        "Contents/Info.plist",
        "Contents/MacOS/OmniTracer",
        "Contents/MacOS/omniview",
        "Contents/Resources/AppIcon.icns",
    ]
    for rel in need:
        if not os.path.isfile(os.path.join(app, rel)):
            problems.append(f"{label}: missing {rel}")
    extra = sorted(set(os.listdir(macos)) - {"OmniTracer", "omniview"}) if os.path.isdir(macos) else []
    if extra:
        problems.append(f"{label}: unexpected files in Contents/MacOS: {extra}")
    for exe in ("OmniTracer", "omniview"):
        p = os.path.join(macos, exe)
        if os.path.isfile(p):
            if not os.access(p, os.X_OK):
                problems.append(f"{label}: {exe} is not executable")
            desc = run("file", p).stdout
            if "arm64" not in desc or "Mach-O" not in desc:
                problems.append(f"{label}: {exe} is not an arm64 Mach-O: {desc.strip()}")

    plist_path = os.path.join(app, "Contents", "Info.plist")
    if os.path.isfile(plist_path):
        with open(plist_path, "rb") as f:
            info = plistlib.load(f)
        if info.get("CFBundleExecutable") != "OmniTracer":
            problems.append(f"{label}: CFBundleExecutable = {info.get('CFBundleExecutable')!r}")
        if info.get("CFBundleIconFile") != "AppIcon":
            problems.append(f"{label}: CFBundleIconFile = {info.get('CFBundleIconFile')!r}")
        want = re.sub(r"^v", "", version)
        m = re.match(r"[0-9]+(\.[0-9]+){0,2}", want)
        want = m.group(0) if m else "0.0.0"
        if info.get("CFBundleShortVersionString") != want:
            problems.append(f"{label}: CFBundleShortVersionString = {info.get('CFBundleShortVersionString')!r}, want {want!r}")
        print(f"  plist version {info.get('CFBundleShortVersionString')}, min macOS {info.get('LSMinimumSystemVersion')}")

    r = run("codesign", "--verify", "--strict", "--verbose=2", app)
    print(f"  codesign --verify: rc={r.returncode} {r.stderr.strip().splitlines()[-1] if r.stderr.strip() else ''}")
    if r.returncode != 0:
        problems.append(f"{label}: codesign --verify failed: {r.stderr.strip()}")

    omni = os.path.join(macos, "omniview")
    if os.path.isfile(omni):
        with tempfile.TemporaryDirectory() as cwd:
            r = subprocess.run([omni, "--version"], capture_output=True, text=True, cwd=cwd, timeout=30)
        out = (r.stdout + r.stderr).strip()
        print(f"  omniview --version -> rc={r.returncode} {out!r}")
        if DYLD_ERR.search(out) or r.returncode != 0:
            problems.append(f"{label}: omniview did not get past dyld / failed: rc={r.returncode} {out}")
        elif version not in out:
            problems.append(f"{label}: omniview --version = {out!r}, want it to contain {version}")
        libs = run("otool", "-L", omni).stdout.splitlines()[1:]
        non_system = [l.strip() for l in libs if not l.strip().startswith(("/usr/lib/", "/System/"))]
        if non_system:
            problems.append(f"{label}: omniview links non-system libraries: {non_system}")


def main():
    if len(sys.argv) != 4:
        raise SystemExit(__doc__)
    dmg, fresh_app, version = sys.argv[1:4]
    check_app(fresh_app, version, "fresh app")

    with tempfile.TemporaryDirectory() as mnt:
        run("hdiutil", "attach", "-nobrowse", "-readonly", "-noverify", "-mountpoint", mnt, dmg, check=True)
        try:
            print(f"[dmg] mounted {dmg} at {mnt}: {sorted(os.listdir(mnt))}")
            link = os.path.join(mnt, "Applications")
            if not (os.path.islink(link) and os.readlink(link) == "/Applications"):
                problems.append("dmg: 'Applications' is not a symlink to /Applications")
            if "OmniTracer.app" not in os.listdir(mnt):
                problems.append("dmg: OmniTracer.app missing from the image")
            else:
                check_app(os.path.join(mnt, "OmniTracer.app"), version, "app in dmg")
        finally:
            run("hdiutil", "detach", "-force", mnt)

    if problems:
        print("\nFAILED:")
        for p in problems:
            print(f"  - {p}")
        sys.exit(1)
    print("\nOK: bundle layout, signature and dyld checks passed")


if __name__ == "__main__":
    main()
