if [ -d /usr/share/spot/pam.d ]; then
    family=redhat
    for dir in /etc/pam.d /usr/lib/pam.d /usr/etc/pam.d; do
        if [ -e "$dir/password-auth" ]; then family=redhat; break; fi
        if [ -e "$dir/common-account" ]; then family=suse; break; fi
    done
    policy=/etc/pam.d/spot-login-server
    if [ -L "$policy" ]; then
        case "$(readlink "$policy")" in
            /usr/share/spot/pam.d/*) ln -sfn "/usr/share/spot/pam.d/spot-login-server.$family" "$policy" ;;
        esac
    elif [ ! -e "$policy" ]; then
        mkdir -p /etc/pam.d
        ln -s "/usr/share/spot/pam.d/spot-login-server.$family" "$policy"
    fi
fi
if command -v systemd-sysusers >/dev/null 2>&1; then
    systemd-sysusers spot.conf || true
fi
if [ -d /run/systemd/system ]; then
    systemctl daemon-reload || true
    if [ "$1" = upgrade ]; then
        systemctl try-restart spot.service spot-login-server.service || true
    fi
fi
if [ "$1" = install ]; then
    echo "spot: to serve the spot account, run: systemctl enable --now spot.service"
    echo "spot: to start that server only when a client connects, run: systemctl enable --now spot.socket"
    echo "spot: configure /etc/spot/accounts.jsonc, then enable spot-login-server.service or spot-login-server.socket for multi-account logins"
    echo "spot: to run a personal server for your own account, run: spot server install"
fi
