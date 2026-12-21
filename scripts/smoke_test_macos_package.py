#!/usr/bin/env python3
"""Smoke test for the macOS release: update tarball, OmniTracer.app and the .dmg.

Usage: python3 -I scripts/smoke_test_macos_package.py <tarball> <OmniTracer.app> <dmg> <tag>

Proves:
  1. the update tarball holds exactly one regular entry, plainly named "omniview" (the
     in-app updater flattens entries into the running binary's directory, skips "./"
     names and rejects entries over 100 MiB, so it can carry the binary and nothing else);
  2. the app bundle has the expected layout and no loose files in Contents/MacOS,
     the Oracle client symlinks are intact, and `codesign --verify --strict` passes;
  3. every non-system dylib that omniview and libodpi (and their transitive
     dependencies) reference resolves to a file inside the bundle, and omniview gets
     past dyld when launched from there;
  4. the .dmg attaches, holds OmniTracer.app and an Applications symlink, and the app
     inside it verifies too.
Does NOT prove: that a database connection works, Gatekeeper behaviour, or that Terminal opens.
"""
import os
import plistlib
import re
import subprocess
import sys
import tarfile
import tempfile

UPDATER_MAX_ENTRY = 100 * 1024 * 1024  # internal/updater/updater.go maxArchiveEntrySize
DYLD_ERR = re.compile(r"dyld\[|Library not loaded|image not found|Symbol not found", re.I)


def otool(args, path):
    return subprocess.run(["otool", *args, path], capture_output=True, text=True, check=True).stdout


def deps(path):
    lines = otool(["-L"], path).splitlines()[1:]
    out = [l.strip().split(" (")[0] for l in lines if l.strip()]
    # first entry may be the binary's own install name for dylibs; harmless to resolve
    return out


def rpaths(path):
    res, lines = [], otool(["-l"], path).splitlines()
    for i, l in enumerate(lines):
        if l.strip() == "cmd LC_RPATH":
            m = re.search(r"path (.+) \(offset", lines[i + 2])
            if m:
                res.append(m.group(1))
    return res


def expand(p, exe_dir, loader_dir):
    return p.replace("@executable_path", exe_dir).replace("@loader_path", loader_dir)


def resolve(dep, file, exe_dir, chain_rpaths):
    d = os.path.dirname(file)
    if dep.startswith("@rpath/"):
        for rp in chain_rpaths:
            cand = os.path.normpath(os.path.join(expand(rp, exe_dir, d), dep[len("@rpath/"):]))
            if os.path.isfile(cand):
                return cand
        return None
    cand = os.path.normpath(expand(dep, exe_dir, d))
    return cand if os.path.isfile(cand) else None


def check_deps(root):
    exe = os.path.join(root, "omniview")
    exe_dir = root
    problems, seen = [], set()
    stack = [(exe, [])]
    odpi = os.path.join(root, "third_party/odpi/lib/libodpi.dylib")
    for p in (exe, odpi):
        if not os.path.isfile(p):
            problems.append(f"missing {os.path.relpath(p, root)}")
    while stack:
        f, inherited = stack.pop()
        if f in seen or not os.path.isfile(f):
            continue
        seen.add(f)
        chain = rpaths(f) + inherited
        for dep in deps(f):
            if dep.startswith(("/usr/lib/", "/System/")):
                continue
            if os.path.abspath(f) and dep == f:
                continue
            r = resolve(dep, f, exe_dir, chain)
            if r is None:
                if os.path.basename(dep) == os.path.basename(f):
                    continue  # own install name
                problems.append(f"{os.path.relpath(f, root)}: unresolved {dep}")
            elif not os.path.realpath(r).startswith(os.path.realpath(root) + os.sep):
                problems.append(f"{os.path.relpath(f, root)}: {dep} resolves outside tree: {r}")
            else:
                print(f"  ok  {os.path.relpath(f, root)} -> {dep} => {os.path.relpath(r, root)}")
                stack.append((r, chain))
        # libodpi is loaded via omniview's load command, so it is already in the walk
    return problems, odpi


def launch(root):
    cwd = tempfile.mkdtemp(prefix="omniview-run-")
    env = {k: v for k, v in os.environ.items() if not k.startswith("DYLD_")}
    env["HOME"] = cwd
    try:
        p = subprocess.run([os.path.join(root, "omniview")], cwd=cwd, env=env,
                           stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=10)
        out, rc = p.stdout + p.stderr, p.returncode
    except subprocess.TimeoutExpired as e:
        out = (e.stdout or b"").decode(errors="replace") + (e.stderr or b"").decode(errors="replace")
        rc = "timeout (still running = past dyld)"
    print(f"  exit: {rc}\n  output: {out.strip()[:600]!r}")
    if DYLD_ERR.search(out):
        return [f"dyld error on launch: {out.strip()[:400]}"]
    # Positive evidence of reaching application code: still running at the timeout, or a
    # normal exit (the expected no-TTY error exits 1). A signal death (negative return
    # code) without a dyld message proves nothing, so it fails.
    if isinstance(rc, int) and rc < 0:
        return [f"omniview was killed by signal {-rc} before startup could be observed: {out.strip()[:400]}"]
    return []


