# Spot for macOS

Build or test the `Spot` scheme in `Spot.xcodeproj` with Xcode. Set `GHOSTTY_PREFIX` to libghostty-vt built from Ghostty `c50ec0bb` and `GO_BINARY` to Go 1.23 or newer.

For server-channel updates, set the Xcode build setting `SPOT_SERVER_HELPER_PUBLIC_KEY` to the base64-encoded raw 32-byte public key for the Pages helper catalog signer. Builds without that pinned key can use the bundled server but cannot install channel updates.
