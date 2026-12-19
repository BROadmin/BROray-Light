"""Exercise the documented shell selector without downloading or installing anything."""
import subprocess
import unittest
from pathlib import Path


GUIDE = Path(__file__).resolve().parents[2] / "docs" / "INSTALL-GO.md"
TARGETS = {
    "aarch64-3.10": "arm64",
    "armv7-3.2": "armv7",
    "mips-3.4": "mips",
    "mipsel-3.4": "mipsel",
}


class InstallArchitecture(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        guide = GUIDE.read_text(encoding="utf-8")
        start = guide.index("  arches=$(opkg print-architecture)")
        end = guide.index("  name=broray-light-", start)
        cls.script = (
            'set -eu\n'
            'fail() { exit 1; }\n'
            'opkg() { [ "$1" = print-architecture ] && cat; }\n'
            + guide[start:end]
            + 'printf "%s" "$target"\n'
        )

    def check_selection(self, rows, expected=None):
        result = subprocess.run(
            ["sh", "-c", self.script], input=rows.encode(), capture_output=True, timeout=5
        )
        self.assertEqual(result.returncode, 1 if expected is None else 0, result.stderr)
        self.assertEqual(result.stdout, (expected or "").encode())

    def test_supported(self):
        for arch, target in TARGETS.items():
            base = f"arch {arch} 150\n"
            extra = f"arch {arch}_kn 200\n"
            for rows in (base, base + extra, extra + base, base + base + extra + extra):
                with self.subTest(rows=rows):
                    self.check_selection("arch all 100\n" + rows, target)

    def test_ambiguous_or_unknown(self):
        for names in (
            [], ["all", "noarch"], ["unknown"], ["aarch64-3.10_kn"],
            ["mips-3.4", "mipsel-3.4"], ["mips-3.4", "mipsel-3.4_kn"],
            ["armv7-3.2", "armv7-3.2_kn", "unknown"],
            ["armv7-3.2", "armv7-3.2_kn", "armv7-3.2_kn_kn"],
        ):
            with self.subTest(names=names):
                self.check_selection("".join(f"arch {name} 150\n" for name in names))


if __name__ == "__main__":
    unittest.main()
