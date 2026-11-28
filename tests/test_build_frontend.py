"""Stdlib-only checks for the fixed-list, byte-preserving frontend build."""
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class FrontendBuildTests(unittest.TestCase):
    def run_build(self, root, *args):
        return subprocess.run(
            [sys.executable, str(root / "scripts/build_frontend.py"), *args],
            cwd=root, capture_output=True, text=True, check=False,
        )

    def copy_tree(self):
        temporary = tempfile.TemporaryDirectory(dir=os.environ.get("TMPDIR"))
        self.addCleanup(temporary.cleanup)
        root = Path(temporary.name)
        shutil.copytree(ROOT / "frontend", root / "frontend")
        (root / "scripts").mkdir()
        shutil.copy2(ROOT / "scripts/build_frontend.py", root / "scripts/build_frontend.py")
        target = root / "internal/webpanel/assets"
        target.mkdir(parents=True)
        shutil.copy2(ROOT / "internal/webpanel/assets/app.js", target / "app.js")
        return root, target / "app.js"

    def test_checked_in_bundle_matches_sources(self):
        result = self.run_build(ROOT, "--check")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_check_rejects_bundle_edits_without_writing(self):
        root, bundle = self.copy_tree()
        stale = bundle.read_bytes() + b"\n// direct generated-file edit\n"
        bundle.write_bytes(stale)
        result = self.run_build(root, "--check")
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("out of date", result.stderr)
        self.assertEqual(bundle.read_bytes(), stale)
        result = self.run_build(root)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertNotEqual(bundle.read_bytes(), stale)
        self.assertEqual(self.run_build(root, "--check").returncode, 0)

    def test_source_edits_require_regeneration_and_keep_raw_bytes(self):
        root, bundle = self.copy_tree()
        source = root / "frontend/06-session-bootstrap.js"
        changed = source.read_bytes().replace(b"  function message(", b"  // source-only edit\r\n  function message(", 1)
        source.write_bytes(changed)
        original = bundle.read_bytes()
        result = self.run_build(root, "--check")
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertEqual(bundle.read_bytes(), original)
        self.assertEqual(self.run_build(root).returncode, 0)
        self.assertIn(b"// source-only edit\r\n", bundle.read_bytes())
        self.assertEqual(self.run_build(root, "--check").returncode, 0)

    def test_equation_fragment_is_a_required_fixed_input(self):
        root, bundle = self.copy_tree()
        source = root / "frontend/05-equation-events.js"
        original = bundle.read_bytes()
        source.write_bytes(source.read_bytes() + b"\n// equation-source-change\r\n")
        self.assertEqual(self.run_build(root, "--check").returncode, 1)
        self.assertEqual(bundle.read_bytes(), original)
        self.assertEqual(self.run_build(root).returncode, 0)
        self.assertIn(b"// equation-source-change\r\n", bundle.read_bytes())
        source.unlink()
        self.assertEqual(self.run_build(root, "--check").returncode, 1)

    def test_missing_input_and_output_fail_without_rewriting(self):
        root, bundle = self.copy_tree()
        original = bundle.read_bytes()
        (root / "frontend/03-diagnostics.js").unlink()
        result = self.run_build(root, "--check")
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("03-diagnostics.js", result.stderr)
        self.assertEqual(bundle.read_bytes(), original)
        root, bundle = self.copy_tree()
        bundle.unlink()
        result = self.run_build(root, "--check")
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertFalse(bundle.exists())
        self.assertEqual(self.run_build(root).returncode, 0)
        self.assertEqual(self.run_build(root, "--check").returncode, 0)

    def test_manifest_ignores_unlisted_files_and_is_cwd_independent(self):
        root, bundle = self.copy_tree()
        expected = bundle.read_bytes()
        (root / "frontend/00-not-an-input.js").write_bytes(b"not JavaScript\r\n")
        result = subprocess.run(
            [sys.executable, str(root / "scripts/build_frontend.py"), "--check"],
            cwd=root.parent, capture_output=True, text=True, check=False,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.run_build(root).returncode, 0)
        self.assertEqual(bundle.read_bytes(), expected)


if __name__ == "__main__":
    unittest.main()
