#!/usr/bin/env python3
"""Test embedded release commands offline; never call the real GitHub CLI."""
import base64
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import textwrap
import unittest

ROOT = Path(__file__).resolve().parent.parent
WORKFLOW = ROOT / ".github/workflows/release.yml"


def step_script(name):
    lines = WORKFLOW.read_text().splitlines()
    start = lines.index("      - name: " + name) + 1
    while lines[start] != "        run: |":
        start += 1
    end = start + 1
    while end < len(lines) and (not lines[end].strip() or lines[end].startswith("          ")):
        end += 1
    return textwrap.dedent("\n".join(lines[start + 1:end]))


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        (ROOT / "build").mkdir(exist_ok=True)
        self.temp = tempfile.TemporaryDirectory(prefix="release-tests-", dir=ROOT / "build")
        self.addCleanup(self.temp.cleanup)
        self.work = Path(self.temp.name)
        scripts = self.work / "scripts"
        scripts.mkdir()
        for name in ("release.py", "install.sh", "install.ps1", "install.cmd"):
            shutil.copyfile(ROOT / "scripts" / name, scripts / name)
        self.output = self.work / "output"
        self.calls = self.work / "calls.jsonl"
        tools = self.work / "tools"
        tools.mkdir()
        stub = tools / "gh.py"
        stub.write_text('''import json, os, sys
from pathlib import Path
args = sys.argv[1:]
with open(os.environ["RELEASE_TEST_CALLS"], "a") as output:
    output.write(json.dumps(args) + "\\n")
if args[:2] == ["release", "view"]:
    state = os.environ.get("RELEASE_TEST_STATE", "missing")
    if state == "missing":
        sys.exit(1)
    print("true" if state == "draft" else "false")
if args[:2] == ["release", "upload"] and os.environ.get("RELEASE_TEST_UPLOAD_FAIL"):
    sys.exit(1)
if args[:2] == ["release", "upload"]:
    for name in args[3:]:
        if not name.startswith("--") and Path(name).stat().st_size == 0:
            print("HTTP 400: Bad Content-Length", file=sys.stderr)
            sys.exit(1)
''')
        gh = tools / "gh"
        gh.write_text('#!/bin/sh\nexec "$RELEASE_TEST_PYTHON" "$RELEASE_TEST_STUB" "$@"\n')
        gh.chmod(0o755)
        (self.work / "dist").mkdir()
        (self.work / "dist/checksums.txt").write_text("fixture")
        (self.work / "dist/webhook-linux-amd64.tar.gz").write_bytes(b"fixture")
        self.env = dict(os.environ, PATH=str(tools) + os.pathsep + os.environ["PATH"],
                        TAG="v1.0.0", PRERELEASE="false", GITHUB_OUTPUT=str(self.output),
                        RELEASE_TEST_CALLS=str(self.calls), RELEASE_TEST_STUB=str(stub),
                        RELEASE_TEST_PYTHON=sys.executable)

    def run_step(self, name, **env):
        return subprocess.run(["bash", "-e", "-o", "pipefail", "-c", step_script(name)],
                              cwd=self.work, env=dict(self.env, **env), capture_output=True, text=True, timeout=30)

    def gh_calls(self):
        return [json.loads(line) for line in self.calls.read_text().splitlines()]

    def assert_success(self, result):
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_version_normalization(self):
        for value, tag, prerelease in [("1.0.0", "v1.0.0", "false"), ("v1.0.0", "v1.0.0", "false"),
                                       ("v1.0.0-rc.1", "v1.0.0-rc.1", "true"),
                                       ("v1.0.0+build-1", "v1.0.0+build-1", "false")]:
            with self.subTest(value=value):
                self.output.write_text("")
                self.assert_success(self.run_step("Validate and normalize version", REQUESTED_VERSION=value))
                values = dict(line.split("=", 1) for line in self.output.read_text().splitlines())
                self.assertEqual(values, dict(tag=tag, version=tag[1:], prerelease=prerelease))

    def signing_key(self, name):
        if not shutil.which("openssl"):
            self.skipTest("Ed25519 signing acceptance requires OpenSSL")
        key = self.work / (name + ".pem")
        public = self.work / (name + ".pub.pem")
        result = subprocess.run(["openssl", "genpkey", "-algorithm", "ED25519", "-out", str(key)],
                                capture_output=True, text=True, timeout=10)
        self.assert_success(result)
        subprocess.run(["openssl", "pkey", "-in", str(key), "-pubout", "-out", str(public)],
                       capture_output=True, check=True, timeout=10)
        der = subprocess.check_output(["openssl", "pkey", "-in", str(key), "-pubout", "-outform", "DER"], timeout=10)
        return dict(UPDATE_SIGNING_PRIVATE_KEY=key.read_text(),
                    UPDATE_MANIFEST_PUBLIC_KEY=base64.b64encode(der[-32:]).decode()), public

    def test_unsigned_release_is_rejected_before_build_and_signing(self):
        for private, public in [("", ""), ("private", ""), ("", "public")]:
            for step in ("Require update signing configuration", "Sign update manifest"):
                with self.subTest(step=step, private=bool(private), public=bool(public)):
                    result = self.run_step(step, UPDATE_SIGNING_PRIVATE_KEY=private,
                                           UPDATE_MANIFEST_PUBLIC_KEY=public)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn("Signed releases require both", result.stdout)
                    self.assertFalse((self.work / "dist/update-manifest.json.sig").exists())
        self.assertFalse(self.calls.exists())

    def test_invalid_public_key_is_rejected_before_build(self):
        for public in ("not base64!", base64.b64encode(b"x" * 31).decode(), "-----BEGIN PUBLIC KEY-----"):
            result = self.run_step("Require update signing configuration",
                                   UPDATE_SIGNING_PRIVATE_KEY="private", UPDATE_MANIFEST_PUBLIC_KEY=public)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("UPDATE_MANIFEST_PUBLIC_KEY", result.stdout + result.stderr)

    def test_mismatched_signing_keys_are_rejected(self):
        keys, _ = self.signing_key("first")
        other, _ = self.signing_key("other")
        keys["UPDATE_MANIFEST_PUBLIC_KEY"] = other["UPDATE_MANIFEST_PUBLIC_KEY"]
        result = self.run_step("Sign update manifest", **keys)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("does not match", result.stdout)
        self.assertFalse((self.work / "dist/update-manifest.json.sig").exists())

    def test_signed_manifests_verify_and_have_matching_checksums(self):
        dist = self.work / "dist"
        for name in ("webhook-windows-amd64.zip", "install.sh", "install.ps1", "install.cmd", "update-manifest.json", "update-manifest-v2.json"):
            (dist / name).write_text("fixture")
        keys, public = self.signing_key("release")
        self.assert_success(self.run_step("Require update signing configuration", **keys))
        self.assert_success(self.run_step("Sign update manifest", **keys))
        for name in ("update-manifest.json", "update-manifest-v2.json"):
            signature = (dist / (name + ".sig")).read_bytes()
            raw = base64.b64decode(signature, validate=True)
            self.assertEqual(len(raw), 64)
            raw_file = self.work / "signature.bin"
            raw_file.write_bytes(raw)
            verified = subprocess.run(["openssl", "pkeyutl", "-verify", "-rawin", "-pubin",
                                       "-inkey", str(public), "-in", str(dist / name), "-sigfile", str(raw_file)],
                                      capture_output=True, text=True, timeout=10)
            self.assert_success(verified)
            checksum = hashlib.sha256(signature).hexdigest()
            self.assertIn(f"{checksum}  {name}.sig", (dist / "checksums.txt").read_text())
        self.assert_success(self.run_step("Publish complete GitHub release"))
        self.assertEqual(self.gh_calls()[-1][1], "edit")

    def release_archives(self):
        dist = self.work / "dist"
        for path in dist.iterdir():
            path.unlink()
        platforms = {"darwin": "amd64 arm64", "freebsd": "386 amd64 arm64",
                     "linux": "386 amd64 arm arm64", "openbsd": "386 amd64 arm64",
                     "windows": "386 amd64 arm64"}
        for kind in ("full", "webhook", "hub", "agent"):
            for goos, arches in platforms.items():
                for arch in arches.split():
                    stem = "webhook-" + (kind + "-" if kind != "full" else "") + goos + "-" + arch
                    (dist / (stem + ".tar.gz")).write_bytes(stem.encode())
                    if goos == "windows":
                        (dist / (stem + ".zip")).write_bytes(("zip:" + stem).encode())
        return dist

    def test_dual_manifests_keep_legacy_full_assets(self):
        dist = self.release_archives()
        self.assert_success(self.run_step("Generate update manifest and stage installers", GH_REPO="fixtures/webhook", RELEASE_COMMIT="abc123"))
        legacy = json.loads((dist / "update-manifest.json").read_text())
        typed = json.loads((dist / "update-manifest-v2.json").read_text())
        self.assertEqual(legacy["schemaVersion"], 1)
        self.assertEqual(typed["schemaVersion"], 2)
        self.assertEqual(len(legacy["assets"]), 15)
        self.assertEqual(len(typed["assets"]), 60)
        self.assertEqual(typed["version"], legacy["version"])
        full = [asset for asset in typed["assets"] if asset["binaryType"] == "full"]
        self.assertEqual(full, [dict(asset, binaryType="full") for asset in legacy["assets"]])
        for kind in ("full", "webhook", "hub", "agent"):
            self.assertEqual(sum(asset["binaryType"] == kind for asset in typed["assets"]), 15)
        for asset in legacy["assets"]:
            self.assertNotIn("binaryType", asset)
        for asset in typed["assets"]:
            stem = "webhook-" + (asset["binaryType"] + "-" if asset["binaryType"] != "full" else "")
            self.assertEqual(asset["name"], stem + asset["os"] + "-" + asset["arch"] + ".tar.gz")
            self.assertEqual(asset["sha256"], hashlib.sha256((dist / asset["name"]).read_bytes()).hexdigest())
            self.assertEqual(asset["size"], (dist / asset["name"]).stat().st_size)

    def test_incomplete_or_unexpected_matrix_is_rejected(self):
        for scenario in ("missing-role", "missing-zip", "extra", "empty", "invalid-platform"):
            with self.subTest(scenario=scenario):
                dist = self.release_archives()
                if scenario == "missing-role":
                    (dist / "webhook-agent-linux-amd64.tar.gz").unlink()
                elif scenario == "missing-zip":
                    (dist / "webhook-hub-windows-arm64.zip").unlink()
                elif scenario == "extra":
                    (dist / "webhook-unknown-linux-amd64.tar.gz").write_bytes(b"unexpected")
                elif scenario == "empty":
                    (dist / "webhook-webhook-linux-amd64.tar.gz").write_bytes(b"")
                else:
                    (dist / "webhook-hub-linux-amd64.tar.gz").rename(dist / "webhook-hub-linux-unknown.tar.gz")
                result = self.run_step("Generate update manifest and stage installers", GH_REPO="fixtures/webhook", RELEASE_COMMIT="abc123")
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse((dist / "update-manifest-v2.json").exists())

    def test_invalid_versions_rejected(self):
        for value in ("latest", "v1.0", "v1.0.0\nversion=bad", "$(exit 0)", "v1.0.0;exit 0"):
            with self.subTest(value=value):
                result = self.run_step("Validate and normalize version", REQUESTED_VERSION=value)
                self.assertNotEqual(result.returncode, 0)

    def test_dual_manifests_require_full_assets(self):
        result = subprocess.run([sys.executable, str(ROOT / "scripts/release.py"),
                                 "manifest", "--output", str(self.work / "dist"),
                                 "--types", "hub", "--version", "v1.0.0", "--commit", "fixture",
                                 "--repository", "fixtures/webhook"], capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("require full assets", result.stderr)

    def test_stable_release_explicitly_becomes_latest(self):
        self.assert_success(self.run_step("Publish complete GitHub release"))
        calls = self.gh_calls()
        self.assertEqual([call[1] for call in calls], ["view", "create", "upload", "edit"])
        self.assertIn("--draft", calls[1])
        self.assertIn("--latest", calls[-1])
        self.assertIn("--prerelease=false", calls[-1])
        self.assertIn("dist/checksums.txt", calls[2])
        self.assertIn("dist/webhook-linux-amd64.tar.gz", calls[2])

    def test_prerelease_does_not_become_latest(self):
        self.assert_success(self.run_step("Publish complete GitHub release", TAG="v1.1.0-rc.1", PRERELEASE="true"))
        edit = self.gh_calls()[-1]
        self.assertIn("--prerelease", edit)
        self.assertIn("--latest=false", edit)
        self.assertNotIn("--latest", edit)

    def test_resume_draft(self):
        self.assert_success(self.run_step("Publish complete GitHub release", RELEASE_TEST_STATE="draft"))
        self.assertEqual([call[1] for call in self.gh_calls()], ["view", "upload", "edit"])

    def test_published_release_cannot_be_overwritten(self):
        result = self.run_step("Publish complete GitHub release", RELEASE_TEST_STATE="published")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual([call[1] for call in self.gh_calls()], ["view"])

    def test_failed_upload_keeps_release_unpublished(self):
        result = self.run_step("Publish complete GitHub release", RELEASE_TEST_UPLOAD_FAIL="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual([call[1] for call in self.gh_calls()], ["view", "create", "upload"])

    def test_empty_asset_is_rejected_before_creating_a_draft(self):
        (self.work / "dist/update-manifest.json.sig").write_bytes(b"")
        result = self.run_step("Publish complete GitHub release")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Release asset is empty", result.stdout)
        self.assertFalse(self.calls.exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
