if [ -d /run/systemd/system ]; then
    systemctl stop spot.socket spot.service spot-login-server.socket spot-login-server.service || true
fi
if command -v systemctl >/dev/null 2>&1; then
    systemctl disable spot.socket spot.service spot-login-server.socket spot-login-server.service >/dev/null 2>&1 || true
    systemctl --global disable spot.socket spot.service >/dev/null 2>&1 || true
fi
if [ -L /etc/pam.d/spot-login-server ]; then
    case "$(readlink /etc/pam.d/spot-login-server)" in
        /usr/share/spot/pam.d/*) rm -f /etc/pam.d/spot-login-server ;;
    esac
fi
