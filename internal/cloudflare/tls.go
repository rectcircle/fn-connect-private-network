package cloudflare

import (
	"crypto/tls"
	"crypto/x509"
	_ "embed"
)

// Cloudflare Tunnel trust anchors, copied from cloudflare/cloudflared 2026.10.4
// tlsconfig/cloudflare_ca.go (Apache-2.0); see THIRD_PARTY_NOTICES.md.
//
//go:embed tunnel-roots.pem
var tunnelRoots []byte

func ProbeTLSConfig(protocol string) *tls.Config {
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		roots = x509.NewCertPool()
	}
	roots.AppendCertsFromPEM(tunnelRoots)
	config := &tls.Config{RootCAs: roots, ServerName: "probe.cftunnel.com", MinVersion: tls.VersionTLS12}
	if protocol == "quic" {
		config.MinVersion = tls.VersionTLS13
		config.NextProtos = []string{"argotunnel"}
	}
	return config
}
