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
if [ -n "${SPOT_SERVER_HELPER_PUBLIC_KEY:-}" ]; then
    printf '%s' "$SPOT_SERVER_HELPER_PUBLIC_KEY" > "$resources/server-helper-public-key"
else
    rm -f "$resources/server-helper-public-key"
fi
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
server_version="${SPOT_SERVER_VERSION:-$MARKETING_VERSION}"
"$GO_BINARY" build -buildvcs=false -tags ghostty \
    -ldflags "-X github.com/rvabraham/spot/server/internal/buildversion.version=$server_version -linkmode external -extldflags -Wl,-rpath,@executable_path/../../Frameworks" \
    -o "$resources/bin/spot" ./cmd/spot
codesign --force --sign "${EXPANDED_CODE_SIGN_IDENTITY:--}" "$resources/bin/spot"

helper="$TARGET_BUILD_DIR/$CONTENTS_FOLDER_PATH/Helpers/Spot Server.app"
mkdir -p "$helper/Contents/MacOS" "$helper/Contents/Frameworks"
cp "$resources/bin/spot" "$helper/Contents/MacOS/spot"
cp "$frameworks/libghostty-vt.1.dylib" "$helper/Contents/Frameworks/libghostty-vt.1.dylib"
install_name_tool -rpath '@executable_path/../../Frameworks' '@executable_path/../Frameworks' "$helper/Contents/MacOS/spot"
/usr/bin/plutil -create xml1 "$helper/Contents/Info.plist"
/usr/bin/plutil -insert CFBundleIdentifier -string com.rvabraham.spot.server "$helper/Contents/Info.plist"
/usr/bin/plutil -insert CFBundleName -string 'Spot Server' "$helper/Contents/Info.plist"
/usr/bin/plutil -insert CFBundleExecutable -string spot "$helper/Contents/Info.plist"
/usr/bin/plutil -insert CFBundlePackageType -string APPL "$helper/Contents/Info.plist"
/usr/bin/plutil -insert CFBundleVersion -string "$CURRENT_PROJECT_VERSION" "$helper/Contents/Info.plist"
/usr/bin/plutil -insert CFBundleShortVersionString -string "$server_version" "$helper/Contents/Info.plist"
/usr/bin/plutil -insert SpotServerMinAPIRevision -integer 31 "$helper/Contents/Info.plist"
/usr/bin/plutil -insert SpotServerAPIRevision -integer 57 "$helper/Contents/Info.plist"
codesign --force --sign "${EXPANDED_CODE_SIGN_IDENTITY:--}" "$helper"
