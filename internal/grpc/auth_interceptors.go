package grpc

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"microservice-template/internal/auth"
	"microservice-template/pkg/logger"
)

// authMetadataPolicy decides what to do with principal metadata (x-auth-*)
// sent by callers. Trust model: the metadata is only meaningful when it was
// set by a trusted gateway (this template's HTTP/WebSocket edge, after
// validating the token with the auth service). Arbitrary callers could forge
// it, so by default it is stripped before handlers run.
type authMetadataPolicy struct {
	trust      bool // grpc.trust_auth_metadata
	tlsEnabled bool // grpc.tls.enabled: then the peer must present a verified client certificate
}

// principalContext returns ctx with the caller principal (trusted metadata)
// or with principal metadata removed (untrusted caller).
func (p authMetadataPolicy) principalContext(ctx context.Context) (context.Context, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ctx, nil
	}

	if p.trust && p.trustedPeer(ctx) {
		principal, err := auth.FromMetadata(md)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid auth metadata: %v", err)
		}
		if principal != nil {
			ctx = auth.WithPrincipal(ctx, principal)
		}
		return ctx, nil
	}

	stripped := auth.StripMetadata(md)
	if len(stripped) != len(md) {
		logger.Log().Debug("grpc: ignoring auth metadata from untrusted caller")
		ctx = metadata.NewIncomingContext(ctx, stripped)
	}
	return ctx, nil
}

// trustedPeer reports whether the caller may set principal metadata: any
// caller when TLS is off (trust is then a deployment decision, e.g. a private
// network reachable only by the gateway), otherwise only callers with a
// verified client certificate (mTLS).
func (p authMetadataPolicy) trustedPeer(ctx context.Context) bool {
	if !p.tlsEnabled {
		return true
	}

	pr, ok := peer.FromContext(ctx)
	if !ok {
		return false
	}
	info, ok := pr.AuthInfo.(credentials.TLSInfo)
	return ok && len(info.State.VerifiedChains) > 0
}

// unaryInterceptor applies the policy to unary calls.
func (p authMetadataPolicy) unaryInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		ctx, err := p.principalContext(ctx)
		if err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}
}

// streamInterceptor applies the policy to streaming calls.
func (p authMetadataPolicy) streamInterceptor() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		ctx, err := p.principalContext(ss.Context())
		if err != nil {
			return err
		}
		return handler(srv, &contextStream{ServerStream: ss, ctx: ctx})
	}
}

// contextStream overrides the context of a server stream.
type contextStream struct {
	grpc.ServerStream
	ctx context.Context
}

// Context returns the overridden context.
func (s *contextStream) Context() context.Context {
	return s.ctx
}
