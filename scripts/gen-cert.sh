#!/usr/bin/env bash
# gen-cert.sh — generate a self-signed TLS certificate for local HTTPS.
#
# Usage:
#   cd Load\ Balancer/tiding
#   bash scripts/gen-cert.sh
#
# Output:
#   certs/server.crt  — certificate (valid for 825 days)
#   certs/server.key  — private key
#
# Then uncomment the tls: block in tiding.yaml and change addr to ":8443".
# Your frontend hits https://localhost:8443 and Tiding terminates TLS,
# forwarding plain HTTP to your Spring Boot backends.

set -euo pipefail

CERT_DIR="certs"
mkdir -p "$CERT_DIR"

openssl req -x509 -nodes -newkey rsa:2048 \
  -keyout  "$CERT_DIR/server.key" \
  -out     "$CERT_DIR/server.crt" \
  -days    825 \
  -subj    "/C=US/ST=Local/L=Local/O=Tiding/CN=localhost" \
  -addext  "subjectAltName=DNS:localhost,IP:127.0.0.1"

echo ""
echo "✓ Certificate written to $CERT_DIR/server.crt"
echo "✓ Private key  written to $CERT_DIR/server.key"
echo ""
echo "Next steps:"
echo "  1. Open tiding.yaml"
echo "  2. Change  addr: \":8090\"  →  addr: \":8443\""
echo "  3. Uncomment the tls: block"
echo "  4. Restart Tiding"
echo "  5. Your frontend connects to https://localhost:8443"
echo ""
echo "Note: browsers will show a security warning for self-signed certs."
echo "Click 'Advanced → Proceed' once, or add the cert to your OS trust store."
