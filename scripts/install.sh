#!/bin/sh
# Install Herd from the latest stable GitHub release. No root or Go needed.
set -eu

fail() {
    printf 'herd installer: %s\n' "$*" >&2
    exit 1
}

main() {
    case "$(uname -s)" in
        Linux) os=linux ;;
        Darwin) os=darwin ;;
        *) fail 'Use the archive for your platform from https://github.com/S33G/herd/releases' ;;
    esac
    case "$(uname -m)" in
        x86_64|amd64) arch=amd64 ;;
        arm64|aarch64) arch=arm64 ;;
        *) fail 'Only amd64 and arm64 are supported' ;;
    esac

    base=https://github.com/S33G/herd/releases/latest/download
    archive="herd_${os}_${arch}.tar.gz"
    dest=${HERD_INSTALL_DIR:-"$HOME/.local/bin"}
    work=$(mktemp -d)
    trap 'rm -rf "$work"' 0
    trap 'exit 1' HUP INT TERM
    curl -fsSL --proto '=https' --proto-redir '=https' -o "$work/checksums.txt" "$base/checksums.txt" ||
        fail 'Could not download the checksums. A stable release must be published first.'
    expected=$(awk -v name="$archive" '$2 == name {print $1}' "$work/checksums.txt")
    [ -n "$expected" ] || fail "No published checksum for $archive"
    curl -fsSL --proto '=https' --proto-redir '=https' -o "$work/$archive" "$base/$archive" ||
        fail "Could not download $archive"
    if command -v sha256sum >/dev/null 2>&1; then
        actual=$(sha256sum < "$work/$archive")
    elif command -v shasum >/dev/null 2>&1; then
        actual=$(shasum -a 256 < "$work/$archive")
    else
        fail 'A SHA-256 tool (sha256sum or shasum) is required'
    fi
    [ "${actual%% *}" = "$expected" ] || fail "Checksum mismatch for $archive"
    tar -xOzf "$work/$archive" herd > "$work/herd"
    [ -s "$work/herd" ] || fail 'The archive does not contain a usable herd binary'
    mkdir -p "$dest"
    install -m 755 "$work/herd" "$dest/herd"
    printf 'Installed %s\n' "$dest/herd"
    case ":$PATH:" in
        *":$dest:"*) ;;
        *) printf 'Add %s to your PATH to run herd.\n' "$dest" ;;
    esac
}

main
