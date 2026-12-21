if [ "${PKG_ROOTDIR:-/}" = / ] && [ -z "${PKG_UPGRADE:-}" ]; then
    if service spot onestatus >/dev/null 2>&1; then
        service spot onestop || true
    fi
fi
