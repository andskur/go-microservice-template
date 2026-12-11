package grpcclient

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	proto "microservice-template/api/proto/userservice"
	"microservice-template/config"
)

// fakeUserService answers GetUserByEmail for one known address, and blocks on
// "slow@example.com" until the call's deadline expires.
type fakeUserService struct {
	proto.UnimplementedUserServiceServer
	uuid uuid.UUID
}

func (f *fakeUserService) GetUserByEmail(ctx context.Context, req *proto.EmailRequest) (*proto.User, error) {
	switch req.GetEmail() {
	case "known@example.com":
		return &proto.User{Uuid: f.uuid.Bytes(), Email: req.GetEmail(), Status: proto.UserStatus_USER_STATUS_ACTIVE}, nil
	case "slow@example.com":
		<-ctx.Done()
		return nil, status.FromContextError(ctx.Err()).Err()
	default:
		return nil, status.Error(codes.NotFound, "no such user")
	}
}

func TestUserClient_ThroughNamedClient(t *testing.T) {
	lis, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	fake := &fakeUserService{uuid: uuid.Must(uuid.NewV4())}
	srv := grpc.NewServer()
	proto.RegisterUserServiceServer(srv, fake)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	cfg := testConfig(lis.Addr().String())
	cfg.Timeout = "200ms" // the named client's default timeout
	clients := NewClients(map[string]*config.GRPCClientConfig{UsersClientName: cfg})
	ctx := context.Background()
	mod, _ := clients.Module(UsersClientName)
	if err := mod.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Stop(ctx) })

	users, err := Client(clients, UsersClientName, NewUserClient)
	if err != nil {
		t.Fatalf("Client: %v", err)
	}

	user, err := users.GetUserByEmail(ctx, "known@example.com")
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}
	if user.UUID != fake.uuid {
		t.Fatalf("uuid mismatch: got %v, want %v", user.UUID, fake.uuid)
	}

	if _, err := users.GetUserByEmail(ctx, "nobody@example.com"); err == nil ||
		!strings.Contains(err.Error(), "user not found") {
		t.Fatalf("expected mapped not-found error, got %v", err)
	}

	// No deadline on ctx: the client's 200ms timeout ends the call.
	start := time.Now()
	if _, err := users.GetUserByEmail(ctx, "slow@example.com"); err == nil ||
		!strings.Contains(err.Error(), "request timeout") {
		t.Fatalf("expected timeout error, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("call took %v; client timeout was not applied", elapsed)
	}
}
