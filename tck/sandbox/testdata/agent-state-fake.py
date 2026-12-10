#!/usr/bin/env python3
"""Fake-adapter helper for com.docker.sandbox/agent-state@1."""
import hashlib
import json
import os
import posixpath
import shutil
import stat
import sys

ROOT = "/var/tmp/kit-tck-agent-state"
STATE_DIR = ROOT + "/state-dir"
STATE_FILE = ROOT + "/state.json"
OTHER_DIR = ROOT + "/other-dir"
OTHER_FILE = ROOT + "/other.json"
OPT_DIR = ROOT + "/opt-dir"
SIBLING = ROOT + "/sibling.txt"

FIXTURE_ENTRIES = {
    "agent-state-base": [
        {"path": STATE_DIR, "kind": "dir", "mode": "0700", "optional": False},
        {"path": STATE_FILE, "kind": "file", "mode": "0600", "optional": False},
    ],
    "agent-state-match": [
        {"path": ROOT + "/./state-dir", "kind": "dir", "mode": "700", "optional": True},
        {"path": STATE_FILE, "kind": "file", "mode": "600", "optional": True},
    ],
    "agent-state-other": [
        {"path": OTHER_DIR, "kind": "dir", "mode": "", "optional": False},
        {"path": OTHER_FILE, "kind": "file", "mode": "", "optional": False},
    ],
    "agent-state-kind-conflict": [
        {"path": STATE_DIR, "kind": "file", "mode": "0700", "optional": False},
    ],
    "agent-state-mode-conflict": [
        {"path": STATE_DIR, "kind": "dir", "mode": "0750", "optional": False},
    ],
    "agent-state-mode-unspecified": [
        {"path": STATE_DIR, "kind": "dir", "mode": "", "optional": False},
    ],
    "agent-state-overlap-child": [
        {"path": STATE_DIR + "/nested", "kind": "dir", "mode": "", "optional": False},
    ],
    "agent-state-optional": [
        {"path": OPT_DIR, "kind": "dir", "mode": "", "optional": True},
    ],
    "agent-state-hooks": [
        {"path": STATE_DIR, "kind": "dir", "mode": "0700", "optional": False},
        {"path": STATE_FILE, "kind": "file", "mode": "0600", "optional": False},
    ],
}

EXTERNAL_MOUNTS = {
    "agent-state-overlap-volume": [STATE_DIR + "/vol"],
    "agent-state-overlap-host-mount": [STATE_DIR],
}


def norm_mode(m):
    if not m:
        return ""
    return f"{int(m, 8):04o}"


def overlaps(a, b):
    if a == b:
        return True
    return a.startswith(b + "/") or b.startswith(a + "/")


def store_root(state_dir, store_key):
    digest = hashlib.sha256(store_key.encode("utf-8")).hexdigest()
    return os.path.join(state_dir, "agent-state-stores", digest)


def entry_slot(dp):
    return hashlib.sha256(dp.encode("utf-8")).hexdigest()


def apply_store(sdir, sbx_dir, store_key, entries, has_hooks, broken):
    sroot = store_root(sdir, store_key)
    os.makedirs(sroot, exist_ok=True)
    meta_path = os.path.join(sroot, ".meta.json")
    meta = {}
    if os.path.exists(meta_path):
        with open(meta_path, "r") as f:
            meta = json.load(f)

    # Check kind compatibility before modifying anything.
    for e in entries:
        p = e["path"]
        kind = e["kind"]
        if p in meta and meta[p]["kind"] != kind:
            if broken != "agent-state-overwrites-kind":
                sys.stderr.write(f"refusing: stored {p} is {meta[p]['kind']}, requested {kind}\n")
                sys.exit(2)
            # Broken mutation: overwrite stored kind.
            target = os.path.join(sroot, "data", entry_slot(p))
            if os.path.isdir(target):
                shutil.rmtree(target)
            elif os.path.exists(target):
                os.unlink(target)
            del meta[p]

    hook_log = []
    if has_hooks and broken == "agent-state-after-hooks":
        hook_log.append("install:missing:missing")
        hook_log.append("startup:missing:missing")

    for e in entries:
        p = e["path"]
        kind = e["kind"]
        mode_str = e["mode"]
        target = os.path.join(sroot, "data", entry_slot(p))
        existed = p in meta
        if not existed:
            os.makedirs(os.path.dirname(target), exist_ok=True)
            if kind == "dir":
                os.makedirs(target, exist_ok=True)
                init_mode = int(mode_str, 8) if mode_str else 0o755
            else:
                with open(target, "w") as f:
                    if p == STATE_FILE:
                        f.write("image-default")
                init_mode = int(mode_str, 8) if mode_str else 0o644
            if broken == "agent-state-ignores-mode":
                init_mode = 0o755 if kind == "dir" else 0o644
            meta[p] = {"kind": kind, "mode": f"{init_mode:04o}"}
        elif broken == "agent-state-resets-existing":
            if kind == "file":
                with open(target, "w") as f:
                    f.write("reset-by-bug")
            if mode_str:
                meta[p]["mode"] = mode_str

    with open(meta_path, "w") as f:
        json.dump(meta, f)

    if has_hooks and broken != "agent-state-after-hooks":
        hook_log.append("install:dir:file")
        hook_log.append("startup:dir:file")

    surface_paths = sorted(f"{e['kind']} {e['path']}" for e in entries)
    if broken == "agent-state-wrong-surface":
        surface_paths = []

    cfg = {
        "store": store_key,
        "entries": entries,
        "has_hooks": has_hooks,
        "hook_log": hook_log,
        "surface_paths": surface_paths,
        "siblings_clobbered": (broken == "agent-state-clobbers-siblings"),
        "exposes_undeclared": (broken == "agent-state-exposes-undeclared"),
    }
    with open(os.path.join(sbx_dir, "agent-state.json"), "w") as f:
        json.dump(cfg, f)


