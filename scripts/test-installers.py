#!/usr/bin/env python3
"""Exercise installers offline against real archives and a small native executable."""
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import tarfile
import tempfile
import unittest
import zipfile

ROOT = Path(__file__).resolve().parent.parent
WINDOWS = os.name == "nt"
VERSION = "9.8.7"
TAG = "v" + VERSION


class InstallerTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        (ROOT / "build").mkdir(exist_ok=True)
        cls.suite = tempfile.TemporaryDirectory(prefix="installer-tests-", dir=ROOT / "build")
        cls.suite_dir = Path(cls.suite.name)
        source = cls.suite_dir / "main.go"
        source.write_text('''package main
import ("encoding/json"; "fmt"; "os"; "runtime"; "time")
var version = "9.8.7"
var binaryType = "full"
var identityMode = "modern"
func main() {
    if len(os.Args) > 1 && os.Args[1] == "--hold" { time.Sleep(time.Hour); return }
    if len(os.Args) > 1 && os.Args[1] == "-build-info" {
        switch identityMode {
        case "legacy": fmt.Fprintln(os.Stderr,"flag provided but not defined: -build-info"); os.Exit(2)
        case "unknown": fmt.Fprintln(os.Stderr,"identity unavailable"); os.Exit(2)
        case "malformed": fmt.Println("not JSON"); return
        case "duplicate": fmt.Printf(`{"schemaVersion":1,"product":"webhook","version":"%s","binaryType":"hub","binaryType":"full","os":"%s","arch":"%s","repository":"fixtures/webhook"}`,version,runtime.GOOS,runtime.GOARCH); return
        }
        goos := runtime.GOOS
        if identityMode == "platform" { goos = "wrong" }
        json.NewEncoder(os.Stdout).Encode(struct {
            SchemaVersion int `json:"schemaVersion"`
            Product string `json:"product"`
            Version string `json:"version"`
            BinaryType string `json:"binaryType"`
            OS string `json:"os"`
            Arch string `json:"arch"`
            Repository string `json:"repository"`
        }{1,"webhook",version,binaryType,goos,runtime.GOARCH,"fixtures/webhook"})
        return
    }
    if len(os.Args) > 1 && os.Args[1] == "-version" { fmt.Println("webhook version " + version); return }
    os.Exit(2)
}
''')
        cls.binary = cls.suite_dir / ("webhook.exe" if WINDOWS else "webhook")
        subprocess.run(["go", "build", "-o", str(cls.binary), str(source)], check=True, cwd=ROOT)
        cls.wrong_version_binary = cls.suite_dir / ("wrong-version.exe" if WINDOWS else "wrong-version")
        subprocess.run(["go", "build", "-ldflags=-X main.version=9.8.6", "-o", str(cls.wrong_version_binary), str(source)], check=True, cwd=ROOT)
        cls.types = {"full": cls.binary}
        for kind in ("webhook", "hub", "agent"):
            binary = cls.suite_dir / ("fixture-" + kind + (".exe" if WINDOWS else ""))
            subprocess.run(["go", "build", "-ldflags=-X main.binaryType=" + kind, "-o", str(binary), str(source)], check=True, cwd=ROOT)
            cls.types[kind] = binary
        cls.identity_fixtures = {}
        for mode in ("legacy", "unknown", "malformed", "duplicate", "platform"):
            binary = cls.suite_dir / (mode + (".exe" if WINDOWS else ""))
            subprocess.run(["go", "build", "-ldflags=-X main.identityMode=" + mode, "-o", str(binary), str(source)], check=True, cwd=ROOT)
            cls.identity_fixtures[mode] = binary
        cls.goos = "windows" if WINDOWS else platform.system().lower()
        cls.arch = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64",
                    "arm64": "arm64", "i386": "386", "i686": "386"}[platform.machine().lower()]
        cls.bundle_name = f"webhook-{cls.goos}-{cls.arch}"
        cls.asset = cls.bundle_name + (".zip" if WINDOWS else ".tar.gz")

    @classmethod
    def tearDownClass(cls):
        cls.suite.cleanup()

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(dir=self.suite_dir)
        self.addCleanup(self.temp.cleanup)
        self.work = Path(self.temp.name)
        # Spaces exercise quoting in both installers and the batch entrypoint.
        self.install_dir = self.work / "install with spaces"
        self.install_dir.mkdir()
        self.target = self.install_dir / ("custom-webhook.exe" if WINDOWS else "custom-webhook")
        self.env = dict(os.environ, WEBHOOK_REPO="fixtures/webhook", WEBHOOK_VERSION="latest",
                        WEBHOOK_INSTALL_DIR=str(self.install_dir), WEBHOOK_BINARY_NAME=self.target.name, WEBHOOK_TYPE="")
        # PowerShell temp files must stay in the test workspace too.
        self.env.update(TMP=str(self.work), TEMP=str(self.work), TMPDIR=str(self.work))
        self.make_archive()
        self.set_checksums()
        if WINDOWS:
            self.prepare_powershell()
        else:
            self.prepare_shell()

    def make_archive(self, member=None, binary=None):
        name = member or f"{self.bundle_name}/{'webhook.exe' if WINDOWS else 'webhook'}"
        source = binary or self.binary
        archive = self.work / self.asset
        if WINDOWS:
            with zipfile.ZipFile(archive, "w") as output:
                output.write(source, name)
        else:
            with tarfile.open(archive, "w:gz") as output:
                output.add(source, arcname=name)

    def set_checksums(self, text=None):
        if text is None:
            digest = hashlib.sha256((self.work / self.asset).read_bytes()).hexdigest()
            text = f"{digest}  {self.asset}\n"
        (self.work / "checksums.txt").write_text(text)
        (self.work / "release.json").write_text(json.dumps({"tag_name": TAG}, indent=2))

    def prepare_shell(self):
        tools = self.work / "tools"
        tools.mkdir()
        # Mock only transport. URL matching proves latest is resolved to one fixed tag.
        curl = tools / "curl"
        curl.write_text('''#!/bin/sh
set -eu
while [ "$#" -gt 0 ]; do
  case "$1" in
    --output) output="$2"; shift 2 ;;
    --retry|--connect-timeout|--max-time) shift 2 ;;
    --*) shift ;;
    *) url="$1"; shift ;;
  esac
done
case "$url" in
  https://api.github.com/repos/fixtures/webhook/releases/latest) file=release.json ;;
  https://github.com/fixtures/webhook/releases/download/v9.8.7/*) file="${url##*/}" ;;
  *) echo "unexpected download URL: $url" >&2; exit 1 ;;
esac
cp "$FIXTURES/$file" "$output"
''')
        curl.chmod(0o755)
        self.env.update(PATH=str(tools) + os.pathsep + os.environ["PATH"], FIXTURES=str(self.work))
        self.command = ["sh", str(ROOT / "scripts/install.sh")]

    def prepare_powershell(self):
        wrapper = self.work / "run.ps1"
        wrapper.write_text('''$ErrorActionPreference = "Stop"
# Reproduce installations where script-based module commands cannot be found.
# Neither hashing nor ZIP extraction may depend on module discovery.
function Get-FileHash { throw "Installer must not depend on Get-FileHash" }
function Expand-Archive { throw "Installer must not depend on Expand-Archive" }
function Invoke-WebRequest {
    param($Uri, $OutFile, $TimeoutSec, [switch] $UseBasicParsing)
    if ($Uri -eq "https://api.github.com/repos/fixtures/webhook/releases/latest") {
        $Name = "release.json"
    } elseif ($Uri.StartsWith("https://github.com/fixtures/webhook/releases/download/v9.8.7/")) {
        $Name = $Uri.Substring($Uri.LastIndexOf('/') + 1)
    } else { throw "Unexpected download URL: $Uri" }
    Copy-Item -LiteralPath (Join-Path $env:FIXTURES $Name) -Destination $OutFile
}
# Keep PATH logic, replacing only the user-registry boundary with memory.
# Tests must never write user PATH, including on failure.
class InstallerTestEnvironment {
    static [string] $UserPath = "fixture-path"
    static [string] GetEnvironmentVariable([string] $Name, [string] $Target) {
        if ($Name -cne "Path" -or $Target -cne "User") { throw "Unexpected environment read" }
        return [InstallerTestEnvironment]::UserPath
    }
    static [void] SetEnvironmentVariable([string] $Name, [string] $Value, [string] $Target) {
        if ($Name -cne "Path" -or $Target -cne "User") { throw "Unexpected environment write" }
        [InstallerTestEnvironment]::UserPath = $Value
    }
}
$Installer = [IO.File]::ReadAllText((Join-Path $env:INSTALLER_ROOT "scripts/install.ps1"))
if ([regex]::Matches($Installer, '\\[Environment\\]::').Count -ne 2) { throw "Installer environment boundary changed" }
$Installer = $Installer.Replace('[Environment]::', '[InstallerTestEnvironment]::')
& ([scriptblock]::Create($Installer))
if (([InstallerTestEnvironment]::UserPath -split ';') -notcontains $env:WEBHOOK_INSTALL_DIR) {
    throw "Installer did not add its directory to user PATH"
}
''')
        self.env.update(FIXTURES=str(self.work), INSTALLER_ROOT=str(ROOT))
        engine = os.environ.get("WEBHOOK_TEST_POWERSHELL", "powershell.exe")
        self.command = [engine, "-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", str(wrapper)]

    def run_installer(self):
        return subprocess.run(self.command, env=self.env, capture_output=True, text=True, timeout=60, cwd=ROOT)

    def assert_success(self, result):
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        probe = subprocess.run([str(self.target), "-version"], capture_output=True, text=True, check=True)
        self.assertEqual(probe.stdout.strip(), "webhook version " + VERSION)
        self.assertFalse(list(self.install_dir.glob(".*.tmp")))
        self.assertFalse(Path(str(self.target) + ".update.lock").exists())

    def assert_failure(self, result, expected_error):
        output = result.stdout + result.stderr
        self.assertNotEqual(result.returncode, 0, output)
        # PowerShell 7 can decorate and wrap redirected error messages.
        plain = re.sub(r"\x1b\[[0-?]*[ -/]*[@-~]", "", output)
        self.assertIn(expected_error.casefold(), " ".join(plain.casefold().split()), output)

    def assert_preserves_existing(self, expected_error):
        shutil.copy2(self.wrong_version_binary, self.target)
        previous = self.target.read_bytes()
        result = self.run_installer()
        self.assert_failure(result, expected_error)
        self.assertEqual(self.target.read_bytes(), previous)
        self.assertFalse(Path(str(self.target) + ".update.lock").exists())

    def select_bundle(self, kind, binary=None):
        self.bundle_name = f"webhook-{kind}-{self.goos}-{self.arch}"
        self.asset = self.bundle_name + (".zip" if WINDOWS else ".tar.gz")
        self.make_archive(binary=binary or self.types[kind])
        self.set_checksums()

    def test_fresh_typed_install_and_repeat_preserves_type(self):
        for kind in ("webhook", "hub", "agent"):
            with self.subTest(kind=kind):
                if self.target.exists():
                    self.target.unlink()
                self.select_bundle(kind)
                self.env["WEBHOOK_TYPE"] = kind
                self.assert_success(self.run_installer())
                self.env["WEBHOOK_TYPE"] = ""
                self.assert_success(self.run_installer())
                probe = subprocess.run([str(self.target), "-build-info"], capture_output=True, text=True, check=True)
                self.assertEqual(json.loads(probe.stdout)["binaryType"], kind)

    def test_explicit_cross_type_requires_cli(self):
        shutil.copy2(self.types["hub"], self.target)
        previous = self.target.read_bytes()
        self.env["WEBHOOK_TYPE"] = "full"
        self.assert_failure(self.run_installer(), "--force-type-change")
        self.assertEqual(self.target.read_bytes(), previous)

    def test_missing_typed_asset_never_falls_back_to_full(self):
        shutil.copy2(self.types["hub"], self.target)
        previous = self.target.read_bytes()
        self.assert_failure(self.run_installer(), "exactly one checksum" if WINDOWS else "failed to download")
        self.assertEqual(self.target.read_bytes(), previous)

    def test_candidate_wrong_type_is_rejected(self):
        self.select_bundle("hub", binary=self.binary)
        shutil.copy2(self.types["hub"], self.target)
        previous = self.target.read_bytes()
        self.assert_failure(self.run_installer(), "unexpected build type")
        self.assertEqual(self.target.read_bytes(), previous)

    def test_legacy_full_identity_is_supported(self):
        self.make_archive(binary=self.identity_fixtures["legacy"])
        self.set_checksums()
        self.assert_success(self.run_installer())
        self.assert_success(self.run_installer())

    def test_bad_identity_is_not_treated_as_legacy(self):
        for mode in ("unknown", "malformed", "duplicate", "platform"):
            with self.subTest(mode=mode):
                shutil.copy2(self.identity_fixtures[mode], self.target)
                previous = self.target.read_bytes()
                self.assert_failure(self.run_installer(), "build identity")
                self.assertEqual(self.target.read_bytes(), previous)

    def test_unknown_existing_file_is_preserved(self):
        contents = [b"unrecognized file"]
        if WINDOWS:
            # DOS-looking files still must not reach the Windows loader.
            contents += [b"MZ" + bytes(62),
                         b"MZ" + bytes(58) + (64).to_bytes(4, "little") + b"bad!"]
        for content in contents:
            with self.subTest(header=content[:2], size=len(content)):
                self.target.write_bytes(content)
                self.assert_failure(self.run_installer(), "build identity" if WINDOWS else "identify installed")
                self.assertEqual(self.target.read_bytes(), content)
                self.assertFalse(Path(str(self.target) + ".update.lock").exists())

    def test_busy_lock_is_preserved(self):
        lock = Path(str(self.target) + ".update.lock")
        lock.write_text("active updater")
        self.assert_failure(self.run_installer(), "update lock")
        self.assertEqual(lock.read_text(), "active updater")
        self.assertFalse(self.target.exists())

    def test_latest_install_and_repeat_update(self):
        self.assert_success(self.run_installer())
        self.assert_success(self.run_installer())

    def test_unprefixed_version(self):
        self.env["WEBHOOK_VERSION"] = VERSION
        self.assert_success(self.run_installer())

    def test_compact_latest_metadata(self):
        (self.work / "release.json").write_text(json.dumps({"tag_name": TAG}))
        self.assert_success(self.run_installer())

    @unittest.skipUnless(WINDOWS, "Legacy Windows tar.gz release")
    def test_legacy_tar_release(self):
        (self.work / self.asset).unlink()
        archive = self.work / (self.bundle_name + ".tar.gz")
        with tarfile.open(archive, "w:gz") as output:
            output.add(self.binary, arcname=f"{self.bundle_name}/webhook.exe")
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        self.set_checksums(f"{digest}  {archive.name}\n")
        self.assert_success(self.run_installer())

    def test_download_failure_preserves_existing(self):
        (self.work / self.asset).unlink()
        self.assert_preserves_existing("failed to download")

    def test_checksum_mismatch_preserves_existing(self):
        self.set_checksums("0" * 64 + "  " + self.asset + "\n")
        self.assert_preserves_existing("checksum mismatch")

    def test_missing_checksum_preserves_existing(self):
        self.set_checksums("0" * 64 + "  other-asset.tar.gz\n")
        self.assert_preserves_existing("exactly one checksum")

    def test_duplicate_checksum_preserves_existing(self):
        checksums = (self.work / "checksums.txt").read_text()
        self.set_checksums(checksums * 2)
        self.assert_preserves_existing("exactly one checksum")

    def test_corrupt_archive_preserves_existing(self):
        (self.work / self.asset).write_bytes(b"not an archive")
        self.set_checksums()
        self.assert_preserves_existing("failed to extract")

    def test_missing_binary_preserves_existing(self):
        self.make_archive(member=f"{self.bundle_name}/wrong-binary")
        self.set_checksums()
        self.assert_preserves_existing("archive does not contain" if WINDOWS else "failed to extract")

    def test_version_mismatch_preserves_existing(self):
        # Build a real executable; patching bytes invalidates macOS code signatures.
        self.make_archive(binary=self.wrong_version_binary)
        self.set_checksums()
        self.assert_preserves_existing("downloaded binary reported an unexpected version")

    def test_invalid_binary_name(self):
        self.env["WEBHOOK_BINARY_NAME"] = "../outside"
        self.assert_failure(self.run_installer(), "filename")
        self.assertFalse((self.work / "outside").exists())

    def test_destination_directory_is_rejected(self):
        self.target.mkdir()
        result = self.run_installer()
        self.assert_failure(result, "cannot replace" if WINDOWS else "target is a directory")
        self.assertEqual(list(self.target.iterdir()), [])

    @unittest.skipIf(WINDOWS, "Windows uses .NET SHA256")
    def test_missing_hash_tool_preserves_existing(self):
        tools = self.work / "no-hash-tools"
        tools.mkdir()
        for name in ("sh", "uname", "tar", "awk", "sed", "install", "tr"):
            (tools / name).symlink_to(shutil.which(name))
        self.env["PATH"] = str(tools)
        self.assert_preserves_existing("sha256sum, shasum or sha256 is required")

    @unittest.skipUnless(WINDOWS, "Windows batch entrypoint")
    def test_batch_propagates_failure(self):
        result = subprocess.run(["cmd.exe", "/d", "/c", str(ROOT / "scripts/install.cmd"),
                                 "-BinaryName", "../outside"], env=self.env, capture_output=True, text=True, timeout=30)
        self.assert_failure(result, "filename")

    @unittest.skipUnless(WINDOWS, "Windows file sharing prevents replacement")
    def test_update_locked_windows_binary(self):
        shutil.copy2(self.wrong_version_binary, self.target)
        previous = self.target.read_bytes()
        # The CRT read handle permits reads (including identity probes), but
        # denies delete sharing. A running process alone need not deny rename.
        with self.target.open("rb"):
            self.assert_failure(self.run_installer(), "Stop the running webhook service/process")
            self.assertEqual(self.target.read_bytes(), previous)
            self.assertFalse(Path(str(self.target) + ".update.lock").exists())
            self.assertFalse(list(self.install_dir.glob(".*.tmp")))
        self.assert_success(self.run_installer())

    @unittest.skipIf(WINDOWS, "Windows requires stopping running executables")
    def test_update_running_unix_binary(self):
        shutil.copy2(self.binary, self.target)
        process = subprocess.Popen([str(self.target), "--hold"])
        try:
            self.assert_success(self.run_installer())
            self.assertIsNone(process.poll())
        finally:
            process.terminate()
            process.wait(timeout=10)


if __name__ == "__main__":
    unittest.main(verbosity=2)
