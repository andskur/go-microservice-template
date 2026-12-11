package tlsreload

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"microservice-template/pkg/tlsreload/tlstest"
)

// handshake runs one TLS connection against a server using serverCfg on
// 127.0.0.1:0. It returns the serial of the server certificate seen by the
// client, or an error if the handshake (on either side) failed.
func handshake(t *testing.T, serverCfg, clientCfg *tls.Config) (*big.Int, error) {
	t.Helper()

	lis, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer lis.Close()

	serverErr := make(chan error, 1)
	go func() {
		raw, err := lis.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		conn := tls.Server(raw, serverCfg)
		defer conn.Close()
		if err := conn.HandshakeContext(context.Background()); err != nil {
			serverErr <- err
			return
		}
		_, err = conn.Write([]byte("k"))
		serverErr <- err
	}()

	dialer := &tls.Dialer{Config: clientCfg}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	raw, err := dialer.DialContext(ctx, "tcp", lis.Addr().String())
	if err != nil {
		<-serverErr
		return nil, err
	}
	conn, ok := raw.(*tls.Conn)
	if !ok {
		t.Fatalf("unexpected conn type %T", raw)
	}
	defer conn.Close()

	// With TLS 1.3 a rejected client certificate surfaces on the first read.
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
		<-serverErr
		return nil, err
	}
	if err := <-serverErr; err != nil {
		return nil, err
	}

	return conn.ConnectionState().PeerCertificates[0].SerialNumber, nil
}

type pki struct {
	ca     *tlstest.CA
	server tlstest.Files
	client tlstest.Files
}

// newPKI writes a server and a client key pair, both issued by one CA.
func newPKI(t *testing.T) *pki {
	t.Helper()

	ca := tlstest.NewCA(t, "test-ca")
	return &pki{
		ca:     ca,
		server: tlstest.WriteFiles(t, t.TempDir(), ca.Issue(t, "server"), ca.PEM),
		client: tlstest.WriteFiles(t, t.TempDir(), ca.Issue(t, "client"), ca.PEM),
	}
}

func mustNew(t *testing.T, f tlstest.Files, interval time.Duration) *Reloader {
	t.Helper()

	r, err := New(Files{CertFile: f.Cert, KeyFile: f.Key, CAFile: f.CA}, interval)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return r
}

