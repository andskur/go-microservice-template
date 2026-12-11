package grpcclient

import (
	"context"
	"crypto/tls"
	"errors"
	"net"

	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"microservice-template/config"
	"microservice-template/internal/tlsconfig"
	"microservice-template/pkg/tlsreload"
)

// transportCredentials returns TLS credentials for cfg, or insecure
// (plaintext) credentials when TLS is not enabled.
func transportCredentials(cfg *config.TLSConfig) (credentials.TransportCredentials, error) {
	if !tlsconfig.Enabled(cfg) {
		return insecure.NewCredentials(), nil
	}

	reloader, err := tlsconfig.NewClientReloader(cfg)
	if err != nil {
		return nil, err
	}
	return &reloadingCredentials{reloader: reloader, serverName: cfg.ServerName}, nil
}

// reloadingCredentials builds a fresh TLS config per handshake, so new
// connections (including reconnects) use the current client certificate
// and CA bundle.
type reloadingCredentials struct {
	reloader   *tlsreload.Reloader
	serverName string
}

func (c *reloadingCredentials) current() credentials.TransportCredentials {
	return credentials.NewTLS(c.reloader.ClientConfig(c.serverName))
}

// ClientHandshake performs the TLS handshake with the current material.
func (c *reloadingCredentials) ClientHandshake(
	ctx context.Context, authority string, raw net.Conn,
) (net.Conn, credentials.AuthInfo, error) {
	return c.current().ClientHandshake(ctx, authority, raw)
}

// ServerHandshake is not supported: these credentials are client-only.
func (c *reloadingCredentials) ServerHandshake(net.Conn) (net.Conn, credentials.AuthInfo, error) {
	return nil, nil, errors.New("grpcclient: client-only credentials")
}

// Info returns the protocol info (security protocol "tls", server name override).
func (c *reloadingCredentials) Info() credentials.ProtocolInfo {
	return credentials.NewTLS(&tls.Config{ServerName: c.serverName, MinVersion: tlsreload.MinVersion}).Info()
}

// Clone returns a copy sharing the reloader.
func (c *reloadingCredentials) Clone() credentials.TransportCredentials {
	clone := *c
	return &clone
}

// OverrideServerName overrides the expected server name.
func (c *reloadingCredentials) OverrideServerName(name string) error {
	c.serverName = name
	return nil
}
