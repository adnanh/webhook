#!/usr/bin/env python3
"""Build role archives and typed manifests; never publish or install anything."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parent.parent
TYPES = ("full", "webhook", "hub", "agent")
PLATFORMS = {
    "darwin": ("amd64", "arm64"),
    "freebsd": ("386", "amd64", "arm64"),
    "linux": ("386", "amd64", "arm", "arm64"),
    "openbsd": ("386", "amd64", "arm64"),
    "windows": ("386", "amd64", "arm64"),
}
DOCUMENTS = ("LICENSE", "README.md", "README_CN.md")


def bundle_name(kind, goos, arch):
    return "webhook-" + (kind + "-" if kind != "full" else "") + goos + "-" + arch


def pairs(options):
    return [(goos, arch) for goos in options.os
            for arch in (options.arch or PLATFORMS[goos])]


def digest(path):
    result = hashlib.sha256()
    with path.open("rb") as source:
        for block in iter(lambda: source.read(1024 * 1024), b""):
            result.update(block)
    return result.hexdigest()


def check_binary(go, binary, kind, goos, arch, host, version, env):
    # Cross-built programs cannot be run on the build host. Check their actual
    # Go build settings; native programs additionally report their live identity.
    metadata = subprocess.check_output(go + ["version", "-m", str(binary)], env=env, text=True)
    settings = {}
    for line in metadata.splitlines():
        if line.startswith("\tbuild\t"):
            key, _, value = line[len("\tbuild\t"):].partition("=")
            settings[key] = value
    expected = {"GOOS": goos, "GOARCH": arch, "CGO_ENABLED": "0"}
    if any(settings.get(key) != value for key, value in expected.items()):
        raise ValueError(f"unexpected platform build settings for {binary}")
    if settings.get("-tags", "") != ("" if kind == "full" else kind):
        raise ValueError(f"unexpected role build tags for {binary}")
    if (goos, arch) == host:
        result = subprocess.run([str(binary), "-build-info"], cwd=binary.parent,
                                capture_output=True, text=True, timeout=5, check=True)
        info = json.loads(result.stdout)
        expected = dict(schemaVersion=1, product="webhook", binaryType=kind, os=goos, arch=arch)
        if result.stderr or any(info.get(k) != v for k, v in expected.items()):
            raise ValueError(f"unexpected native identity for {binary}")
        if version and info.get("version") != version:
            raise ValueError(f"unexpected native version for {binary}")


def build(options):
    go = shlex.split(options.go)
    env = dict(os.environ, CGO_ENABLED="0")
    env.setdefault("GOARM", "6")
    supported = set(subprocess.check_output(go + ["tool", "dist", "list"], env=env, text=True).split())
    host = tuple(subprocess.check_output(go + ["env", "GOHOSTOS", "GOHOSTARCH"], env=env, text=True).split())
    output = options.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    flags = options.ldflags
    if options.version:
        flags += " -X main.version=" + options.version
    if options.public_key:
        flags += " -X main.updateManifestPublicKey=" + options.public_key
    built = 0
    for goos, arch in pairs(options):
        if f"{goos}/{arch}" not in supported:
            continue
        for kind in options.types:
            bundle = bundle_name(kind, goos, arch)
            print("Building " + bundle, flush=True)
            with tempfile.TemporaryDirectory(prefix=".release-", dir=output) as work:
                work = Path(work)
                folder = work / bundle
                folder.mkdir()
                name = "webhook.exe" if goos == "windows" else "webhook"
                binary = folder / name
                subprocess.run(go + ["build", "-tags", "" if kind == "full" else kind,
                                      "-trimpath", "-ldflags=" + flags.strip(), "-o", str(binary),
                                      "./cmd/webhook"], cwd=ROOT,
                               env=dict(env, GOOS=goos, GOARCH=arch), check=True)
                check_binary(go, binary, kind, goos, arch, host, options.version, env)
                for document in DOCUMENTS:
                    shutil.copyfile(ROOT / document, folder / document)
                members = [name, *DOCUMENTS]
                archive = work / (bundle + ".tar.gz")
                with tarfile.open(archive, "w:gz") as package:
                    package.add(folder, arcname=bundle, recursive=False)
                    for member in members:
                        package.add(folder / member, arcname=bundle + "/" + member)
                if goos == "windows":
                    archive_zip = work / (bundle + ".zip")
                    with zipfile.ZipFile(archive_zip, "w", compression=zipfile.ZIP_DEFLATED) as package:
                        for member in members:
                            package.write(folder / member, bundle + "/" + member)
                    os.replace(archive_zip, output / archive_zip.name)
                # Preserve Make's unpacked build directory, replacing only the
                # known build outputs and never adding stale files to archives.
                unpacked = output / bundle
                unpacked.mkdir(exist_ok=True)
                for member in members:
                    os.replace(folder / member, unpacked / member)
                os.replace(archive, output / archive.name)
                built += 1
    if not built:
        raise ValueError("no supported release targets selected")


def manifest(options):
    output = options.output
    # Dual manifests must always keep a usable legacy full release.
    if "full" not in options.types:
        raise ValueError("dual update manifests require full assets")
    expected = {}
    for goos, arch in pairs(options):
        for kind in options.types:
            stem = bundle_name(kind, goos, arch)
            expected[stem + ".tar.gz"] = (kind, goos, arch)
            if goos == "windows":
                expected[stem + ".zip"] = (kind, goos, arch)
    actual = {path.name for suffix in ("*.tar.gz", "*.zip") for path in output.glob(suffix)}
    if actual != set(expected):
        raise ValueError(f"release archives differ: missing={sorted(set(expected)-actual)}, "
                         f"unexpected={sorted(actual-set(expected))}")
    assets = []
    legacy = []
    for name, (kind, goos, arch) in sorted(expected.items()):
        path = output / name
        if not path.is_file() or path.is_symlink() or path.stat().st_size == 0:
            raise ValueError(f"invalid release archive {name}")
        if name.endswith(".zip"):
            continue  # ZIP checksums are published separately for installers.
        asset = dict(os=goos, arch=arch, name=name, size=path.stat().st_size, sha256=digest(path))
        assets.append(dict(asset, binaryType=kind))
        if kind == "full":
            legacy.append(asset)
    common = dict(version=options.version,
                  publishedAt=datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
                  commit=options.commit,
                  releaseURL=f"https://github.com/{options.repository}/releases/tag/{options.version}")
    for name, schema, entries in [("update-manifest.json", 1, legacy),
                                  ("update-manifest-v2.json", 2, assets)]:
        (output / name).write_text(json.dumps(dict(common, schemaVersion=schema, assets=entries), indent=2) + "\n")


def checksums(options):
    output = options.output
    names = {p.name for pattern in ("*.tar.gz", "*.zip", "update-manifest*.json", "update-manifest*.json.sig")
             for p in output.glob(pattern)}
    names.update(("install.sh", "install.ps1", "install.cmd"))
    lines = []
    for name in sorted(names):
        path = output / name
        if not path.is_file() or path.is_symlink() or not path.stat().st_size:
            raise ValueError(f"missing or empty checksum input {name}")
        lines.append(f"{digest(path)}  {name}\n")
    (output / "checksums.txt").write_text("".join(lines))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    for name in ("build", "manifest", "checksums"):
        command = commands.add_parser(name)
        command.add_argument("--output", type=Path, required=True)
        if name != "checksums":
            command.add_argument("--os", nargs="+", choices=PLATFORMS, default=list(PLATFORMS))
            command.add_argument("--arch", nargs="+")
            command.add_argument("--types", nargs="+", choices=TYPES, default=list(TYPES))
        if name == "build":
            command.add_argument("--go", default="go")
            command.add_argument("--version", default="")
            command.add_argument("--ldflags", default="")
            command.add_argument("--public-key", default="")
        elif name == "manifest":
            command.add_argument("--version", required=True)
            command.add_argument("--commit", required=True)
            command.add_argument("--repository", required=True)
    options = parser.parse_args()
    try:
        globals()[options.command](options)
    except (ValueError, OSError, subprocess.SubprocessError) as error:
        parser.exit(1, str(error) + "\n")


if __name__ == "__main__":
    main()
