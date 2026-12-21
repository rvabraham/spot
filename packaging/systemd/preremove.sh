if [ -d /run/systemd/system ]; then
    systemctl stop spot.socket spot.service || true
fi
if command -v systemctl >/dev/null 2>&1; then
    systemctl disable spot.socket spot.service >/dev/null 2>&1 || true
    systemctl --global disable spot.socket spot.service >/dev/null 2>&1 || true
fi
