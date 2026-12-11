package grpcclient

import (
	"testing"

	"microservice-template/config"
	"microservice-template/pkg/tlsreload/tlstest"
)

func TestTransportCredentials(t *testing.T) {
	ca := tlstest.NewCA(t, "ca")
	files := tlstest.WriteFiles(t, t.TempDir(), ca.Issue(t, "client"), ca.PEM)

	tests := []struct {
		tls          *config.TLSConfig
		name         string
		wantProtocol string
		wantErr      bool
	}{
		{name: "nil is plaintext", tls: nil, wantProtocol: "insecure"},
		{name: "disabled is plaintext", tls: &config.TLSConfig{CAFile: "/missing"}, wantProtocol: "insecure"},
		{name: "system roots", tls: &config.TLSConfig{Enabled: true}, wantProtocol: "tls"},
		{name: "custom CA", tls: &config.TLSConfig{Enabled: true, CAFile: files.CA}, wantProtocol: "tls"},
		{name: "mTLS", tls: &config.TLSConfig{
			Enabled: true, CertFile: files.Cert, KeyFile: files.Key, CAFile: files.CA, ServerName: "svc",
		}, wantProtocol: "tls"},
		{name: "cert without key", tls: &config.TLSConfig{Enabled: true, CertFile: files.Cert}, wantErr: true},
		{name: "missing CA", tls: &config.TLSConfig{Enabled: true, CAFile: "/missing/ca.crt"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			creds, err := transportCredentials(tt.tls)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if got := creds.Info().SecurityProtocol; got != tt.wantProtocol {
				t.Fatalf("protocol = %q, want %q", got, tt.wantProtocol)
			}
			if tt.tls != nil && tt.tls.ServerName != "" && creds.Info().ServerName != tt.tls.ServerName { //nolint:staticcheck // ServerName is the documented authority override.
				t.Fatalf("server name = %q, want %q", creds.Info().ServerName, tt.tls.ServerName) //nolint:staticcheck // see above.
			}
		})
	}
}
