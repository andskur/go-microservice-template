package grpc

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"

	"microservice-template/internal/auth"
)

func TestAuthMetadataPolicy(t *testing.T) {
	principalMD, err := auth.ToMetadata(&auth.Principal{UserID: "u1", Email: "u1@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	md := metadata.Join(principalMD, metadata.Pairs("x-request-id", "r1"))

	verified := credentials.TLSInfo{State: tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{}}}}
	unverified := credentials.TLSInfo{}

	tests := []struct {
		authInfo      credentials.AuthInfo
		name          string
		policy        authMetadataPolicy
		wantPrincipal bool
	}{
		{name: "default: untrusted", policy: authMetadataPolicy{}},
		{name: "trusted, plaintext", policy: authMetadataPolicy{trust: true}, wantPrincipal: true},
		{name: "trusted, tls without client cert", policy: authMetadataPolicy{trust: true, tlsEnabled: true},
			authInfo: unverified},
		{name: "trusted, tls without peer info", policy: authMetadataPolicy{trust: true, tlsEnabled: true}},
		{name: "trusted, mtls verified client", policy: authMetadataPolicy{trust: true, tlsEnabled: true},
			authInfo: verified, wantPrincipal: true},
		{name: "not trusted, mtls verified client", policy: authMetadataPolicy{tlsEnabled: true},
			authInfo: verified},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := metadata.NewIncomingContext(context.Background(), md)
			if tc.authInfo != nil {
				ctx = peer.NewContext(ctx, &peer.Peer{AuthInfo: tc.authInfo})
			}

			check := func(ctx context.Context) { assertPolicyContext(ctx, t, tc.wantPrincipal) }

			// Unary
			_, err := tc.policy.unaryInterceptor()(ctx, nil, &grpc.UnaryServerInfo{},
				func(ctx context.Context, _ any) (any, error) {
					check(ctx)
					return nil, nil
				})
			if err != nil {
				t.Fatal(err)
			}

			// Stream
			err = tc.policy.streamInterceptor()(nil, &fakeServerStream{ctx: ctx}, &grpc.StreamServerInfo{},
				func(_ any, ss grpc.ServerStream) error {
					check(ss.Context())
					return nil
				})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// assertPolicyContext checks the handler context produced by the policy.
func assertPolicyContext(ctx context.Context, t *testing.T, wantPrincipal bool) {
	t.Helper()

	p := auth.FromContext(ctx)
	in, _ := metadata.FromIncomingContext(ctx)
	if len(in.Get("x-request-id")) != 1 {
		t.Error("unrelated metadata must be kept")
	}
	if wantPrincipal {
		if p == nil || p.UserID != "u1" || p.Email != "u1@example.com" {
			t.Fatalf("principal = %+v, want u1", p)
		}
		return
	}
	if p != nil {
		t.Fatalf("untrusted caller produced principal %+v", p)
	}
	if len(in.Get(auth.MetadataUserID)) != 0 || len(in.Get(auth.MetadataClaims)) != 0 {
		t.Fatalf("untrusted auth metadata not stripped: %v", in)
	}
}

func TestAuthMetadataPolicy_InvalidClaims(t *testing.T) {
	md := metadata.Pairs(auth.MetadataUserID, "u1", auth.MetadataClaims, "not-json")
	ctx := metadata.NewIncomingContext(context.Background(), md)

	_, err := authMetadataPolicy{trust: true}.unaryInterceptor()(ctx, nil, &grpc.UnaryServerInfo{},
		func(context.Context, any) (any, error) { return nil, nil })
	if err == nil {
		t.Fatal("expected error for malformed claims from a trusted caller")
	}
}

type fakeServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (f *fakeServerStream) Context() context.Context { return f.ctx }
