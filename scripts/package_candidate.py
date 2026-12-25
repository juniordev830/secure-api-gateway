"""Reproducible private source candidate; no credentials or runtime included."""
import argparse
import hashlib
import json
from pathlib import Path
from zipfile import ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
FILES = ("README.md", "go.mod", "gateway.go", "gateway_test.go",
         "gateway_bearer_spacing_test.go",
         "gateway_errors_test.go", "gateway_local_compatibility_test.go",
         "gateway_cache_test.go", "cmd/gateway/main.go", "cmd/gateway/main_test.go",
         "docs/CANDIDATO.md", "docs/ENGENHARIA_REVERSA.md", "docs/GUIA_DE_VALIDACAO.md",
         ".github/workflows/ci.yml", "scripts/package_candidate.py", "scripts/test_candidate.py")


def build(destination):
    # Keep distribution explicit, but fail closed if a new Go source/test
    # would be silently excluded from the archive.
    sources = {
        path.relative_to(ROOT).as_posix()
        for path in ROOT.rglob("*.go")
        if not any(part.startswith(".") for part in path.relative_to(ROOT).parts)
    }
    if sources != {name for name in FILES if name.endswith(".go")}:
        raise ValueError("Go source files differ from the candidate allowlist")
    entries = {}
    for name in FILES:
        path = ROOT / name
        if path.resolve() != path or not path.is_file():
            raise ValueError("candidate requires regular source files")
        entries[name] = path.read_bytes()
    entries["MANIFEST.json"] = (json.dumps({"version": "0.1.2", "status": "internal-source-candidate",
        "sha256": {name: hashlib.sha256(data).hexdigest() for name, data in entries.items()}},
        sort_keys=True, indent=2) + "\n").encode()
    with ZipFile(destination,"x") as archive:
        for name,data in sorted(entries.items()):
            entry = ZipInfo(name,(1980,1,1,0,0,0))
            entry.create_system = 3
            entry.external_attr = 0o100644 << 16
            archive.writestr(entry,data)
    return hashlib.sha256(destination.read_bytes()).hexdigest()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output",type=Path)
    print(build(parser.parse_args().output))
