package grpcclient

import (
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"

	"microservice-template/config"
	"microservice-template/internal/auth"
)

// Dial creates a client connection to cfg.Address with the options built by
// DialOptions, followed by any extra options (e.g. service-specific
// interceptors). It is the single place where outgoing gRPC connections are
// configured; use it for every peer (named clients, the auth service, ...).
//
// Dial does no I/O: the connection is established lazily on the first RPC
// (or on conn.Connect()).
func Dial(cfg *config.GRPCClientConfig, extra ...grpc.DialOption) (*grpc.ClientConn, error) {
	opts, err := DialOptions(cfg)
	if err != nil {
		return nil, err
	}

	conn, err := grpc.NewClient(cfg.Address, append(opts, extra...)...)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", cfg.Address, err)
	}

	return conn, nil
}

// DialOptions validates cfg and returns the standard dial options:
// transport credentials (TLS per cfg.TLS with certificate reload, plaintext
// by default), keep-alive, a unary interceptor that applies cfg.Timeout to
// calls whose context has no deadline yet, and unary + stream interceptors that
// forward the authenticated principal of the call context (auth.FromContext)
// as outgoing metadata (x-auth-user-id, x-auth-claims-bin).
func DialOptions(cfg *config.GRPCClientConfig) ([]grpc.DialOption, error) {
	if cfg == nil {
		return nil, errors.New("grpc client config is nil")
	}
	if cfg.Address == "" {
		return nil, errors.New("address is required")
	}

	timeout, err := parseTimeout(cfg.Timeout)
	if err != nil {
		return nil, err
	}

	creds, err := transportCredentials(cfg.TLS)
	if err != nil {
		return nil, err
	}

	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithChainUnaryInterceptor(defaultTimeoutInterceptor(timeout), auth.UnaryClientInterceptor()),
		grpc.WithChainStreamInterceptor(auth.StreamClientInterceptor()),
	}

	if cfg.KeepAlive != nil {
		kacp, err := keepAliveParams(cfg.KeepAlive)
		if err != nil {
			return nil, err
		}
		opts = append(opts, grpc.WithKeepaliveParams(kacp))
	}

	return opts, nil
}

// parseTimeout parses a positive request timeout.
func parseTimeout(value string) (time.Duration, error) {
	timeout, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("parse timeout: %w", err)
	}
	if timeout <= 0 {
		return 0, fmt.Errorf("timeout must be positive, got %q", value)
	}
	return timeout, nil
}

// keepAliveParams converts keep-alive config into gRPC client parameters.
func keepAliveParams(cfg *config.KeepAliveConfig) (keepalive.ClientParameters, error) {
	kaTime, err := time.ParseDuration(cfg.Time)
	if err != nil {
		return keepalive.ClientParameters{}, fmt.Errorf("parse keep-alive time: %w", err)
	}

	kaTimeout, err := time.ParseDuration(cfg.Timeout)
	if err != nil {
		return keepalive.ClientParameters{}, fmt.Errorf("parse keep-alive timeout: %w", err)
	}

	return keepalive.ClientParameters{
		Time:                kaTime,
		Timeout:             kaTimeout,
		PermitWithoutStream: cfg.PermitWithoutStream,
	}, nil
}

// defaultTimeoutInterceptor bounds unary calls without a deadline by timeout.
// Calls that already carry a deadline are left untouched.
func defaultTimeoutInterceptor(timeout time.Duration) grpc.UnaryClientInterceptor {
	return func(
		ctx context.Context,
		method string,
		req, reply any,
		cc *grpc.ClientConn,
		invoker grpc.UnaryInvoker,
		opts ...grpc.CallOption,
	) error {
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}
