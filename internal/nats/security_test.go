package nats

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"

	"microservice-template/pkg/logger"
)

func TestRedactURLs(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "no userinfo", in: "nats://localhost:4222", want: "nats://localhost:4222"},
		{name: "user and password", in: "nats://alice:s3cret@host:4222", want: "nats://redacted@host:4222"},
		{name: "token as user", in: "nats://tok3n@host:4222", want: "nats://redacted@host:4222"},
		{name: "password with slash and hash", in: "tls://u:p/a#ss@host:4222", want: "tls://redacted@host:4222"},
		{name: "no scheme", in: "u:pw@host:4222", want: "redacted@host:4222"},
		{
			name: "cluster list",
			in:   "nats://a:pw1@n1:4222, nats://n2:4222,nats://tok@n3:4222",
			want: "nats://redacted@n1:4222,nats://n2:4222,nats://redacted@n3:4222",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := redactURLs(tt.in); got != tt.want {
				t.Errorf("redactURLs(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// captureLogs routes the app logger to an in-memory hook for the test.
func captureLogs(t *testing.T) *logtest.Hook {
	t.Helper()
	hook := new(logtest.Hook)
	old := logger.Log().ReplaceHooks(make(logrus.LevelHooks))
	logger.Log().AddHook(hook)
	t.Cleanup(func() { logger.Log().ReplaceHooks(old) })
	return hook
}

func TestModule_URLCredentialsNotLogged(t *testing.T) {
	const password = "s3cret-pw-in-url"
	srv, err := server.NewServer(&server.Options{
		Host:      "127.0.0.1",
		Port:      server.RANDOM_PORT,
		JetStream: true,
		StoreDir:  t.TempDir(),
		Username:  "alice",
		Password:  password,
		NoLog:     true,
		NoSigs:    true,
	})
	if err != nil {
		t.Fatalf("new nats server: %v", err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server not ready")
	}
	t.Cleanup(srv.Shutdown)

	hook := captureLogs(t)
	addr := srv.Addr().(*net.TCPAddr)
	url := "nats://alice:" + password + "@127.0.0.1:" + strconv.Itoa(addr.Port)
	m := newTestModule(t, testConfig(url))
	if err := m.HealthCheck(context.Background()); err != nil {
		t.Fatalf("health check: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}

	if len(hook.AllEntries()) == 0 {
		t.Fatal("no log entries captured")
	}
	for _, e := range hook.AllEntries() {
		if strings.Contains(e.Message, password) {
			t.Errorf("password leaked into log: %s", e.Message)
		}
	}
}

func TestModule_HealthIgnoresDisconnect(t *testing.T) {
	srv := runServer(t)
	cfg := testConfig(srv.ClientURL())
	m := newTestModule(t, cfg)

	if err := m.Ping(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}

	srv.Shutdown()
	waitFor(t, 5*time.Second, func() bool { return m.Conn().Status() != natsgo.CONNECTED })

	if err := m.HealthCheck(context.Background()); err != nil {
		t.Errorf("health check failed during reconnect: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := m.Ping(ctx); err == nil {
		t.Error("expected ping error while the server is down")
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer stopCancel()
	_ = m.Stop(stopCtx) // drain fails while reconnecting; the connection is closed either way
	if err := m.HealthCheck(context.Background()); err == nil {
		t.Error("expected health check error after stop")
	}
}

// testPKI writes a CA plus server and client certificates signed by it to dir.
type testPKI struct {
	caFile, serverCert, serverKey, clientCert, clientKey string
}

func newTestPKI(t *testing.T) testPKI {
	t.Helper()
	dir := t.TempDir()

	caKey := newKey(t)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create ca: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse ca: %v", err)
	}

	issue := func(serial int64, name string, usage x509.ExtKeyUsage) (string, string) {
		key := newKey(t)
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: name},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{usage},
			IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
		if err != nil {
			t.Fatalf("create %s cert: %v", name, err)
		}
		keyDER, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			t.Fatalf("marshal %s key: %v", name, err)
		}
		return writePEM(t, dir, name+".crt", "CERTIFICATE", der), writePEM(t, dir, name+".key", "EC PRIVATE KEY", keyDER)
	}

	p := testPKI{caFile: writePEM(t, dir, "ca.pem", "CERTIFICATE", caDER)}
	p.serverCert, p.serverKey = issue(2, "server", x509.ExtKeyUsageServerAuth)
	p.clientCert, p.clientKey = issue(3, "client", x509.ExtKeyUsageClientAuth)
	return p
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return key
}

func writePEM(t *testing.T, dir, name, typ string, der []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func TestModule_MutualTLS(t *testing.T) {
	pki := newTestPKI(t)
	tlsCfg, err := server.GenTLSConfig(&server.TLSConfigOpts{
		CertFile: pki.serverCert,
		KeyFile:  pki.serverKey,
		CaFile:   pki.caFile,
		Verify:   true,
	})
	if err != nil {
		t.Fatalf("server tls config: %v", err)
	}
	tlsCfg.MinVersion = tls.VersionTLS12

	srv, err := server.NewServer(&server.Options{
		Host:      "127.0.0.1",
		Port:      server.RANDOM_PORT,
		JetStream: true,
		StoreDir:  t.TempDir(),
		TLSConfig: tlsCfg,
		TLSVerify: true,
		TLS:       true,
		NoLog:     true,
		NoSigs:    true,
	})
	if err != nil {
		t.Fatalf("new nats server: %v", err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server not ready")
	}
	t.Cleanup(srv.Shutdown)
	url := "tls://127.0.0.1:" + strconv.Itoa(srv.Addr().(*net.TCPAddr).Port)

	t.Run("without client certificate", func(t *testing.T) {
		cfg := testConfig(url)
		cfg.ConnectTimeout = "1s"
		cfg.TLS.CAFile = pki.caFile
		m := NewModule(cfg)
		if err := m.Init(context.Background()); err == nil {
			_ = m.Stop(context.Background())
			t.Fatal("expected init error without a client certificate")
		}
	})

	t.Run("with ca and client certificate", func(t *testing.T) {
		cfg := testConfig(url)
		cfg.TLS.CAFile = pki.caFile
		cfg.TLS.CertFile, cfg.TLS.KeyFile = pki.clientCert, pki.clientKey
		m := newTestModule(t, cfg)
		if err := m.Ping(context.Background()); err != nil {
			t.Fatalf("ping over mTLS: %v", err)
		}
	})
}
