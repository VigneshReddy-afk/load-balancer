//go:build ignore

// gen-cert.go generates a self-signed TLS certificate for local HTTPS testing.
//
// Run from the tiding/ folder:
//
//	go run scripts/gen-cert.go
//
// Output:
//
//	certs/server.crt  — certificate (valid 2 years)
//	certs/server.key  — private key (RSA 2048)
package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"time"
)

func main() {
	if err := os.MkdirAll("certs", 0755); err != nil {
		fmt.Println("ERROR: cannot create certs/ directory:", err)
		os.Exit(1)
	}

	// Generate RSA 2048 private key.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		fmt.Println("ERROR: key generation failed:", err)
		os.Exit(1)
	}

	// Build certificate template.
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization: []string{"Tiding Local"},
			CommonName:   "localhost",
		},
		DNSNames:    []string{"localhost"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		NotBefore:   time.Now(),
		NotAfter:    time.Now().Add(2 * 365 * 24 * time.Hour), // 2 years
		KeyUsage:    x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA:        true,
	}

	// Self-sign the certificate.
	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		fmt.Println("ERROR: certificate creation failed:", err)
		os.Exit(1)
	}

	// Write certs/server.crt
	certFile, err := os.Create("certs/server.crt")
	if err != nil {
		fmt.Println("ERROR: cannot create certs/server.crt:", err)
		os.Exit(1)
	}
	pem.Encode(certFile, &pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	certFile.Close()

	// Write certs/server.key
	keyFile, err := os.Create("certs/server.key")
	if err != nil {
		fmt.Println("ERROR: cannot create certs/server.key:", err)
		os.Exit(1)
	}
	pem.Encode(keyFile, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	keyFile.Close()

	fmt.Println("Certificate  =>  certs/server.crt")
	fmt.Println("Private key  =>  certs/server.key")
	fmt.Println("")
	fmt.Println("Next steps:")
	fmt.Println("  1. Open tiding.yaml")
	fmt.Println("  2. Change  addr: \":8090\"  to  addr: \":8443\"")
	fmt.Println("  3. Uncomment the tls: block (remove the # from the 3 lines)")
	fmt.Println("  4. Stop Tiding and restart it")
	fmt.Println("  5. Test:  curl -k https://localhost:8443/health")
}
