if command -v systemd-sysusers >/dev/null 2>&1; then
    systemd-sysusers spot.conf || true
fi
if [ -d /run/systemd/system ]; then
    systemctl daemon-reload || true
    if [ "$1" = upgrade ]; then
        systemctl try-restart spot.service || true
    fi
fi
if [ "$1" = install ]; then
    echo "spot: to serve the spot account, run: systemctl enable --now spot.service"
    echo "spot: to start that server only when a client connects, run: systemctl enable --now spot.socket"
    echo "spot: to run a personal server for your own account, run: spot server install"
fi
