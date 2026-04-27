// Package tls provides helpers for configuring TLS termination in Tiding.
package tls

import (
	"crypto/tls"
	"fmt"
)

// BuildConfig returns a hardened tls.Config for use with Tiding's listener.
// certFile and keyFile are paths to PEM-encoded certificate and private key.
func BuildConfig(certFile, keyFile string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("tls: load key pair: %w", err)
	}

	cfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		// Minimum TLS 1.2; prefer TLS 1.3.
		MinVersion: tls.VersionTLS12,
		// Modern cipher suite list (forward-secret + AEAD only).
		CipherSuites: []uint16{
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
		},
		// Prefer server cipher order.
		PreferServerCipherSuites: true,
	}
	return cfg, nil
}