def cmd_create(args):
    sdir, sbx_dir, store_key, broken = args[0], args[1], args[2], args[3]
    kits = [os.path.basename(k) for k in args[4:]]

    raw_entries = []
    ext_mounts = []
    has_hooks = "agent-state-hooks" in kits
    for k in kits:
        raw_entries.extend(FIXTURE_ENTRIES.get(k, []))
        ext_mounts.extend(EXTERNAL_MOUNTS.get(k, []))

    if not raw_entries:
        return

    if store_key == "off":
        if ((any(not e["optional"] for e in raw_entries) and broken != "agent-state-ignores-required")
                or broken == "agent-state-fails-optional"):
            sys.stderr.write("refusing: no store for com.docker.sandbox/agent-state@1\n")
            sys.exit(2)
        with open(os.path.join(sbx_dir, "agent-state.json"), "w") as f:
            json.dump({
                "store": "off",
                "entries": [],
                "surface_paths": [],
                "skipped": [] if broken == "agent-state-omits-skip" else [{
                    "source": {"kit": "agent-state-optional", "path": "capabilities[0]"},
                    "path": "capabilities[0]", "members": ["capabilities[0]"],
                    "rejected": ["capabilities[0]"],
                }],
            }, f)
        return

    if not store_key or broken == "agent-state-shares-default":
        if broken == "agent-state-shares-default":
            store_key = "shared-bug-store"
        else:
            store_key = "private-" + os.path.basename(sbx_dir)

    # Deduplicate and validate conflicts/overlaps.
    by_path = {}
    for e in raw_entries:
        cp = posixpath.normpath(e["path"])
        nm = norm_mode(e["mode"])
        if cp in by_path:
            if broken == "agent-state-refuses-match":
                sys.stderr.write("refusing: duplicate agent-state\n")
                sys.exit(2)
            prev = by_path[cp]
            if prev["kind"] != e["kind"] or prev["mode"] != nm:
                if broken != "agent-state-silent-merge":
                    sys.stderr.write(f"refusing: conflicting agent-state at {cp}\n")
                    sys.exit(2)
        else:
            by_path[cp] = {"path": cp, "kind": e["kind"], "mode": nm, "optional": e["optional"]}

    paths = list(by_path.keys())
    if broken != "agent-state-allows-overlap":
        for i in range(len(paths)):
            for j in range(i + 1, len(paths)):
                if overlaps(paths[i], paths[j]):
                    sys.stderr.write(f"refusing: overlapping agent-state {paths[i]} and {paths[j]}\n")
                    sys.exit(2)
            for em in ext_mounts:
                if overlaps(paths[i], posixpath.normpath(em)):
                    sys.stderr.write(f"refusing: agent-state {paths[i]} overlaps {em}\n")
                    sys.exit(2)

    apply_store(sdir, sbx_dir, store_key, list(by_path.values()), has_hooks, broken)


