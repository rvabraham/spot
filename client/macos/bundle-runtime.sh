#!/bin/sh
set -eu

ghostty_lib="$GHOSTTY_PREFIX/lib/libghostty-vt.1.dylib"
if [ ! -f "$ghostty_lib" ]; then
    echo "error: set GHOSTTY_PREFIX to a libghostty-vt install built from c50ec0bb" >&2
    exit 1
fi
frameworks="$TARGET_BUILD_DIR/$FRAMEWORKS_FOLDER_PATH"
resources="$TARGET_BUILD_DIR/$UNLOCALIZED_RESOURCES_FOLDER_PATH"
mkdir -p "$frameworks" "$resources/bin"
cp -L "$ghostty_lib" "$frameworks/libghostty-vt.1.dylib"
codesign --force --sign "${EXPANDED_CODE_SIGN_IDENTITY:--}" "$frameworks/libghostty-vt.1.dylib"

cd "$SRCROOT/../../server"
export PKG_CONFIG_PATH="$GHOSTTY_PREFIX/lib/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"
export CGO_ENABLED=1
arch="${CURRENT_ARCH:-}"
if [ "$arch" = undefined_arch ] || [ -z "$arch" ]; then
    arch="${ARCHS%% *}"
fi
case "$arch" in
    arm64) export GOARCH=arm64 ;;
    x86_64) export GOARCH=amd64 ;;
    *) echo "error: unsupported architecture $arch" >&2; exit 1 ;;
esac
export CGO_CFLAGS="-arch $arch"
export CGO_LDFLAGS="-arch $arch"
"$GO_BINARY" build -buildvcs=false -tags ghostty \
    -ldflags '-linkmode external -extldflags -Wl,-rpath,@executable_path/../../Frameworks' \
    -o "$resources/bin/spot" ./cmd/spot
codesign --force --sign "${EXPANDED_CODE_SIGN_IDENTITY:--}" "$resources/bin/spot"
