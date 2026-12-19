#!/usr/bin/env python3
"""Smoke test for the macOS release tarball.

Usage: python3 -I scripts/smoke_test_macos_package.py <tarball>

Proves: every non-system dylib that omniview and libodpi.dylib (and their
transitive dependencies) reference resolves to a file inside the extracted
tarball, and omniview gets past dyld when launched from there.
Does NOT prove: that a database connection works.

Also prints (non-failing) known limitations of the in-app updater.
"""
import os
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


def updater_limits(tarball):
    print("::group::Known limitation: in-app updater (non-failing)")
    with tarfile.open(tarball) as tf:
        members = tf.getmembers()
        for m in members:
            if m.isreg() and m.size > UPDATER_MAX_ENTRY:
                print(f"::warning::updater would reject {m.name} ({m.size} B > {UPDATER_MAX_ENTRY} B entry cap, updater.go:32)")
        links = [m.name for m in members if not m.isreg() and not m.isdir()]
        if links:
            print(f"::warning::updater would drop {len(links)} symlink entries (updater.go:649), e.g. {links[0]}")
        nested = [m.name for m in members if m.isreg() and "/" in m.name.lstrip("./")]
        if nested:
            print(f"::warning::updater flattens nested paths to basename (updater.go:699): {len(nested)} files affected")
    print("::endgroup::")


def main():
    tarball = os.path.abspath(sys.argv[1])
    root = tempfile.mkdtemp(prefix="omniview-extract-")
    subprocess.run(["tar", "-xzf", tarball, "-C", root], check=True)
    print(f"Extracted {tarball} to {root}")
    print("Dependency resolution:")
    problems, odpi = check_deps(root)
    print("Launch (past dyld?):")
    problems += launch(root)
    updater_limits(tarball)
    if problems:
        print("\nSMOKE TEST FAILED:")
        for p in problems:
            print(f"::error::{p}")
        sys.exit(1)
    print("\nSMOKE TEST PASSED: libraries resolve inside the tarball and omniview gets past dyld (no DB connection tested).")


if __name__ == "__main__":
    main()
