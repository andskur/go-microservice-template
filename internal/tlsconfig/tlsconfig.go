// Package tlsconfig turns config.TLSConfig into certificate reloaders for
// servers and clients of any transport (gRPC today, others later).
package tlsconfig

import (
	"crypto/tls"
	"errors"
	"fmt"
	"time"

	"microservice-template/config"
	"microservice-template/pkg/tlsreload"
)

// Enabled reports whether cfg turns TLS on.
func Enabled(cfg *config.TLSConfig) bool {
	return cfg != nil && cfg.Enabled
}

// NewServerReloader validates server TLS settings and loads the files.
// cert_file and key_file are required; ca_file is required when
// require_client_cert is set; server_name (client-only) is rejected.
func NewServerReloader(cfg *config.TLSConfig) (*tlsreload.Reloader, error) {
	if cfg.CertFile == "" || cfg.KeyFile == "" {
		return nil, errors.New("tls: cert_file and key_file are required for a server")
	}
	if cfg.ServerName != "" {
		return nil, errors.New("tls: server_name is a client setting and must not be set for a server")
	}
	if cfg.RequireClientCert && cfg.CAFile == "" {
		return nil, errors.New("tls: ca_file is required when require_client_cert is true")
	}
	return newReloader(cfg)
}

// NewClientReloader validates client TLS settings and loads the files.
// cert_file/key_file (client certificate for mTLS) are optional but must be
// set together; without ca_file the system roots verify the server.
// require_client_cert (server-only) is rejected.
func NewClientReloader(cfg *config.TLSConfig) (*tlsreload.Reloader, error) {
	if cfg.RequireClientCert {
		return nil, errors.New("tls: require_client_cert is a server setting and must not be set for a client")
	}
	return newReloader(cfg)
}

// ClientAuth maps server settings to the TLS client auth policy: require and
// verify with require_client_cert, verify if given when only a CA is set,
// otherwise no client certificates.
func ClientAuth(cfg *config.TLSConfig) tls.ClientAuthType {
	switch {
	case cfg.RequireClientCert:
		return tls.RequireAndVerifyClientCert
	case cfg.CAFile != "":
		return tls.VerifyClientCertIfGiven
	default:
		return tls.NoClientCert
	}
}

func newReloader(cfg *config.TLSConfig) (*tlsreload.Reloader, error) {
	interval := time.Duration(0)
	if cfg.ReloadInterval != "" {
		var err error
		if interval, err = time.ParseDuration(cfg.ReloadInterval); err != nil {
			return nil, fmt.Errorf("tls: parse reload_interval: %w", err)
		}
	}

	r, err := tlsreload.New(tlsreload.Files{
		CertFile: cfg.CertFile,
		KeyFile:  cfg.KeyFile,
		CAFile:   cfg.CAFile,
	}, interval)
	if err != nil {
		return nil, fmt.Errorf("tls: %w", err)
	}
	return r, nil
}