func TestNew_Validation(t *testing.T) {
	p := newPKI(t)
	garbage := filepath.Join(t.TempDir(), "garbage.pem")
	if err := os.WriteFile(garbage, []byte("not pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing.pem")

	tests := []struct {
		name     string
		files    Files
		interval time.Duration
		wantErr  bool
	}{
		{name: "full", files: Files{CertFile: p.server.Cert, KeyFile: p.server.Key, CAFile: p.server.CA}},
		{name: "ca only", files: Files{CAFile: p.server.CA}},
		{name: "nothing", files: Files{}},
		{name: "cert without key", files: Files{CertFile: p.server.Cert}, wantErr: true},
		{name: "missing cert", files: Files{CertFile: missing, KeyFile: p.server.Key}, wantErr: true},
		{name: "missing CA", files: Files{CAFile: missing}, wantErr: true},
		{name: "invalid CA", files: Files{CAFile: garbage}, wantErr: true},
		{name: "mismatched key", files: Files{CertFile: p.server.Cert, KeyFile: p.client.Key}, wantErr: true},
		{name: "negative interval", files: Files{}, interval: -time.Second, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(tt.files, tt.interval)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestMutualTLS(t *testing.T) {
	p := newPKI(t)
	server := mustNew(t, p.server, 0)
	serverCfg := server.ServerConfig(tls.RequireAndVerifyClientCert)

	t.Run("client with certificate", func(t *testing.T) {
		client := mustNew(t, p.client, 0)
		if _, err := handshake(t, serverCfg, client.ClientConfig("localhost")); err != nil {
			t.Fatalf("mTLS handshake failed: %v", err)
		}
	})

	t.Run("client without certificate is rejected", func(t *testing.T) {
		client, err := New(Files{CAFile: p.client.CA}, 0)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if _, err := handshake(t, serverCfg, client.ClientConfig("localhost")); err == nil {
			t.Fatal("expected handshake without client certificate to fail")
		}
	})

	t.Run("client from another CA is rejected", func(t *testing.T) {
		other := tlstest.NewCA(t, "other-ca")
		files := tlstest.WriteFiles(t, t.TempDir(), other.Issue(t, "intruder"), p.ca.PEM)
		client := mustNew(t, files, 0)
		if _, err := handshake(t, serverCfg, client.ClientConfig("localhost")); err == nil {
			t.Fatal("expected handshake with untrusted client certificate to fail")
		}
	})

	t.Run("server name mismatch is rejected", func(t *testing.T) {
		client := mustNew(t, p.client, 0)
		if _, err := handshake(t, serverCfg, client.ClientConfig("not-the-server")); err == nil {
			t.Fatal("expected handshake with wrong server name to fail")
		}
	})
}

func TestReload_RotatedServerCertificate(t *testing.T) {
	p := newPKI(t)
	dir := filepath.Dir(p.server.Cert)
	server := mustNew(t, p.server, 0)
	serverCfg := server.ServerConfig(tls.RequireAndVerifyClientCert)
	client := mustNew(t, p.client, 0)

	first, err := handshake(t, serverCfg, client.ClientConfig("localhost"))
	if err != nil {
		t.Fatalf("first handshake: %v", err)
	}

	rotated := p.ca.Issue(t, "server")
	tlstest.WriteFiles(t, dir, rotated, p.ca.PEM)

	second, err := handshake(t, serverCfg, client.ClientConfig("localhost"))
	if err != nil {
		t.Fatalf("handshake after rotation: %v", err)
	}
	if second.Cmp(first) == 0 || second.Cmp(rotated.Serial) != 0 {
		t.Fatalf("expected rotated serial %v, got %v (before: %v)", rotated.Serial, second, first)
	}
}

func TestReload_RotatedClientCertificateAndCABundle(t *testing.T) {
	p := newPKI(t)
	server := mustNew(t, p.server, 0)
	serverCfg := server.ServerConfig(tls.RequireAndVerifyClientCert)

	// The client moves to a new CA; the server does not trust it yet.
	newCA := tlstest.NewCA(t, "new-ca")
	clientFiles := tlstest.WriteFiles(t, t.TempDir(), newCA.Issue(t, "client"), p.ca.PEM)
	client := mustNew(t, clientFiles, 0)

	if _, err := handshake(t, serverCfg, client.ClientConfig("localhost")); err == nil {
		t.Fatal("expected client from untrusted CA to be rejected")
	}

	// Server CA bundle now contains both CAs (as during a CA rollover).
	bundle := append(append([]byte{}, p.ca.PEM...), newCA.PEM...)
	tlstest.WriteFiles(t, filepath.Dir(p.server.Cert), p.ca.Issue(t, "server"), bundle)

	if _, err := handshake(t, serverCfg, client.ClientConfig("localhost")); err != nil {
		t.Fatalf("expected client to be accepted after CA bundle reload: %v", err)
	}
}

// TestReload_KubernetesSymlinkSwap mimics a mounted secret: tls.crt is a
// symlink to ..data/tls.crt, and ..data is atomically re-pointed on update.
func TestReload_KubernetesSymlinkSwap(t *testing.T) {
	ca := tlstest.NewCA(t, "ca")
	mount := t.TempDir()

	writeVersion := func(name string) *tlstest.Leaf {
		leaf := ca.Issue(t, "server")
		versionDir := filepath.Join(mount, name)
		if err := os.Mkdir(versionDir, 0o700); err != nil {
			t.Fatal(err)
		}
		tlstest.WriteFiles(t, versionDir, leaf, ca.PEM)

		tmpLink := filepath.Join(mount, "..data_tmp")
		if err := os.Symlink(name, tmpLink); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmpLink, filepath.Join(mount, "..data")); err != nil {
			t.Fatal(err)
		}
		return leaf
	}

	writeVersion("..v1")
	for _, f := range []string{"tls.crt", "tls.key", "ca.crt"} {
		if err := os.Symlink(filepath.Join("..data", f), filepath.Join(mount, f)); err != nil {
			t.Fatal(err)
		}
	}

	files := tlstest.Files{
		Cert: filepath.Join(mount, "tls.crt"),
		Key:  filepath.Join(mount, "tls.key"),
		CA:   filepath.Join(mount, "ca.crt"),
	}
	server := mustNew(t, files, 0)
	clientFiles := tlstest.WriteFiles(t, t.TempDir(), ca.Issue(t, "client"), ca.PEM)
	client := mustNew(t, clientFiles, 0)

	v2 := writeVersion("..v2")

	got, err := handshake(t, server.ServerConfig(tls.RequireAndVerifyClientCert), client.ClientConfig("localhost"))
	if err != nil {
		t.Fatalf("handshake: %v", err)
	}
	if got.Cmp(v2.Serial) != 0 {
		t.Fatalf("expected serial of swapped-in certificate %v, got %v", v2.Serial, got)
	}
}

func TestReload_KeepsPreviousOnInvalidFiles(t *testing.T) {
	p := newPKI(t)
	server := mustNew(t, p.server, 0)
	before := server.Certificate()

	// Half-rotated pair: new certificate with the old key does not match.
	if err := os.WriteFile(p.server.Cert, p.ca.Issue(t, "server").CertPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.server.CA, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}

	if server.Certificate() != before {
		t.Fatal("expected previous certificate to be kept on invalid key pair")
	}
	if server.CAPool() == nil {
		t.Fatal("expected previous CA pool to be kept")
	}

	client := mustNew(t, p.client, 0)
	if _, err := handshake(t, server.ServerConfig(tls.RequireAndVerifyClientCert), client.ClientConfig("localhost")); err != nil {
		t.Fatalf("handshake with previous material: %v", err)
	}
}

func TestReload_RespectsInterval(t *testing.T) {
	p := newPKI(t)
	server := mustNew(t, p.server, time.Hour)
	before := server.Certificate()

	tlstest.WriteFiles(t, filepath.Dir(p.server.Cert), p.ca.Issue(t, "server"), p.ca.PEM)

	if server.Certificate() != before {
		t.Fatal("expected no reload before the interval elapsed")
	}
}

func TestReload_CAAndKeyPairReloadIndependently(t *testing.T) {
	p := newPKI(t)
	r := mustNew(t, p.server, 0)
	beforeCert, beforePool := r.Certificate(), r.CAPool()

	// Broken pair (new certificate, old key) while the CA bundle rolls over:
	// the new CA must still be picked up.
	if err := os.WriteFile(p.server.Cert, p.ca.Issue(t, "server").CertPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	newCA := tlstest.NewCA(t, "new-ca")
	if err := os.WriteFile(p.server.CA, append(append([]byte(nil), p.ca.PEM...), newCA.PEM...), 0o600); err != nil {
		t.Fatal(err)
	}

	if r.Certificate() != beforeCert {
		t.Fatal("expected previous certificate to be kept on a broken key pair")
	}
	if r.CAPool() == beforePool {
		t.Fatal("CA bundle was not reloaded while the key pair was broken")
	}

	// And the other way around: a broken CA bundle does not block a valid new pair.
	rotated := p.ca.Issue(t, "server")
	tlstest.WriteFiles(t, filepath.Dir(p.server.Cert), rotated, []byte("garbage"))
	leaf, err := x509.ParseCertificate(r.Certificate().Certificate[0])
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	if leaf.SerialNumber.Cmp(rotated.Serial) != 0 {
		t.Fatal("key pair was not reloaded while the CA bundle was broken")
	}
}
