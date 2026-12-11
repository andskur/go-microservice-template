package repository

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uptrace/bun/driver/pgdriver"

	"microservice-template/config"
)

func TestDriverOptions_Timeouts(t *testing.T) {
	base := config.DatabaseConfig{Host: "localhost", Port: 5432, User: "dev", Name: "app"}
	defaults := pgdriver.NewConnector().Config()

	tests := []struct {
		name                       string
		dial, read, write          string
		wantDial, wantRead, wantWr time.Duration
		wantErr                    bool
	}{
		{
			name: "configured", dial: "2s", read: "15s", write: "3s",
			wantDial: 2 * time.Second, wantRead: 15 * time.Second, wantWr: 3 * time.Second,
		},
		// Empty values keep the pgdriver defaults.
		{name: "defaults", wantDial: defaults.DialTimeout, wantRead: defaults.ReadTimeout, wantWr: defaults.WriteTimeout},
		{name: "invalid", dial: "soon", wantErr: true},
		{name: "zero", read: "0s", wantErr: true},
		{name: "negative", write: "-1s", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base
			cfg.DialTimeout, cfg.ReadTimeout, cfg.WriteTimeout = tt.dial, tt.read, tt.write

			driverOpts, err := driverOptions(&cfg)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			got := pgdriver.NewConnector(driverOpts...).Config()
			if got.DialTimeout != tt.wantDial || got.ReadTimeout != tt.wantRead || got.WriteTimeout != tt.wantWr {
				t.Fatalf("timeouts dial=%v read=%v write=%v, want %v %v %v",
					got.DialTimeout, got.ReadTimeout, got.WriteTimeout, tt.wantDial, tt.wantRead, tt.wantWr)
			}
		})
	}
}

// newTestCA returns the PEM of a self-signed CA and a server certificate signed by it.
func newTestCA(t *testing.T) (caPEM []byte, leaf *x509.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "db.internal"},
		DNSNames:     []string{"db.internal"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err = x509.ParseCertificate(leafDER)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), leaf
}

func tlsConfigFor(t *testing.T, cfg *config.DatabaseConfig) *tls.Config {
	t.Helper()
	driverOpts, err := driverOptions(cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return pgdriver.NewConnector(driverOpts...).Config().TLSConfig
}

func TestDriverOptions_SSLRootCert(t *testing.T) {
	caPEM, leaf := newTestCA(t)
	dir := t.TempDir()
	caPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caPath, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	junkPath := filepath.Join(dir, "junk.pem")
	if err := os.WriteFile(junkPath, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := config.DatabaseConfig{Host: "db.internal", Port: 5432, User: "dev", Name: "app"}
	peer := tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}

	t.Run("verify-ca trusts the bundle", func(t *testing.T) {
		cfg := base
		cfg.SSLMode, cfg.SSLRootCert = "verify-ca", caPath
		if err := tlsConfigFor(t, &cfg).VerifyConnection(peer); err != nil {
			t.Fatalf("chain signed by ssl_root_cert must verify: %v", err)
		}
	})

	t.Run("verify-ca without bundle uses system roots", func(t *testing.T) {
		cfg := base
		cfg.SSLMode = "verify-ca"
		if err := tlsConfigFor(t, &cfg).VerifyConnection(peer); err == nil {
			t.Fatal("private CA must not verify against the system roots")
		}
	})

	t.Run("verify-full uses the bundle and the host name", func(t *testing.T) {
		cfg := base
		cfg.SSLMode, cfg.SSLRootCert = "verify-full", caPath
		tlsCfg := tlsConfigFor(t, &cfg)
		if tlsCfg.RootCAs == nil || tlsCfg.ServerName != "db.internal" || tlsCfg.InsecureSkipVerify {
			t.Fatalf("verify-full must use the bundle and verify the host: %+v", tlsCfg)
		}
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: tlsCfg.RootCAs, DNSName: "db.internal"}); err != nil {
			t.Fatalf("leaf must verify against RootCAs: %v", err)
		}
	})

	errCases := []struct {
		name, mode, path string
	}{
		{name: "missing file", mode: "verify-full", path: filepath.Join(dir, "missing.pem")},
		{name: "no PEM certificates", mode: "verify-ca", path: junkPath},
		{name: "require does not verify", mode: "require", path: caPath},
		{name: "disable", mode: "disable", path: caPath},
	}
	for _, tt := range errCases {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base
			cfg.SSLMode, cfg.SSLRootCert = tt.mode, tt.path
			if _, err := driverOptions(&cfg); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}
