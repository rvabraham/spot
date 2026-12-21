Name: spot
Version: %{spot_version}
Release: %{spot_release}
Summary: Spot terminal multiplexer server and CLI
License: LicenseRef-Spot
URL: https://github.com/rvabraham/spot
AutoReqProv: no
%global debug_package %{nil}
%global __strip /bin/true

%description
Spot terminal multiplexer server and CLI.

%install
install -Dm755 "%{spot_binary}" "%{buildroot}%{_bindir}/spot"
ln -s spot "%{buildroot}%{_bindir}/spot-open"
cp -a "%{spot_units}/." "%{buildroot}/"

%post
if [ "$1" -gt 1 ]; then set -- upgrade; else set -- install; fi
%{lua:print(io.open(rpm.expand("%{spot_hooks}/postinstall.sh")):read("*a"))}

%preun
if [ "$1" = 0 ]; then
%{lua:print(io.open(rpm.expand("%{spot_hooks}/preremove.sh")):read("*a"))}
fi

%postun
if [ "$1" = 0 ] && [ -d /run/systemd/system ]; then
    systemctl daemon-reload || true
fi

%files
%{_bindir}/spot
%{_bindir}/spot-open
/usr/lib/systemd/system/spot.service
/usr/lib/systemd/system/spot.socket
/usr/lib/systemd/system/spot-login-server.service
/usr/lib/systemd/system/spot-login-server.socket
/usr/lib/systemd/user/spot.service
/usr/lib/systemd/user/spot.socket
/usr/lib/sysusers.d/spot.conf
/usr/lib/tmpfiles.d/spot.conf
%config(noreplace) /etc/spot/accounts.jsonc
/usr/share/spot/pam.d/spot-login-server.redhat
/usr/share/spot/pam.d/spot-login-server.suse