def cmd_recreate(args):
    sdir, sbx_dir, broken = args[0], args[1], args[2]
    cfg_path = os.path.join(sbx_dir, "agent-state.json")
    if not os.path.exists(cfg_path):
        return
    with open(cfg_path, "r") as f:
        cfg = json.load(f)
    if cfg.get("store") == "off":
        return
    if broken == "agent-state-loses-on-recreate":
        sroot = store_root(sdir, cfg["store"])
        if os.path.exists(sroot):
            shutil.rmtree(sroot)
    apply_store(sdir, sbx_dir, cfg["store"], cfg["entries"], cfg.get("has_hooks", False), broken)


def cmd_exec(args):
    sdir, sbx_dir, sub = args[0], args[1], args[2]
    rest = args[3:]
    cfg_path = os.path.join(sbx_dir, "agent-state.json")
    if not os.path.exists(cfg_path):
        sys.exit(1)
    with open(cfg_path, "r") as f:
        cfg = json.load(f)

    if sub == "hook-log":
        sys.stdout.write("\n".join(cfg.get("hook_log", [])))
        return

    if cfg.get("store") == "off":
        sys.exit(1)

    sroot = store_root(sdir, cfg["store"])
    meta_path = os.path.join(sroot, ".meta.json")
    with open(meta_path, "r") as f:
        meta = json.load(f)

    declared = {e["path"]: e for e in cfg["entries"]}

    def resolve_path(p):
        cp = posixpath.normpath(p)
        if cp == SIBLING:
            if cfg.get("siblings_clobbered"):
                return None, None
            return "sibling", None
        # Check declared entries (or all entries if broken exposes_undeclared)
        pool = meta if cfg.get("exposes_undeclared") else declared
        for dp in pool:
            base = os.path.join(sroot, "data", entry_slot(dp))
            if cp == dp:
                return base, dp
            if cp.startswith(dp + "/") and pool[dp]["kind"] == "dir":
                rel = cp[len(dp) + 1:]
                return os.path.join(base, rel), dp
        return None, None

    if sub == "stat":
        p = posixpath.normpath(rest[0])
        target, dp = resolve_path(p)
        if not target or not os.path.exists(target):
            sys.exit(1)
        m = meta[dp]["mode"] if p == dp and dp in meta else f"{stat.S_IMODE(os.stat(target).st_mode):04o}"
        kind = "dir" if os.path.isdir(target) else "file"
        sys.stdout.write(f"{kind}:{m}")
    elif sub == "read":
        p = posixpath.normpath(rest[0])
        target, _ = resolve_path(p)
        if target == "sibling":
            sys.stdout.write("image-sibling")
            return
        if not target or not os.path.isfile(target):
            sys.exit(1)
        with open(target, "r") as f:
            sys.stdout.write(f.read())
    elif sub == "write":
        p = posixpath.normpath(rest[0])
        val = rest[1] if len(rest) > 1 else ""
        target, _ = resolve_path(p)
        if not target or target == "sibling":
            sys.exit(1)
        os.makedirs(os.path.dirname(target), exist_ok=True)
        with open(target, "w") as f:
            f.write(val)
    elif sub == "replace":
        p = posixpath.normpath(rest[0])
        val = rest[1] if len(rest) > 1 else ""
        target, _ = resolve_path(p)
        if not target or target == "sibling":
            sys.exit(1)
        os.makedirs(os.path.dirname(target), exist_ok=True)
        tmp = target + ".kit-tck-tmp"
        with open(tmp, "w") as f:
            f.write(val)
        os.replace(tmp, target)
    elif sub == "chmod":
        p = posixpath.normpath(rest[0])
        mode_str = norm_mode(rest[1])
        target, dp = resolve_path(p)
        if not target or target == "sibling":
            sys.exit(1)
        if p == dp and dp in meta:
            meta[dp]["mode"] = mode_str
            with open(meta_path, "w") as f:
                json.dump(meta, f)
    else:
        sys.exit(1)


def cmd_rm_store(args):
    sdir, store_key = args[0], args[1]
    sroot = store_root(sdir, store_key)
    if os.path.exists(sroot):
        shutil.rmtree(sroot)


def main():
    verb = sys.argv[1]
    if verb == "create":
        cmd_create(sys.argv[2:])
    elif verb == "recreate":
        cmd_recreate(sys.argv[2:])
    elif verb == "exec":
        cmd_exec(sys.argv[2:])
    elif verb == "rm-store":
        cmd_rm_store(sys.argv[2:])
    else:
        sys.exit(2)


if __name__ == "__main__":
    main()
