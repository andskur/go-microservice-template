package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// Metadata keys used to pass the principal to downstream gRPC services.
// Every key starts with MetadataPrefix; HTTP requests have inbound headers with
// this prefix removed (see middlewares.StripAuthHeaders) so clients cannot
// spoof them, and the gRPC server only trusts them when configured to
// (grpc.trust_auth_metadata).
const (
	// MetadataPrefix is the common prefix of all principal metadata keys / HTTP headers.
	MetadataPrefix = "x-auth-"
	// MetadataUserID carries Principal.UserID (plain ASCII).
	MetadataUserID = "x-auth-user-id"
	// MetadataClaims carries email, roles, claims and expiry as JSON
	// (binary header, base64 on the wire, so any UTF-8 is safe).
	MetadataClaims = "x-auth-claims-bin"
)

// claimsPayload is the JSON encoding of MetadataClaims.
type claimsPayload struct {
	Claims    map[string]string `json:"claims,omitempty"`
	Email     string            `json:"email,omitempty"`
	Roles     []string          `json:"roles,omitempty"`
	ExpiresAt int64             `json:"expires_at,omitempty"` // Unix seconds
}

// ToMetadata encodes p as metadata pairs (MetadataUserID, MetadataClaims).
func ToMetadata(p *Principal) (metadata.MD, error) {
	payload := claimsPayload{Email: p.Email, Roles: p.Roles, Claims: p.Claims}
	if !p.ExpiresAt.IsZero() {
		payload.ExpiresAt = p.ExpiresAt.Unix()
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode principal claims: %w", err)
	}

	return metadata.Pairs(MetadataUserID, p.UserID, MetadataClaims, string(raw)), nil
}

// FromMetadata decodes a principal written by ToMetadata. It returns nil
// (and no error) when md carries no user id. Only call it for metadata from
// a trusted caller.
func FromMetadata(md metadata.MD) (*Principal, error) {
	ids := md.Get(MetadataUserID)
	if len(ids) == 0 || ids[0] == "" {
		return nil, nil
	}

	p := &Principal{UserID: ids[0]}

	if raw := md.Get(MetadataClaims); len(raw) > 0 && raw[0] != "" {
		var payload claimsPayload
		if err := json.Unmarshal([]byte(raw[0]), &payload); err != nil {
			return nil, fmt.Errorf("decode %s: %w", MetadataClaims, err)
		}
		p.Email, p.Roles, p.Claims = payload.Email, payload.Roles, payload.Claims
		if payload.ExpiresAt > 0 {
			p.ExpiresAt = time.Unix(payload.ExpiresAt, 0)
		}
	}

	return p, nil
}

// StripMetadata returns a copy of md without principal keys (MetadataPrefix).
func StripMetadata(md metadata.MD) metadata.MD {
	out := md.Copy()
	for key := range out {
		if strings.HasPrefix(key, MetadataPrefix) {
			delete(out, key)
		}
	}
	return out
}

// OutgoingContext returns ctx with the principal of ctx (if any) set as
// outgoing gRPC metadata, replacing any principal keys already present.
func OutgoingContext(ctx context.Context) (context.Context, error) {
	p := FromContext(ctx)
	if p == nil {
		return ctx, nil
	}

	pmd, err := ToMetadata(p)
	if err != nil {
		return nil, err
	}

	md, _ := metadata.FromOutgoingContext(ctx)
	return metadata.NewOutgoingContext(ctx, metadata.Join(StripMetadata(md), pmd)), nil
}

// UnaryClientInterceptor attaches the principal of the call context to
// outgoing metadata. Installed on every connection built by grpcclient.Dial.
func UnaryClientInterceptor() grpc.UnaryClientInterceptor {
	return func(
		ctx context.Context,
		method string,
		req, reply any,
		cc *grpc.ClientConn,
		invoker grpc.UnaryInvoker,
		opts ...grpc.CallOption,
	) error {
		ctx, err := OutgoingContext(ctx)
		if err != nil {
			return err
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}

// StreamClientInterceptor is the streaming counterpart of UnaryClientInterceptor.
func StreamClientInterceptor() grpc.StreamClientInterceptor {
	return func(
		ctx context.Context,
		desc *grpc.StreamDesc,
		cc *grpc.ClientConn,
		method string,
		streamer grpc.Streamer,
		opts ...grpc.CallOption,
	) (grpc.ClientStream, error) {
		ctx, err := OutgoingContext(ctx)
		if err != nil {
			return nil, err
		}
		return streamer(ctx, desc, cc, method, opts...)
	}
}
