#!/usr/bin/env bash
set -euo pipefail
# shellcheck source=common.sh
source "$(dirname -- "$0")/common.sh"

umask 077
mkdir -p -- "$LAB_DIR"
cd -- "$LAB_DIR"
LAB_DIR=$(pwd -P)
export LAB_DIR
export SSL_CERT_FILE="$LAB_DIR/trust.pem"
export DNS_PORT ACME_PORT ACME_MGMT_PORT CONTROL_PORT

if ! "$HEADSCALE" version | grep -q '^headscale version v0\.30\.0-alpha\.1$'; then
  echo "This lab needs Headscale v0.30.0-alpha.1 (set HEADSCALE to its binary)." >&2
  exit 1
fi
for service in named pebble headscale; do
  if [[ -f "$service.pid" ]]; then
    echo "$service.pid exists; run down.sh first." >&2
    exit 1
  fi
done
trap '"$tool_dir/down.sh"' ERR

tsig-keygen -a hmac-sha256 lab-update > challenge.key
awk -F'"' '/secret/ {print $2}' challenge.key > challenge-secret
cat > named.conf <<EOF
options {
  directory ".";
  listen-on port $DNS_PORT { 127.0.0.1; };
  listen-on-v6 { none; };
  pid-file none;
  recursion no;
  dnssec-validation no;
};
controls {};
include "challenge.key";
zone "certs.example.test" {
  type primary;
  file "certs.zone";
  allow-update { key lab-update; };
};
EOF
if [[ ! -e certs.zone ]]; then
  cat > certs.zone <<'EOF'
$TTL 60
@ IN SOA ns.certs.example.test. hostmaster.certs.example.test. (1 60 60 60 60)
@ IN NS ns.certs.example.test.
ns IN A 127.0.0.1
EOF
fi

cat > pebble-cert.cnf <<'EOF'
[req]
distinguished_name = dn
prompt = no
x509_extensions = extensions
[dn]
CN = localhost
[extensions]
subjectAltName = DNS:localhost,IP:127.0.0.1
EOF
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -config pebble-cert.cnf \
  -keyout pebble-key.pem -out pebble-tls.pem > openssl.log 2>&1
cat > pebble.json <<EOF
{"pebble":{"listenAddress":"127.0.0.1:$ACME_PORT","managementListenAddress":"127.0.0.1:$ACME_MGMT_PORT","certificate":"pebble-tls.pem","privateKey":"pebble-key.pem","httpPort":5002,"tlsPort":5001}}
EOF

cat > headscale.yaml <<EOF
server_url: $control_url
listen_addr: 127.0.0.1:$CONTROL_PORT
unix_socket: headscale.sock
check_updates: false
noise:
  private_key_path: noise.key
database:
  sqlite:
    path: headscale.sqlite
dns:
  magic_dns: true
  base_domain: certs.example.test
  certificates:
    enabled: true
  challenge:
    propagation_timeout: 0s
    resolvers:
      - 127.0.0.1:$DNS_PORT
    provider:
      name: rfc2136
      server: 127.0.0.1:$DNS_PORT
      key_name: lab-update
      key_alg: hmac-sha256
      key: file:challenge-secret
EOF

start() {
  local name=$1
  shift
  nohup "$@" > "$name.log" 2>&1 < /dev/null &
  echo "$!" > "$name.pid"
}

ready() {
  local name=$1 attempt
  shift
  for ((attempt=0; attempt<40; attempt++)); do
    if ! kill -0 "$( < "$name.pid")" 2>/dev/null; then break; fi
    if "$@"; then return 0; fi
    sleep 0.25
  done
  echo "$name did not start; see $LAB_DIR/$name.log" >&2
  return 1
}

dns_ready() { dig +short +time=1 +tries=1 @127.0.0.1 -p "$DNS_PORT" ns.certs.example.test A | grep -qx 127.0.0.1; }
pebble_ready() { curl -fs --max-time 1 --cacert pebble-tls.pem "https://127.0.0.1:$ACME_MGMT_PORT/roots/0" -o pebble-root.pem; }
headscale_ready() { curl -fs --max-time 1 "$control_url/health" > /dev/null; }

start named "$BIND_NAMED" -g -c "$LAB_DIR/named.conf"
ready named dns_ready
start pebble env PEBBLE_VA_NOSLEEP=1 "$PEBBLE" -config pebble.json -dnsserver "127.0.0.1:$DNS_PORT"
ready pebble pebble_ready

system_roots=/etc/ssl/cert.pem
if [[ -r /etc/ssl/certs/ca-certificates.crt ]]; then system_roots=/etc/ssl/certs/ca-certificates.crt; fi
cat pebble-tls.pem pebble-root.pem "$system_roots" > trust.pem

start headscale "$HEADSCALE" -c headscale.yaml serve
ready headscale headscale_ready
if [[ ! -e headscale-user.created ]]; then
  "$HEADSCALE" -c headscale.yaml users create lab-operator > user.log 2>&1
  touch headscale-user.created
fi
for node in rex spot peer; do
  "$HEADSCALE" -c headscale.yaml auth keys create lab-operator --expiry 24h > "$node.auth" 2> "$node-auth.log"
  chmod 600 "$node.auth"
done
trap - ERR
echo "Tailnet lab ready: $control_url"
