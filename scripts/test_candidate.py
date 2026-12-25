"""Verify archive and clean, offline Go build and loopback HTTP smoke."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch
from zipfile import ZipFile
from package_candidate import FILES, ROOT, build


class CandidateTest(unittest.TestCase):
    def test_go_sources_are_packaged(self):
        # The allowlist is explicit on purpose, but must not silently omit
        # a newly added Go source or regression test from the candidate.
        sources = {
            path.relative_to(ROOT).as_posix()
            for path in ROOT.rglob("*.go")
            if not any(part.startswith(".") for part in path.relative_to(ROOT).parts)
        }
        self.assertEqual({name for name in FILES if name.endswith(".go")}, sources)

    def test_rejects_unlisted_go_source(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            for name in FILES:
                destination = root / name
                destination.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(ROOT / name, destination)
            (root / "future_regression_test.go").write_text("package gateway\n")
            output = root / "invalid.zip"
            with patch("package_candidate.ROOT", root):
                with self.assertRaisesRegex(ValueError, "Go source"):
                    build(output)
            self.assertFalse(output.exists())

    def test_candidate(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            a,b = root / "a.zip",root / "b.zip"
            digest = build(a)
            self.assertEqual(build(b),digest)
            self.assertEqual(a.read_bytes(),b.read_bytes())
            with self.assertRaises(FileExistsError):
                build(a)
            clean = root / "clean"
            with ZipFile(a) as archive:
                self.assertIsNone(archive.testzip())
                manifest = json.loads(archive.read("MANIFEST.json"))
                self.assertEqual(manifest["version"], "0.1.2")
                self.assertEqual(set(archive.namelist()),set(FILES) | {"MANIFEST.json"})
                self.assertEqual(set(manifest["sha256"]),set(FILES))
                for name, expected in manifest["sha256"].items():
                    self.assertEqual(hashlib.sha256(archive.read(name)).hexdigest(),expected)
                archive.extractall(clean)
            env = {**os.environ,"GOTOOLCHAIN":"local","GOPROXY":"off","GOSUMDB":"off"}
            rebuilt = root / "rebuilt.zip"
            subprocess.run([sys.executable, "scripts/package_candidate.py", str(rebuilt)],cwd=clean,env=env,check=True)
            self.assertEqual(a.read_bytes(),rebuilt.read_bytes())
            # The source archive has no Git metadata; do not pick up VCS
            # information from an unrelated parent working directory.
            subprocess.run(["go","build","-buildvcs=false","-o",str(root / "gateway"),"./cmd/gateway"],cwd=clean,env=env,check=True)
            subprocess.run(["go","test","-buildvcs=false","-race","-count=1","-v","./..."],cwd=clean,env=env,check=True)
            print(f"Candidate 2x: {a.stat().st_size} bytes SHA256 {digest}")


if __name__ == "__main__":
    unittest.main()
