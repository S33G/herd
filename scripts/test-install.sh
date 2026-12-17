#!/bin/sh
# Exercise the installer without the network or touching the user's home.
set -eu

installer=$(dirname "$0")/install.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' 0
mkdir -p "$work/bin" "$work/assets"
export HERD_INSTALL_DIR="$work/install" ASSETS="$work/assets"
export PATH="$work/bin:$PATH"

cat > "$work/bin/curl" <<'EOF'
#!/bin/sh
set -eu
while [ "$#" -gt 0 ]; do
    case "$1" in
        -o) dest=$2; shift ;;
        https://github.com/S33G/herd/releases/latest/download/*) asset=${1##*/} ;;
    esac
    shift
done
cp "$ASSETS/$asset" "$dest"
EOF
cat > "$work/bin/uname" <<'EOF'
#!/bin/sh
case "$1" in
    -s) printf '%s\n' "$TEST_OS" ;;
    -m) printf '%s\n' "$TEST_ARCH" ;;
    *) exit 1 ;;
esac
EOF
chmod +x "$work/bin/curl" "$work/bin/uname"

check_install() {
    export TEST_OS="$1" TEST_ARCH="$2"
    archive="herd_$3_$4.tar.gz"
    printf '#!/bin/sh\nprintf "%%s\\n" herd-%s-%s\n' "$3" "$4" > "$ASSETS/herd"
    (
        cd "$ASSETS"
        tar -czf "$archive" herd
        if command -v sha256sum >/dev/null 2>&1; then
            sha256sum "$archive" > checksums.txt
        else
            shasum -a 256 "$archive" > checksums.txt
        fi
    )
    sh "$installer"
    [ "$("$HERD_INSTALL_DIR/herd")" = "herd-$3-$4" ]
}

check_install Linux x86_64 linux amd64
check_install Linux aarch64 linux arm64
check_install Darwin x86_64 darwin amd64
check_install Darwin arm64 darwin arm64

printf 'tampered\n' > "$ASSETS/herd_darwin_arm64.tar.gz"
if sh "$installer" > "$work/error" 2>&1; then
    echo 'Installer accepted an archive with a bad checksum' >&2
    exit 1
fi
grep -qi 'checksum' "$work/error"
[ "$("$HERD_INSTALL_DIR/herd")" = herd-darwin-arm64 ]

if [ -n "${HERD_TEST_DIST:-}" ]; then
    export ASSETS="$HERD_TEST_DIST"
    # Let the installer select the actual runner's archive this time.
    rm "$work/bin/uname"
    sh "$installer"
    "$HERD_INSTALL_DIR/herd" version
fi
