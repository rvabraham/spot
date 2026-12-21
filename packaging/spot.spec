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

%files
%{_bindir}/spot
%{_bindir}/spot-open
