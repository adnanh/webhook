#!/bin/sh
# Re-run to install/update. Configuration is supplied through WEBHOOK_* variables.
set -eu

repo="${WEBHOOK_REPO:-xtulnx/webhook}"
install_dir="${WEBHOOK_INSTALL_DIR:-/usr/local/bin}"
version="${WEBHOOK_VERSION:-latest}"
binary_name="${WEBHOOK_BINARY_NAME:-webhook}"
binary_type="${WEBHOOK_TYPE:-}"

fail() { echo "error: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || fail "required command not found: $1"; }

need uname
need tar
need awk
need sed
need install

# Keep user-controlled values out of paths and URL components.
printf '%s\n' "$repo" | LC_ALL=C awk '/^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/ {ok=1} END {exit !(NR == 1 && ok)}' || fail 'WEBHOOK_REPO must be owner/repo'
case "$binary_name" in
  ''|[!a-zA-Z0-9]*|*[!a-zA-Z0-9._-]*) fail 'WEBHOOK_BINARY_NAME must be a filename starting with a letter or number' ;;
esac
case "$binary_type" in
  ''|full|webhook|hub|agent) ;;
  *) fail 'WEBHOOK_TYPE must be full, webhook, hub or agent' ;;
esac
case "$install_dir" in
  /*) ;;
  *) install_dir="$(pwd)/$install_dir" ;;
esac

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$os" in
  darwin|freebsd|linux|openbsd) ;;
  *) fail "unsupported OS: $os" ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  i386|i486|i586|i686) arch=386 ;;
  armv6l|armv7l|arm) arch=arm ;;
  *) fail "unsupported architecture: $(uname -m)" ;;
esac
case "$os/$arch" in
  darwin/amd64|darwin/arm64|linux/386|linux/amd64|linux/arm|linux/arm64|freebsd/386|freebsd/amd64|freebsd/arm64|openbsd/386|openbsd/amd64|openbsd/arm64) ;;
  *) fail "no release asset for $os/$arch" ;;
esac

# Verification is mandatory and happens before changing the installation.
if command -v sha256sum >/dev/null 2>&1; then
  hash_tool=sha256sum
elif command -v shasum >/dev/null 2>&1; then
  hash_tool=shasum
elif command -v sha256 >/dev/null 2>&1; then
  hash_tool=sha256
else
  fail 'sha256sum, shasum or sha256 is required'
fi

download() {
  if command -v curl >/dev/null 2>&1; then
    curl --fail --silent --show-error --location --retry 3 --connect-timeout 15 --max-time 300 --output "$2" "$1" || fail "failed to download $1"
  elif command -v wget >/dev/null 2>&1; then
    wget -q --tries=3 --timeout=30 -O "$2" "$1" || fail "failed to download $1"
  else
    fail 'curl or wget is required'
  fi
}

use_sudo=false
stage=
lock=
tmp="$(mktemp -d)"
as_root() {
  if [ "$use_sudo" = true ]; then sudo "$@"; else "$@"; fi
}
cleanup() {
  [ -z "$stage" ] || as_root rm -f "$stage"
  [ -z "$lock" ] || as_root rm -f "$lock"
  rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Read the flat identity protocol without requiring Python or jq. Accept only
# its seven known fields, rejecting duplicate keys, extra data and bad platforms.
read_identity() {
  if "$1" -build-info > "$tmp/probe.out" 2> "$tmp/probe.err"; then
    LC_ALL=C awk -v os="$os" -v arch="$arch" '
      function trim(s) { sub(/^[[:space:]]+/, "", s); sub(/[[:space:]]+$/, "", s); return s }
      { data = data " " $0; if (length(data) > 65536) { bad=1; exit } }
      END {
        if (bad) exit 1
        data=trim(data)
        if (substr(data,1,1)!="{" || substr(data,length(data),1)!="}") exit 1
        data=trim(substr(data,2,length(data)-2))
        while (length(data)) {
          if (!match(data,/^"[A-Za-z]+"[[:space:]]*:/)) exit 1
          key=substr(data,2,RLENGTH-1); sub(/"[[:space:]]*:$/, "", key)
          if (key in fields) exit 1
          data=trim(substr(data,RLENGTH+1))
          if (key=="schemaVersion") {
            if (substr(data,1,1)!="1") exit 1
            value="1"; data=substr(data,2)
          } else {
            if (!match(data,/^"[-A-Za-z0-9_.\/+]*"/)) exit 1
            value=substr(data,2,RLENGTH-2); data=substr(data,RLENGTH+1)
          }
          fields[key]=value; count++; data=trim(data)
          if (!length(data)) break
          if (substr(data,1,1)!=",") exit 1
          data=trim(substr(data,2)); if (!length(data)) exit 1
        }
        if (count!=7 || fields["schemaVersion"]!="1" || fields["product"]!="webhook" ||
            fields["os"]!=os || fields["arch"]!=arch ||
            fields["binaryType"]!~/^(full|webhook|hub|agent)$/ ||
            fields["version"]!~/^v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$/ ||
            fields["repository"]!~/^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/) exit 1
        print fields["binaryType"], fields["version"]
      }' "$tmp/probe.out" || fail 'invalid executable build identity'
  else
    status=$?
    first_error="$(sed -n '1p' "$tmp/probe.err")"
    [ "$status" -eq 2 ] && [ ! -s "$tmp/probe.out" ] &&
      [ "$first_error" = 'flag provided but not defined: -build-info' ] || fail 'cannot read executable build identity'
    "$1" -version > "$tmp/probe.out" 2> "$tmp/probe.err" || fail 'cannot read legacy executable version'
    LC_ALL=C awk 'NR==1 && /^webhook version v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$/ {v=$3; ok=1} END {if(NR!=1 || !ok) exit 1; print "full",v}' "$tmp/probe.out" || fail 'invalid legacy executable version'
  fi
}

if ! mkdir -p "$install_dir" 2>/dev/null || [ ! -w "$install_dir" ]; then
  need sudo
  use_sudo=true
  as_root mkdir -p "$install_dir"
fi
install_dir="$(cd "$install_dir" && pwd -P)"
target="$install_dir/$binary_name"
[ ! -d "$target" ] || fail "target is a directory: $target"
[ ! -L "$target" ] || fail 'target must not be a symlink; use webhook update for this installation'
# noclobber creates the same exclusive lock used by the built-in updater.
as_root sh -c 'set -C; echo "$2" > "$1"' sh "$target.update.lock" "$$" || fail 'another update may be running (update lock exists)'
lock="$target.update.lock"
if [ -e "$target" ]; then
  current_identity="$(read_identity "$target")" || fail 'cannot identify installed webhook; installation preserved'
  current_type="${current_identity%% *}"
  [ -n "$binary_type" ] || binary_type="$current_type"
  [ "$binary_type" = "$current_type" ] || fail 'type change requires webhook update apply --type and --force-type-change with migration configuration'
else
  [ -n "$binary_type" ] || binary_type=full
fi

# Resolve latest once so the archive and checksums always come from the same tag.
if [ "$version" = latest ]; then
  download "https://api.github.com/repos/$repo/releases/latest" "$tmp/release.json"
  version="$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$tmp/release.json")"
else
  case "$version" in v*) ;; *) version="v$version" ;; esac
fi
printf '%s\n' "$version" | LC_ALL=C awk '/^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$/ {ok=1} END {exit !(NR == 1 && ok)}' || fail 'invalid release version (expected vX.Y.Z)'

bundle="webhook-$os-$arch"
if [ "$binary_type" != full ]; then bundle="webhook-$binary_type-$os-$arch"; fi
asset="$bundle.tar.gz"
archive="$tmp/$asset"
base_url="https://github.com/$repo/releases/download/$version"
echo "Downloading $repo $version ($binary_type) for $os/$arch..."
download "$base_url/$asset" "$archive"
download "$base_url/checksums.txt" "$tmp/checksums.txt"
expected="$(awk -v asset="$asset" '$2 == asset {print $1; count++} END {if (count != 1) exit 1}' "$tmp/checksums.txt")" || fail "expected exactly one checksum for $asset"
[ "${#expected}" -eq 64 ] || fail "invalid checksum for $asset"
case "$expected" in *[!0-9a-fA-F]*) fail "invalid checksum for $asset" ;; esac
case "$hash_tool" in
  sha256sum) actual="$(sha256sum "$archive" | awk '{print $1}')" ;;
  shasum) actual="$(shasum -a 256 "$archive" | awk '{print $1}')" ;;
  sha256) actual="$(sha256 -q "$archive")" ;;
esac
expected="$(printf '%s' "$expected" | tr '[:upper:]' '[:lower:]')"
[ "$actual" = "$expected" ] || fail "checksum mismatch for $asset"

# Extract only the expected binary; never install an archive-provided symlink.
member="$bundle/webhook"
tar -xzf "$archive" -C "$tmp" "$member" || fail "failed to extract $asset"
source="$tmp/$member"
[ -f "$source" ] && [ ! -L "$source" ] || fail 'archive does not contain a regular webhook binary'
chmod 0755 "$source"
candidate_identity="$(read_identity "$source")" || fail 'downloaded binary identity is invalid'
[ "${candidate_identity%% *}" = "$binary_type" ] || fail 'downloaded binary reported an unexpected build type'
reported_version="${candidate_identity#* }"
[ "${reported_version#v}" = "${version#v}" ] || fail 'downloaded binary reported an unexpected version'
# Stage in the destination filesystem then rename: running Unix binaries can be updated.
[ ! -d "$install_dir/$binary_name" ] || fail "target is a directory: $install_dir/$binary_name"
stage="$(as_root mktemp "$install_dir/.${binary_name}.XXXXXX")"
as_root install -m 0755 "$source" "$stage"
as_root mv -f "$stage" "$install_dir/$binary_name"
stage=
echo "Installed webhook version $reported_version ($binary_type) to $install_dir/$binary_name"
case ":$PATH:" in
  *":$install_dir:"*) ;;
  *) echo "Add $install_dir to PATH to use $binary_name directly." ;;
esac
echo 'Restart any running webhook service to use the installed version.'
