// Package tlsreload builds TLS configurations whose certificate, key and CA
// bundle are re-read from disk when the files change, so short-lived
// certificates (e.g. issued by cert-manager and mounted as a Kubernetes
// secret) are picked up by new handshakes without a restart.
//
// Files are re-read at most once per interval, on handshake. Content is
// compared rather than modification times, so symlink swaps (as done by the
// kubelet for mounted secrets) and copies that keep the mtime are detected.
// A failed reload (e.g. a half-written key pair) keeps the previous material
// and is retried on the next check.
package tlsreload

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"microservice-template/pkg/logger"
)

// MinVersion is the minimum TLS version of every config built here.
// TLS 1.3 is negotiated whenever both peers support it.
const MinVersion = tls.VersionTLS12

// Files holds the PEM file paths. CertFile and KeyFile must be set together;
// CAFile is optional.
type Files struct {
	CertFile string // certificate chain (e.g. tls.crt)
	KeyFile  string // private key (e.g. tls.key)
	CAFile   string // CA bundle used to verify the peer (e.g. ca.crt)
}

// Reloader holds the current TLS material and reloads it when files change.
// It is safe for concurrent use.
type Reloader struct {
	lastCheck time.Time
	cert      *tls.Certificate
	pool      *x509.CertPool
	files     Files
	certPEM   []byte
	keyPEM    []byte
	caPEM     []byte
	interval  time.Duration
	mu        sync.Mutex
}

// New loads the files once and returns a Reloader that re-checks them at
// most every interval (0 = on every handshake). It fails if a configured
// file is missing or invalid.
func New(files Files, interval time.Duration) (*Reloader, error) {
	if (files.CertFile == "") != (files.KeyFile == "") {
		return nil, errors.New("cert file and key file must be set together")
	}
	if interval < 0 {
		return nil, fmt.Errorf("reload interval must not be negative, got %s", interval)
	}

	r := &Reloader{files: files, interval: interval}
	if err := r.reload(); err != nil {
		return nil, err
	}
	r.lastCheck = time.Now()

	return r, nil
}

// HasCertificate reports whether a certificate/key pair is configured.
func (r *Reloader) HasCertificate() bool {
	return r.files.CertFile != ""
}

// Certificate returns the current certificate (nil when none is configured).
func (r *Reloader) Certificate() *tls.Certificate {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.maybeReload()
	return r.cert
}

// CAPool returns the current CA pool (nil when no CA file is configured).
func (r *Reloader) CAPool() *x509.CertPool {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.maybeReload()
	return r.pool
}

// ServerConfig returns a server config that resolves the certificate and
// client CA pool per handshake (via GetConfigForClient). nextProtos sets ALPN
// protocols (e.g. "h2" for gRPC, "h2", "http/1.1" for HTTPS).
func (r *Reloader) ServerConfig(clientAuth tls.ClientAuthType, nextProtos ...string) *tls.Config {
	build := func() *tls.Config {
		r.mu.Lock()
		defer r.mu.Unlock()

		r.maybeReload()
		cfg := &tls.Config{
			MinVersion: MinVersion,
			ClientAuth: clientAuth,
			ClientCAs:  r.pool,
			NextProtos: nextProtos,
		}
		if r.cert != nil {
			cfg.Certificates = []tls.Certificate{*r.cert}
		}
		return cfg
	}

	return &tls.Config{
		MinVersion: MinVersion,
		ClientAuth: clientAuth,
		NextProtos: nextProtos,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			return build(), nil
		},
	}
}

// ClientConfig returns a client config with the current CA pool as RootCAs
// (system roots when no CA file is configured) and the current client
// certificate resolved per handshake (GetClientCertificate). RootCAs is a
// snapshot: call ClientConfig per connection to pick up a rotated CA bundle.
func (r *Reloader) ClientConfig(serverName string) *tls.Config {
	cfg := &tls.Config{
		MinVersion: MinVersion,
		ServerName: serverName,
		RootCAs:    r.CAPool(),
	}

	if r.HasCertificate() {
		cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return r.Certificate(), nil
		}
	}

	return cfg
}

// maybeReload re-reads the files once the interval has elapsed. Errors are
// logged and the previous material kept. Callers must hold r.mu.
func (r *Reloader) maybeReload() {
	now := time.Now()
	if now.Sub(r.lastCheck) < r.interval {
		return
	}
	r.lastCheck = now

	if err := r.reload(); err != nil {
		logger.Log().Warnf("tls reload failed, keeping previous certificates: %v", err)
	}
}

// reload reads the files and swaps in material whose content changed.
// Callers must hold r.mu (or own r exclusively).
// The key pair and the CA bundle are reloaded independently, so a broken pair
// does not delay a CA rollover (and the other way around).
func (r *Reloader) reload() error {
	var errs []error

	if r.files.CertFile != "" {
		if err := r.reloadKeyPair(); err != nil {
			errs = append(errs, err)
		}
	}

	if r.files.CAFile != "" {
		if err := r.reloadCA(); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func (r *Reloader) reloadKeyPair() error {
	certPEM, err := os.ReadFile(r.files.CertFile)
	if err != nil {
		return fmt.Errorf("read cert file: %w", err)
	}
	keyPEM, err := os.ReadFile(r.files.KeyFile)
	if err != nil {
		return fmt.Errorf("read key file: %w", err)
	}

	if bytes.Equal(certPEM, r.certPEM) && bytes.Equal(keyPEM, r.keyPEM) {
		return nil
	}

	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return fmt.Errorf("load key pair %s / %s: %w", r.files.CertFile, r.files.KeyFile, err)
	}

	if r.cert != nil {
		logger.Log().Infof("tls certificate reloaded from %s", r.files.CertFile)
	}
	r.cert, r.certPEM, r.keyPEM = &cert, certPEM, keyPEM
	return nil
}

func (r *Reloader) reloadCA() error {
	caPEM, err := os.ReadFile(r.files.CAFile)
	if err != nil {
		return fmt.Errorf("read CA file: %w", err)
	}

	if bytes.Equal(caPEM, r.caPEM) {
		return nil
	}

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return fmt.Errorf("no certificates found in CA file %s", r.files.CAFile)
	}

	if r.pool != nil {
		logger.Log().Infof("tls CA bundle reloaded from %s", r.files.CAFile)
	}
	r.pool, r.caPEM = pool, caPEM
	return nil
}
