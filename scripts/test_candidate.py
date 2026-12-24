"""Verify archive and clean, offline Go build and loopback HTTP smoke."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
from tempfile import TemporaryDirectory
import unittest
from zipfile import ZipFile
from package_candidate import FILES, build


class CandidateTest(unittest.TestCase):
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
                self.assertEqual(set(archive.namelist()),set(FILES) | {"MANIFEST.json"})
                self.assertEqual(set(manifest["sha256"]),set(FILES))
                for name, expected in manifest["sha256"].items():
                    self.assertEqual(hashlib.sha256(archive.read(name)).hexdigest(),expected)
                archive.extractall(clean)
            env = {**os.environ,"GOTOOLCHAIN":"local","GOPROXY":"off","GOSUMDB":"off"}
            subprocess.run(["go","build","-o",str(root / "gateway"),"./cmd/gateway"],cwd=clean,env=env,check=True)
            subprocess.run(["go","test","-run","TestGatewayLoopbackSmoke|TestProtectedResponsesNeverAllowCaching|TestProxyDiscardsLateCacheTrailers","-v","./..."],cwd=clean,env=env,check=True)
            print(f"Candidate 2x: {a.stat().st_size} bytes SHA256 {digest}")


if __name__ == "__main__":
    unittest.main()
