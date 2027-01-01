"""Reproducible private source candidate; no credentials or runtime included."""
import argparse
import hashlib
import json
import os
import stat
from pathlib import Path
from tempfile import TemporaryDirectory
from zipfile import ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
MAX_SOURCE_BYTES = 2 * 1024 * 1024
MAX_TOTAL_BYTES = 8 * 1024 * 1024
FILES = ("README.md", "go.mod", "gateway.go", "gateway_test.go",
         "gateway_bearer_spacing_test.go",
         "gateway_errors_test.go", "gateway_local_compatibility_test.go",
         "gateway_cache_test.go", "cmd/gateway/main.go", "cmd/gateway/main_test.go",
         "docs/CANDIDATO.md", "docs/ENGENHARIA_REVERSA.md", "docs/GUIA_DE_VALIDACAO.md",
         ".github/workflows/ci.yml", "scripts/package_candidate.py", "scripts/test_candidate.py")


def fingerprint(info):
    return (info.st_dev, info.st_ino, info.st_mode, info.st_nlink,
            info.st_size, info.st_mtime_ns, info.st_ctime_ns)


def check_go_sources():
    # Keep distribution explicit, but fail closed if a new Go source/test
    # would be silently excluded from the archive.
    sources = {
        path.relative_to(ROOT).as_posix()
        for path in ROOT.rglob("*.go")
        if not any(part.startswith(".") for part in path.relative_to(ROOT).parts)
    }
    if sources != {name for name in FILES if name.endswith(".go")}:
        raise ValueError("Go source files differ from the candidate allowlist")


def collect_sources():
    check_go_sources()
    entries = {}
    collected = {}
    total = 0
    for name in FILES:
        path = ROOT / name
        before = path.lstat()
        if path.resolve() != path or not stat.S_ISREG(before.st_mode):
            raise ValueError("candidate requires regular source files")
        flags = os.O_RDONLY | getattr(os, "O_BINARY", 0)
        flags |= getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_NONBLOCK", 0)
        with os.fdopen(os.open(path, flags), "rb") as source:
            info = os.fstat(source.fileno())
            if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
                raise ValueError("candidate requires regular source files with one hard link")
            if info.st_size > MAX_SOURCE_BYTES:
                raise ValueError("candidate source size exceeds 2 MiB")
            data = source.read(MAX_SOURCE_BYTES + 1)
            if len(data) > MAX_SOURCE_BYTES:
                raise ValueError("candidate source size exceeds 2 MiB")
            after = os.fstat(source.fileno())
            try:
                current = path.lstat()
            except OSError:
                raise ValueError("candidate source changed during read") from None
            if (len(data) != info.st_size or fingerprint(before) != fingerprint(info)
                    or fingerprint(info) != fingerprint(after)
                    or fingerprint(after) != fingerprint(current)):
                raise ValueError("candidate source changed during read")
            total += len(data)
            if total > MAX_TOTAL_BYTES:
                raise ValueError("candidate total source size exceeds 8 MiB")
            entries[name] = data
            collected[name] = fingerprint(after)
    # A previously collected file may change while a later one is read.
    # Recheck the whole set before creating a candidate in an exclusive path.
    for name, expected in collected.items():
        path = ROOT / name
        try:
            current = path.lstat()
            if path.resolve() != path or fingerprint(current) != expected:
                raise ValueError("candidate source changed during collection")
        except (OSError, RuntimeError):
            raise ValueError("candidate source changed during collection") from None
    check_go_sources()
    return entries, collected


def build(destination):
    entries, collected = collect_sources()
    entries["MANIFEST.json"] = (json.dumps({"version": "0.1.2", "status": "internal-source-candidate",
        "sha256": {name: hashlib.sha256(data).hexdigest() for name, data in entries.items()}},
        sort_keys=True, indent=2) + "\n").encode()
    # Finish the archive in a private sibling directory before publishing.
    # The exclusive hard link cannot replace an existing destination, even
    # if an independent writer creates it during archive generation.
    destination = Path(destination)
    flags = os.O_RDWR | os.O_CREAT | os.O_EXCL | getattr(os, "O_BINARY", 0)
    with TemporaryDirectory(prefix=".gateway-package-", dir=destination.parent) as private:
        staged = Path(private) / "candidate.zip"
        with os.fdopen(os.open(staged, flags, 0o600), "w+b") as target:
            with ZipFile(target, "w") as archive:
                for name, data in sorted(entries.items()):
                    entry = ZipInfo(name, (1980, 1, 1, 0, 0, 0))
                    entry.create_system = 3
                    entry.external_attr = 0o100644 << 16
                    archive.writestr(entry, data)
            target.flush()
            os.fsync(target.fileno())
            target.seek(0)
            with ZipFile(target) as archive:
                if (sorted(archive.namelist()) != sorted(entries)
                        or archive.testzip() is not None
                        or any(archive.read(name) != data for name, data in entries.items())):
                    raise ValueError("candidate archive validation failed")
            target.seek(0)
            digest = hashlib.sha256(target.read()).hexdigest()
        # Detect source changes during ZIP creation before making it visible.
        verified, current = collect_sources()
        if current != collected or any(verified[name] != entries[name] for name in verified):
            raise ValueError("candidate source changed during archive creation")
        os.link(staged, destination)
        return digest


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output",type=Path)
    print(build(parser.parse_args().output))
