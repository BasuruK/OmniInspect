#!/usr/bin/env python3
"""Smoke test for the macOS release tarball.

Usage: python3 -I scripts/smoke_test_macos_package.py <tarball>

The macOS build is one self-contained pure-Go binary (CGO_ENABLED=0). This proves:
  1. the tarball holds exactly one entry, named plainly "omniview" (no "./" prefix,
     no directories, no symlinks, no dylibs);
  2. the binary is a Mach-O that depends only on system libraries (otool -L);
  3. it launches past dyld from a clean directory;
  4. the in-app updater would apply it: the updater's real extraction function
     (internal/updater, via `go test`) installs exactly one executable "omniview".
Does NOT prove: that a database connection works.

Needs `go` and `otool` on PATH (both present on the macos-latest runner).
"""
import os
import re
import subprocess
import sys
import tarfile
import tempfile

DYLD_ERR = re.compile(r"dyld\[|Library not loaded|image not found|Symbol not found", re.I)
REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def check_tarball_shape(tarball):
    problems = []
    with tarfile.open(tarball) as tf:
        members = tf.getmembers()
    names = [m.name for m in members]
    print(f"  entries: {names}")
    if names != ["omniview"]:
        problems.append(
            f"tarball must contain exactly one entry named 'omniview', found {names} "
            "(the updater skips names with a './' segment and flattens everything else into the install dir)"
        )
    elif not members[0].isreg():
        problems.append("'omniview' is not a regular file")
    return problems


def check_deps(exe):
    problems = []
    out = subprocess.run(["otool", "-L", exe], capture_output=True, text=True, check=True).stdout
    print(out.rstrip())
    for line in out.splitlines()[1:]:
        dep = line.strip().split(" (")[0]
        if dep and not dep.startswith(("/usr/lib/", "/System/")):
            problems.append(f"non-system dependency: {dep}")
    rp = subprocess.run(["otool", "-l", exe], capture_output=True, text=True, check=True).stdout
    if "LC_RPATH" in rp:
        problems.append("binary carries an LC_RPATH; a self-contained binary should not")
    return problems


def launch(exe):
    cwd = tempfile.mkdtemp(prefix="omniview-run-")
    env = {k: v for k, v in os.environ.items() if not k.startswith("DYLD_")}
    env["HOME"] = cwd
    try:
        p = subprocess.run([exe], cwd=cwd, env=env, stdin=subprocess.DEVNULL,
                           capture_output=True, text=True, timeout=10)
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


def check_updater_applies(tarball):
    env = dict(os.environ, OMNIVIEW_RELEASE_TARBALL=tarball)
    p = subprocess.run(
        ["go", "test", "./internal/updater", "-run", "TestMacReleaseTarballAppliesLikeTheUpdater", "-count=1", "-v"],
        cwd=REPO, env=env, capture_output=True, text=True)
    print(p.stdout.strip()[-1500:] + p.stderr.strip()[-500:])
    ran = "--- PASS: TestMacReleaseTarballAppliesLikeTheUpdater" in p.stdout
    if p.returncode != 0 or not ran:
        return ["the updater's real extraction would not install this tarball correctly (see go test output above)"]
    return []


def main():
    tarball = os.path.abspath(sys.argv[1])
    root = tempfile.mkdtemp(prefix="omniview-extract-")
    subprocess.run(["tar", "-xzf", tarball, "-C", root], check=True)
    exe = os.path.join(root, "omniview")
    print(f"Extracted {tarball} to {root}")
    problems = []
    print("Tarball shape:")
    problems += check_tarball_shape(tarball)
    if not os.path.isfile(exe):
        problems.append("omniview missing after extraction")
    else:
        print("Dependencies (otool -L):")
        problems += check_deps(exe)
        print("Launch (past dyld?):")
        problems += launch(exe)
    print("In-app updater simulation (real extractTarGz):")
    problems += check_updater_applies(tarball)
    if problems:
        print("\nSMOKE TEST FAILED:")
        for p in problems:
            print(f"::error::{p}")
        sys.exit(1)
    print("\nSMOKE TEST PASSED: single plain 'omniview' entry, system libraries only, launches past dyld, "
          "and the updater's real extraction installs it (no database connection tested).")


if __name__ == "__main__":
    main()
