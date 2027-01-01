"""Verify archive and clean, offline Go build and loopback HTTP smoke."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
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

    @unittest.skipUnless(os.name == "posix", "POSIX permissions and links")
    def test_candidate_private_permissions_and_existing_destination(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            output = root / "private.zip"
            previous_umask = os.umask(0o022)
            try:
                build(output)
            finally:
                os.umask(previous_umask)
            self.assertEqual(stat.S_IMODE(output.stat().st_mode), 0o600)
            original = output.read_bytes()
            alias = root / "alias.zip"
            alias.symlink_to(output)
            for destination in (output, alias):
                with self.assertRaises(FileExistsError):
                    build(destination)
            self.assertTrue(alias.is_symlink())
            self.assertEqual(output.read_bytes(), original)

    @unittest.skipUnless(os.name == "posix", "POSIX hard links")
    def test_candidate_refuses_hardlinked_source(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            checkout = root / "checkout"
            checkout.mkdir()
            for name in FILES:
                destination = checkout / name
                destination.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(ROOT / name, destination)
            original = root / "synthetic-private.txt"
            original.write_bytes(b"synthetic fixture outside checkout")
            readme = checkout / "README.md"
            readme.unlink()
            os.link(original, readme)
            output = root / "blocked.zip"
            with patch("package_candidate.ROOT", checkout):
                with self.assertRaisesRegex(ValueError, "regular"):
                    build(output)
            self.assertFalse(output.exists())
            self.assertEqual(original.read_bytes(), b"synthetic fixture outside checkout")
            self.assertTrue(original.samefile(readme))

    def test_candidate_source_size_boundary(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            checkout = root / "checkout"
            for name in FILES:
                destination = checkout / name
                destination.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(ROOT / name, destination)
            readme = checkout / "README.md"
            limit = 2 * 1024 * 1024
            readme.write_bytes(b"x" * limit)
            with patch("package_candidate.ROOT", checkout):
                output = root / "at-limit.zip"
                build(output)
                with ZipFile(output) as archive:
                    self.assertEqual(archive.getinfo("README.md").file_size, limit)
                readme.write_bytes(b"x" * (limit + 1))
                blocked = root / "above-limit.zip"
                with self.assertRaisesRegex(ValueError, "source size"):
                    build(blocked)
                self.assertFalse(blocked.exists())
                self.assertEqual(readme.stat().st_size, limit + 1)

    def test_candidate_rejects_source_growth_after_descriptor_check(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            checkout = root / "checkout"
            for name in FILES:
                destination = checkout / name
                destination.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(ROOT / name, destination)
            readme = checkout / "README.md"
            readme.write_bytes(b"x")
            initial = readme.stat()
            actual_fstat = os.fstat
            grown = False

            def grow_after_stat(fd):
                nonlocal grown
                info = actual_fstat(fd)
                if not grown and os.path.samestat(info, initial):
                    grown = True
                    with readme.open("ab") as source:
                        source.write(b"x" * (2 * 1024 * 1024))
                return info

            output = root / "blocked.zip"
            with patch("package_candidate.ROOT", checkout), patch("package_candidate.os.fstat", side_effect=grow_after_stat):
                with self.assertRaisesRegex(ValueError, "source size"):
                    build(output)
            self.assertTrue(grown)
            self.assertFalse(output.exists())

    @unittest.skipUnless(os.name == "posix", "POSIX permits replacing an open file")
    def test_candidate_rejects_source_changes_during_read(self):
        for operation in ("append", "replace"):
            with self.subTest(operation=operation), TemporaryDirectory() as tmp:
                root = Path(tmp)
                checkout = root / "checkout"
                for name in FILES:
                    destination = checkout / name
                    destination.parent.mkdir(parents=True, exist_ok=True)
                    shutil.copyfile(ROOT / name, destination)
                readme = checkout / "README.md"
                readme.write_bytes(b"fictional content")
                initial = readme.stat()
                actual_fstat = os.fstat
                changed = False

                def change_after_stat(fd):
                    nonlocal changed
                    info = actual_fstat(fd)
                    if not changed and os.path.samestat(info, initial):
                        changed = True
                        if operation == "append":
                            with readme.open("ab") as source:
                                source.write(b" changed")
                        else:
                            replacement = root / "replacement"
                            replacement.write_bytes(b"fictional replacement")
                            replacement.replace(readme)
                    return info

                output = root / "blocked.zip"
                with patch("package_candidate.ROOT", checkout), patch("package_candidate.os.fstat", side_effect=change_after_stat):
                    with self.assertRaisesRegex(ValueError, "source changed"):
                        build(output)
                self.assertTrue(changed)
                self.assertFalse(output.exists())

    def test_candidate_rechecks_all_collected_sources(self):
        for operation in ("update previous source", "add Go source"):
            with self.subTest(operation=operation), TemporaryDirectory() as tmp:
                root = Path(tmp)
                checkout = root / "checkout"
                for name in FILES:
                    destination = checkout / name
                    destination.parent.mkdir(parents=True, exist_ok=True)
                    shutil.copyfile(ROOT / name, destination)
                readme = checkout / "README.md"
                readme.write_bytes(b"synthetic documentation v1")
                next_source = checkout / "go.mod"
                added = checkout / "new_fixture.go"
                original_open = os.open
                changed = False

                def change_before_next_read(path, flags, *args, **kwargs):
                    nonlocal changed
                    if not changed and path == next_source:
                        changed = True
                        if operation == "update previous source":
                            readme.write_bytes(b"synthetic revised documentation v2")
                        else:
                            added.write_text("package gateway\n", encoding="utf-8")
                    return original_open(path, flags, *args, **kwargs)

                output = root / "blocked.zip"
                with patch("package_candidate.ROOT", checkout), patch(
                    "package_candidate.os.open", side_effect=change_before_next_read
                ):
                    with self.assertRaisesRegex(ValueError, "source changed|Go source"):
                        build(output)
                self.assertTrue(changed)
                self.assertFalse(output.exists())
                if operation == "update previous source":
                    self.assertEqual(readme.read_bytes(), b"synthetic revised documentation v2")
                else:
                    self.assertEqual(added.read_text(encoding="utf-8"), "package gateway\n")

    def test_candidate_unpublished_until_archive_complete(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            output = root / "candidate.zip"
            original_write = ZipFile.writestr

            def verify_unpublished(archive, *args, **kwargs):
                self.assertFalse(output.exists(), "partial archive is already public")
                return original_write(archive, *args, **kwargs)

            with patch("package_candidate.ZipFile.writestr", autospec=True,
                       side_effect=verify_unpublished):
                build(output)
            with ZipFile(output) as archive:
                self.assertIsNone(archive.testzip())
            self.assertEqual(list(root.iterdir()), [output])

    def test_candidate_preserves_concurrent_destination(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            output = root / "candidate.zip"
            original_write = ZipFile.writestr
            written = False

            def create_destination(archive, *args, **kwargs):
                nonlocal written
                if not written:
                    written = True
                    output.write_bytes(b"synthetic independent archive")
                return original_write(archive, *args, **kwargs)

            with patch("package_candidate.ZipFile.writestr", autospec=True,
                       side_effect=create_destination):
                with self.assertRaises(FileExistsError):
                    build(output)
            self.assertEqual(output.read_bytes(), b"synthetic independent archive")
            self.assertEqual(list(root.iterdir()), [output])

    def test_failed_archive_write_removes_incomplete_candidate(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            output = root / "candidate.zip"
            previous = root / "previous.zip"
            previous.write_bytes(b"previous valid candidate")
            with patch("package_candidate.ZipFile.writestr", side_effect=OSError("synthetic write failure")):
                with self.assertRaisesRegex(OSError, "synthetic write failure"):
                    build(output)
            self.assertFalse(output.exists())
            self.assertEqual(previous.read_bytes(), b"previous valid candidate")
            # A retry to the same destination must be possible.
            build(output)
            with ZipFile(output) as archive:
                self.assertIsNone(archive.testzip())

    @unittest.skipUnless(os.name == "posix", "POSIX permits replacing an open file")
    def test_failed_write_preserves_replacement_destination(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            output = root / "candidate.zip"
            replacement = root / "replacement.zip"
            replacement.write_bytes(b"replacement fixture")

            def fail_after_replacement(*args, **kwargs):
                replacement.replace(output)
                raise OSError("synthetic write failure")

            with patch("package_candidate.ZipFile.writestr", side_effect=fail_after_replacement):
                with self.assertRaisesRegex(OSError, "synthetic write failure"):
                    build(output)
            self.assertEqual(output.read_bytes(), b"replacement fixture")

    def test_candidate_aggregate_limit(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            checkout = root / "checkout"
            for name in FILES:
                destination = checkout / name
                destination.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(ROOT / name, destination)
            for name in FILES[:5]:
                (checkout / name).write_bytes(b"x" * (2 * 1024 * 1024))
            output = root / "blocked.zip"
            with patch("package_candidate.ROOT", checkout):
                with self.assertRaisesRegex(ValueError, "total"):
                    build(output)
            self.assertFalse(output.exists())

    def test_candidate_rejects_source_change_during_archive(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            checkout = root / "checkout"
            for name in FILES:
                destination = checkout / name
                destination.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(ROOT / name, destination)
            output = root / "blocked.zip"
            original_write = ZipFile.writestr
            def write_and_change(archive, *args, **kwargs):
                (checkout / "README.md").write_bytes(b"synthetic revision")
                return original_write(archive, *args, **kwargs)
            with patch("package_candidate.ROOT", checkout), patch(
                "package_candidate.ZipFile.writestr", autospec=True,
                side_effect=write_and_change
            ):
                with self.assertRaisesRegex(ValueError, "source changed"):
                    build(output)
            self.assertFalse(output.exists())

    def test_candidate_refuses_sync_failure(self):
        with TemporaryDirectory() as tmp:
            output = Path(tmp) / "blocked.zip"
            with patch("package_candidate.os.fsync", side_effect=OSError("sync failed")):
                with self.assertRaisesRegex(OSError, "sync failed"):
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
