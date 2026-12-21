root=${PKG_ROOTDIR:-/}
pw -R "$root" groupshow spot >/dev/null 2>&1 || pw -R "$root" groupadd spot
pw -R "$root" usershow spot >/dev/null 2>&1 ||
    pw -R "$root" useradd spot -g spot -d /var/db/spot -s /usr/sbin/nologin -c 'Spot server account'
