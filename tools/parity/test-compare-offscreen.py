import pathlib
import runpy
import struct
import subprocess
import sys
import tempfile
import unittest
import zlib


def write_png(path, *pixels):
    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data))

    path.write_bytes(
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", struct.pack(">IIBBBBB", len(pixels), 1, 8, 6, 0, 0, 0))
        + chunk(b"IDAT", zlib.compress(b"\0" + b"".join(pixels)))
        + chunk(b"IEND", b"")
    )


class PixelComparisonTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        directory = tempfile.TemporaryDirectory()
        cls.addClassCleanup(directory.cleanup)
        cls.executable = pathlib.Path(directory.name) / "compare"
        source = pathlib.Path(__file__).with_name("compare-offscreen.swift")
        subprocess.run(["swiftc", str(source), "-o", str(cls.executable)], check=True)

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.golden = pathlib.Path(directory.name) / "golden.png"
        self.actual = self.golden.with_name("actual.png")
        self.diff = self.golden.with_name("diff.png")
        self.black = b"\0\0\0\xff"
        self.white = b"\xff" * 4
        write_png(self.golden, self.white, self.white)

    def compare(self, *arguments, output=None):
        return subprocess.run(
            [self.executable, self.golden, self.actual, output or self.diff, *arguments],
            capture_output=True, text=True,
        )

    def test_exact_match(self):
        write_png(self.actual, self.white, self.white)
        result = self.compare()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("0/2 pixels differ (limit 0)", result.stdout)
        self.assertTrue(self.diff.is_file())

    def test_one_changed_pixel_fails_by_default(self):
        write_png(self.actual, self.black, self.white)
        result = self.compare()
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("1/2 pixels differ (limit 0)", result.stdout)
        self.assertTrue(self.diff.is_file())

    def test_limit_and_image_size(self):
        write_png(self.actual, self.black, self.white)
        result = self.compare("1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("1/2 pixels differ (limit 1)", result.stdout)
        write_png(self.actual, self.white)
        result = self.compare()
        self.assertEqual(result.returncode, 2)
        self.assertIn("Size mismatch", result.stderr)

    def test_missing_golden_and_existing_output(self):
        write_png(self.actual, self.white, self.white)
        original = self.golden.read_bytes()
        result = self.compare(output=self.golden)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(self.golden.read_bytes(), original)
        self.golden.unlink()
        result = self.compare()
        self.assertEqual(result.returncode, 2)
        self.assertIn("Cannot decode image", result.stderr)
        self.assertFalse(self.diff.exists())

    def test_perceptual_threshold_and_ssim(self):
        write_png(self.actual, self.white, self.white)
        exact = subprocess.run(
            [self.executable, "--perceptual", self.golden, self.actual, self.diff],
            capture_output=True, text=True,
        )
        self.assertEqual(exact.returncode, 0, exact.stderr)
        self.assertIn("0/2 (0.0000%); SSIM: 1.000000", exact.stdout)
        self.assertTrue(self.diff.is_file())
        self.diff.unlink()

        write_png(self.actual, b"\xfe\xfe\xfe\xff", self.black)
        changed = subprocess.run(
            [self.executable, "--perceptual", self.golden, self.actual, self.diff],
            capture_output=True, text=True,
        )
        self.assertEqual(changed.returncode, 0, changed.stderr)
        self.assertIn("1/2 (50.0000%); SSIM:", changed.stdout)
        self.assertLess(float(changed.stdout.split("SSIM:")[1]), 0.95)

    def test_perceptual_detects_color_change_at_equal_luma(self):
        write_png(self.golden, bytes([255, 0, 0, 255]))
        write_png(self.actual, bytes([0, 76, 0, 255]))
        result = subprocess.run(
            [self.executable, "--perceptual", self.golden, self.actual, self.diff],
            capture_output=True, text=True,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("1/1 (100.0000%); SSIM:", result.stdout)
        self.assertGreater(float(result.stdout.split("SSIM:")[1]), 0.9999)

    def test_heatmap_retains_perceptual_metrics(self):
        write_png(self.actual, self.black, self.white)
        edge = subprocess.check_output(
            [self.executable, "--perceptual", self.golden, self.actual, self.diff], text=True,
        )
        heatmap = self.diff.with_name("heatmap.png")
        colored = subprocess.check_output(
            [self.executable, "--heatmap", self.golden, self.actual, heatmap], text=True,
        )
        self.assertEqual(colored, edge)
        self.assertNotEqual(heatmap.read_bytes(), self.diff.read_bytes())

    def test_live_capture_csv_with_missing_after(self):
        root = self.golden.parent
        scene = root / "light-classic/workspace"
        scene.mkdir(parents=True)
        for phase in ("rex", "before"):
            write_png(scene / f"{phase}.png", self.white, self.white)
            (scene / f"{phase}.bounds.json").write_text('{"x":10,"y":20,"width":2,"height":1}')
        script = pathlib.Path(__file__).with_name("capture-live.py")
        report = root / "metrics.csv"
        subprocess.run([sys.executable, script, root, "compare", self.executable, report], check=True)
        self.assertEqual(report.read_text().splitlines()[-1], "light-classic,workspace,0.0000,1.000000,,")

    def test_live_capture_rejects_legacy_ax_geometry_but_allows_unmeasured_nodes(self):
        script = pathlib.Path(__file__).with_name("capture-live.py")
        validate = runpy.run_path(str(script))["validate_ax_geometry"]
        with self.assertRaisesRegex(ValueError, "missing frame fields"):
            validate({"frame": None, "children": [{"children": []}]})
        self.assertFalse(validate({"frame": None, "children": []}))
        self.assertTrue(validate({
            "frame": None,
            "children": [{"frame": {"x": 0, "y": 0, "width": 1, "height": 1}, "children": []}],
        }))

    def test_live_comparison_uses_pinned_rex_reference(self):
        root = self.golden.parent
        candidate = root / "current/light-classic/workspace"
        reference = root / "baseline/light-classic/workspace"
        for scene, phase, color in ((candidate, "rex", self.white),
                                    (candidate, "after", self.black),
                                    (reference, "rex", self.black)):
            scene.mkdir(parents=True, exist_ok=True)
            write_png(scene / f"{phase}.png", color, color)
            (scene / f"{phase}.bounds.json").write_text('{"x":10,"y":20,"width":2,"height":1}')
        script = pathlib.Path(__file__).with_name("capture-live.py")
        report = root / "metrics.csv"
        command = [sys.executable, script, root / "current", "compare", self.executable,
                   report, "--reference-root", root / "baseline"]
        subprocess.run(command, check=True)
        self.assertEqual(report.read_text().splitlines()[-1], "light-classic,workspace,,,0.0000,1.000000")
        (reference / "rex.png").unlink()
        result = subprocess.run(command, capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Missing pinned reference", result.stderr)


if __name__ == "__main__":
    unittest.main()
