#!/bin/sh
set -eu

die() { printf 'Error: %s\n' "$*" >&2; exit 1; }
base=${SPOT_RELEASE_BASE_URL:-https://github.com/rvabraham/spot/releases/download}
site=${SPOT_PAGES_BASE_URL:-https://rvabraham.github.io/spot}
if [ -n "${SPOT_RELEASE_BASE_URL:-}" ] && [ -z "${SPOT_PAGES_BASE_URL:-}" ]; then site=$base; fi
channel=stable
mode=auto
version=
while [ "$#" -gt 0 ]; do
    case "$1" in
        --user|--tarball|--package)
            [ "$mode" = auto ] || die "choose only one install mode"
            mode=${1#--}
            shift ;;
        --channel|--version|--release-base|--pages-base)
            [ "$#" -ge 2 ] && [ -n "$2" ] || die "$1 needs a value"
            case "$1" in
                --channel) channel=$2 ;;
                --version) version=$2 ;;
                --release-base) base=$2; if [ -z "${SPOT_PAGES_BASE_URL:-}" ]; then site=$base; fi ;;
                --pages-base) site=$2; SPOT_PAGES_BASE_URL=$site ;;
            esac
            shift 2 ;;
        --help)
            printf '%s\n' 'Usage: install.sh [--user|--tarball|--package] [--channel stable|preview|snapshot] [--version VERSION]'
            exit ;;
        *) die "unknown argument: $1" ;;
    esac
done

case "$channel" in stable|preview|snapshot) ;; *) die "unknown release channel: $channel";; esac
case "$base" in https://*|http://*) ;; *) die "invalid release base URL";; esac
case "$site" in https://*|http://*) ;; *) die "invalid Pages base URL";; esac
case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    FreeBSD) os=freebsd ;;
    *) die "unsupported operating system: $(uname -s)" ;;
esac
case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) die "unsupported architecture: $(uname -m)" ;;
esac
has() { command -v "$1" >/dev/null 2>&1; }
get() {
    if has curl; then curl -fsSL --retry 3 --output "$2" "$1"
    elif has fetch; then fetch -q -o "$2" "$1"
    elif has wget; then wget -q -O "$2" "$1"
    else die "install curl, fetch, or wget first"
    fi
}

kind=
case "$os" in
    linux)
        if has dpkg; then kind=deb
        elif has dnf || has zypper || has rpm; then kind=rpm
        elif has pacman; then kind=pkg.tar.zst
        fi ;;
    freebsd) if has pkg; then kind=pkg; fi ;;
esac
if [ "$mode" = auto ]; then
    if [ "$(id -u)" != 0 ]; then mode=user
    elif [ -n "$kind" ]; then mode=package
    else mode=tarball
    fi
fi
if [ "$mode" = package ]; then
    [ -n "$kind" ] || die "no supported package manager; use --user or --tarball"
    [ "$(id -u)" = 0 ] || die "--package needs root"
else
    kind=tar.gz
fi

stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
trap 'exit 1' HUP INT TERM
selection=pinned
if [ -z "$version" ]; then
    selection=$channel
    get "${site%/}/channel-$channel/version.txt" "$stage/version" || die "cannot resolve $channel"
    version=$(cat "$stage/version")
fi
version=${version#v}
case "$version" in *[!0-9.a-z-]*) die "invalid version: $version";; esac
printf '%s\n' "$version" | LC_ALL=C grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-(preview|snapshot)\.[0-9]+)?$' ||
    die "invalid version: $version"
root="${base%/}/v$version"
asset="spot-$os-$arch.$kind"
get "$root/checksums.txt" "$stage/checksums" || die "cannot download checksums for $version"
if [ -n "${SPOT_RELEASE_KEYRING:-}" ]; then
    case "$SPOT_RELEASE_KEYRING" in /*) ;; *) die "SPOT_RELEASE_KEYRING must be an absolute path";; esac
    get "$root/checksums.txt.sig" "$stage/checksums.sig" || die "cannot download checksum signature"
    gpgv --keyring "$SPOT_RELEASE_KEYRING" "$stage/checksums.sig" "$stage/checksums" ||
        die "cannot verify checksum signature"
fi
sha=
while read -r sum file; do
    if [ "$file" = "$asset" ]; then
        [ -z "$sha" ] || die "duplicate checksum for $asset"
        sha=$sum
    fi
done < "$stage/checksums"
printf '%s\n' "$sha" | LC_ALL=C grep -Eq '^[0-9a-f]{64}$' || die "missing or invalid checksum for $asset"
get "$root/$asset" "$stage/$asset" || die "cannot download $asset"
if has sha256sum; then actual=$(sha256sum "$stage/$asset"); actual=${actual%% *}
elif has sha256; then actual=$(sha256 -q "$stage/$asset")
elif has shasum; then actual=$(shasum -a 256 "$stage/$asset"); actual=${actual%% *}
else die "no SHA-256 verifier found"
fi
[ "$sha" = "$actual" ] || die "SHA-256 mismatch for $asset"

case "$kind" in
    deb) dpkg -i "$stage/$asset" ;;
    rpm)
        if has dnf; then dnf -y install "$stage/$asset"
        elif has zypper; then zypper --non-interactive install --oldpackage "$stage/$asset"
        else rpm -U --oldpackage --replacepkgs "$stage/$asset"
        fi ;;
    pkg.tar.zst) pacman --noconfirm -U "$stage/$asset" ;;
    pkg) pkg add -f "$stage/$asset" ;;
    tar.gz)
        if [ "$mode" = user ]; then dest="${HOME:?HOME is not set}/.local/bin"
        else dest=/usr/local/bin
        fi
        [ ! -d "$dest/spot" ] && [ ! -d "$dest/spot-open" ] || die "install destination contains a directory named spot or spot-open"
        mkdir -p "$dest"
        tar -xzf "$stage/$asset" -C "$stage" spot
        tmp=$(mktemp "$dest/.spot.XXXXXXXX")
        trap 'rm -rf -- "$stage"; rm -f -- "$tmp"' EXIT
        install -m 0755 "$stage/spot" "$tmp"
        mv -f -- "$tmp" "$dest/spot"
        ln -sf spot "$dest/spot-open"
        printf 'Installed Spot %s (%s) at %s/spot\n' "$version" "$selection" "$dest" ;;
esac
