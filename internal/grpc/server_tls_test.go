package grpc

import (
	"context"
	"math/big"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/peer"

	"microservice-template/config"
	"microservice-template/internal/grpcclient"
	"microservice-template/pkg/tlsreload/tlstest"
)

type tlsFixture struct {
	ca     *tlstest.CA
	server tlstest.Files
	client tlstest.Files
	addr   string
}

// startTLSServer starts a gRPC server with mTLS (client certs required,
// files checked on every handshake) on 127.0.0.1:0.
func startTLSServer(t *testing.T) *tlsFixture {
	t.Helper()

	ca := tlstest.NewCA(t, "test-ca")
	f := &tlsFixture{
		ca:     ca,
		server: tlstest.WriteFiles(t, t.TempDir(), ca.Issue(t, "server"), ca.PEM),
		client: tlstest.WriteFiles(t, t.TempDir(), ca.Issue(t, "client"), ca.PEM),
	}

	srv, err := NewServer(&config.GRPCConfig{
		Host:           "127.0.0.1",
		Port:           0,
		Timeout:        "5s",
		MaxSendMsgSize: 1 << 20,
		MaxRecvMsgSize: 1 << 20,
		TLS: &config.TLSConfig{
			Enabled:           true,
			CertFile:          f.server.Cert,
			KeyFile:           f.server.Key,
			CAFile:            f.server.CA,
			RequireClientCert: true,
			ReloadInterval:    "0s",
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.RegisterHealthService(); err != nil {
		t.Fatalf("RegisterHealthService: %v", err)
	}
	f.addr = srv.listener.Addr().String()

	go func() { _ = srv.Serve() }()
	t.Cleanup(srv.Server().Stop)

	return f
}

func (f *tlsFixture) clientConfig(tlsCfg *config.TLSConfig) *config.GRPCClientConfig {
	return &config.GRPCClientConfig{Address: f.addr, Timeout: "5s", Enabled: true, TLS: tlsCfg}
}

func (f *tlsFixture) mTLSClient() *config.TLSConfig {
	return &config.TLSConfig{
		Enabled:    true,
		CertFile:   f.client.Cert,
		KeyFile:    f.client.Key,
		CAFile:     f.client.CA,
		ServerName: "localhost",
	}
}

// checkHealth connects a named client module with cfg and calls the health
// service, returning the serial of the server certificate.
func checkHealth(t *testing.T, cfg *config.GRPCClientConfig) (*big.Int, error) {
	t.Helper()

	mod := grpcclient.NewModule("peer", cfg)
	if err := mod.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = mod.Stop(context.Background()) }()

	conn, err := mod.Conn()
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var p peer.Peer
	_, err = grpc_health_v1.NewHealthClient(conn).Check(ctx, &grpc_health_v1.HealthCheckRequest{}, grpc.Peer(&p))
	if err != nil {
		return nil, err
	}

	info, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok {
		t.Fatalf("expected TLS auth info, got %T", p.AuthInfo)
	}
	return info.State.PeerCertificates[0].SerialNumber, nil
}

func TestTLS_MutualHandshake(t *testing.T) {
	f := startTLSServer(t)

	if _, err := checkHealth(t, f.clientConfig(f.mTLSClient())); err != nil {
		t.Fatalf("mTLS health check failed: %v", err)
	}
}

func TestTLS_Rejections(t *testing.T) {
	f := startTLSServer(t)

	noClientCert := f.mTLSClient()
	noClientCert.CertFile, noClientCert.KeyFile = "", ""

	other := tlstest.NewCA(t, "other-ca")
	untrusted := tlstest.WriteFiles(t, t.TempDir(), other.Issue(t, "intruder"), f.ca.PEM)
	untrustedClient := f.mTLSClient()
	untrustedClient.CertFile, untrustedClient.KeyFile = untrusted.Cert, untrusted.Key

	tests := []struct {
		tls  *config.TLSConfig
		name string
	}{
		{name: "plaintext client", tls: nil},
		{name: "no client certificate", tls: noClientCert},
		{name: "client certificate from untrusted CA", tls: untrustedClient},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := checkHealth(t, f.clientConfig(tt.tls)); err == nil {
				t.Fatal("expected the call to be rejected")
			}
		})
	}
}

func TestTLS_ReloadsRotatedServerCertificate(t *testing.T) {
	f := startTLSServer(t)
	client := f.clientConfig(f.mTLSClient())

	before, err := checkHealth(t, client)
	if err != nil {
		t.Fatalf("health check: %v", err)
	}

	rotated := f.ca.Issue(t, "server")
	tlstest.WriteFiles(t, filepath.Dir(f.server.Cert), rotated, f.ca.PEM)

	after, err := checkHealth(t, client)
	if err != nil {
		t.Fatalf("health check after rotation: %v", err)
	}
	if after.Cmp(before) == 0 || after.Cmp(rotated.Serial) != 0 {
		t.Fatalf("new connection did not see rotated certificate: before %v, after %v, want %v",
			before, after, rotated.Serial)
	}
}

func TestNewServer_TLSValidation(t *testing.T) {
	ca := tlstest.NewCA(t, "ca")
	files := tlstest.WriteFiles(t, t.TempDir(), ca.Issue(t, "server"), ca.PEM)

	tests := []struct {
		tls     *config.TLSConfig
		name    string
		wantErr bool
	}{
		{name: "nil is plaintext", tls: nil},
		{name: "disabled ignores files", tls: &config.TLSConfig{CertFile: "/missing"}},
		{name: "server TLS without client auth", tls: &config.TLSConfig{
			Enabled: true, CertFile: files.Cert, KeyFile: files.Key,
		}},
		{name: "enabled without files", tls: &config.TLSConfig{Enabled: true}, wantErr: true},
		{name: "require client cert without CA", tls: &config.TLSConfig{
			Enabled: true, CertFile: files.Cert, KeyFile: files.Key, RequireClientCert: true,
		}, wantErr: true},
		{name: "missing cert file", tls: &config.TLSConfig{
			Enabled: true, CertFile: "/missing/tls.crt", KeyFile: files.Key,
		}, wantErr: true},
		{name: "bad reload interval", tls: &config.TLSConfig{
			Enabled: true, CertFile: files.Cert, KeyFile: files.Key, ReloadInterval: "often",
		}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, err := NewServer(&config.GRPCConfig{Host: "127.0.0.1", Port: 0, Timeout: "1s", TLS: tt.tls})
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if srv != nil {
				_ = srv.listener.Close()
			}
		})
	}
}
