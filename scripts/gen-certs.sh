#!/usr/bin/env bash
# Generates a self-signed certificate for local TLS testing.
# Output: certs/server.crt and certs/server.key
set -euo pipefail

CERT_DIR="certs"
mkdir -p "$CERT_DIR"

openssl req -x509 -newkey rsa:4096 \
  -keyout "$CERT_DIR/server.key" \
  -out    "$CERT_DIR/server.crt" \
  -days   365 \
  -nodes \
  -subj "/CN=localhost" \
  -addext "subjectAltName=DNS:localhost,IP:127.0.0.1"

echo "Certificate written to $CERT_DIR/server.crt"
echo "Private key written  to $CERT_DIR/server.key"
