if [ "${PKG_ROOTDIR:-/}" = / ] && service spot onestatus >/dev/null 2>&1; then
    echo "spot: the running service still uses the old version. Run 'service spot restart' to update it."
fi