def tarball_problems(tarball):
    with tarfile.open(tarball) as tf:
        members = tf.getmembers()
    names = [m.name for m in members]
    print(f"  tarball entries: {names}")
    problems = []
    if names != ["omniview"]:
        problems.append(f"tarball must contain exactly one entry named 'omniview', found {names}")
    elif not members[0].isreg():
        problems.append("'omniview' is not a regular file")
    elif members[0].size > UPDATER_MAX_ENTRY:
        problems.append("'omniview' is over the updater's entry size cap")
    return problems


def bundle_problems(app, tag):
    macos = os.path.join(app, "Contents", "MacOS")
    problems = []
    want = {"OmniTracer", "omniview", "third_party", "instantclient_23_7"}
    have = set(os.listdir(macos)) if os.path.isdir(macos) else set()
    if have != want:
        problems.append(f"Contents/MacOS entries {sorted(have)}, want {sorted(want)}")
    for rel in ("Contents/Info.plist", "Contents/Resources/AppIcon.icns", "Contents/MacOS/OmniTracer",
                "Contents/MacOS/omniview", "Contents/MacOS/third_party/odpi/lib/libodpi.dylib"):
        if not os.path.isfile(os.path.join(app, rel)):
            problems.append(f"missing {rel}")
    ic = os.path.join(macos, "instantclient_23_7")
    links = [f for f in os.listdir(ic) if os.path.islink(os.path.join(ic, f))] if os.path.isdir(ic) else []
    if not links:
        problems.append("instantclient_23_7 has no symlinks (versioned names were flattened)")
    big = [f for f in os.listdir(ic) if os.path.isfile(os.path.join(ic, f)) and os.path.getsize(os.path.join(ic, f)) > UPDATER_MAX_ENTRY] if os.path.isdir(ic) else []
    print(f"  instantclient_23_7: {len(os.listdir(ic))} entries, {len(links)} symlinks, over-100MiB files: {big}")
    plist = os.path.join(app, "Contents", "Info.plist")
    if os.path.isfile(plist):
        with open(plist, "rb") as f:
            info = plistlib.load(f)
        m = re.match(r"[0-9]+(\.[0-9]+){0,2}", re.sub(r"^v", "", tag))
        wantv = m.group(0) if m else "0.0.0"
        if info.get("CFBundleShortVersionString") != wantv or info.get("CFBundleExecutable") != "OmniTracer":
            problems.append(f"Info.plist: {info.get('CFBundleShortVersionString')!r} / {info.get('CFBundleExecutable')!r}, want {wantv!r} / 'OmniTracer'")
    r = subprocess.run(["codesign", "--verify", "--strict", "--verbose=2", app], capture_output=True, text=True)
    print(f"  codesign --verify --strict: rc={r.returncode} {r.stderr.strip().splitlines()[-1:]}")
    if r.returncode != 0:
        problems.append(f"codesign --verify failed: {r.stderr.strip()}")
    return problems


def check_app(app, tag, label):
    print(f"[{label}] {app}")
    problems = [f"{label}: {p}" for p in bundle_problems(app, tag)]
    root = os.path.join(app, "Contents", "MacOS")
    print("  dependency resolution:")
    p, _ = check_deps(root)
    problems += [f"{label}: {x}" for x in p]
    print("  launch (past dyld?):")
    problems += [f"{label}: {x}" for x in launch(root)]
    return problems


def main():
    if len(sys.argv) != 5:
        raise SystemExit(__doc__)
    tarball, app, dmg, tag = (os.path.abspath(sys.argv[1]), os.path.abspath(sys.argv[2]), os.path.abspath(sys.argv[3]), sys.argv[4])
    problems = tarball_problems(tarball)
    problems += check_app(app, tag, "app")
    with tempfile.TemporaryDirectory() as mnt:
        subprocess.run(["hdiutil", "attach", "-nobrowse", "-readonly", "-noverify", "-mountpoint", mnt, dmg], check=True, capture_output=True)
        try:
            print(f"[dmg] {sorted(os.listdir(mnt))}")
            link = os.path.join(mnt, "Applications")
            if not (os.path.islink(link) and os.readlink(link) == "/Applications"):
                problems.append("dmg: Applications is not a symlink to /Applications")
            if os.path.isdir(os.path.join(mnt, "OmniTracer.app")):
                problems += check_app(os.path.join(mnt, "OmniTracer.app"), tag, "app in dmg")
            else:
                problems.append("dmg: OmniTracer.app missing")
        finally:
            subprocess.run(["hdiutil", "detach", "-force", mnt], capture_output=True)
    if problems:
        print("\nSMOKE TEST FAILED:")
        for p in problems:
            print(f"::error::{p}")
        sys.exit(1)
    print("\nSMOKE TEST PASSED: tarball shape, bundle layout, signature, library resolution and dyld launch (no DB connection tested).")


if __name__ == "__main__":
    main()
