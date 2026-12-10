package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"microservice-template/config"
	"microservice-template/internal/auth"
)

const testTimeout = 5 * time.Second

// startTestServer runs a WebSocket server (hub + handler) on httptest.
func startTestServer(t *testing.T, cfg *config.WebSocketConfig, v auth.Validator) (*Server, string) {
	t.Helper()

	srv, err := NewServer(cfg, nil, v)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	go srv.hub.Run()

	ts := httptest.NewServer(srv.server.Handler)
	t.Cleanup(func() {
		srv.hub.Stop()
		ts.Close()
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		defer cancel()
		if err := srv.handlers.waitStreams(ctx); err != nil {
			t.Errorf("stream handlers still running: %v", err)
		}
	})

	return srv, "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
}

// wsClient reads server messages, splitting frames that batch several
// newline-separated messages (see Client.WritePump).
type wsClient struct {
	t       *testing.T
	conn    *websocket.Conn
	pending []*OutgoingMessage
}

func dialClient(t *testing.T, url string, header http.Header) *wsClient {
	t.Helper()
	conn, resp, err := websocket.DefaultDialer.Dial(url, header)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	c := &wsClient{t: t, conn: conn}
	if msg := c.next(); msg.Type != MsgTypeConnected {
		t.Fatalf("first message = %q, want connected", msg.Type)
	}
	return c
}

func (c *wsClient) send(msg map[string]any) {
	c.t.Helper()
	if err := c.conn.WriteJSON(msg); err != nil {
		c.t.Fatalf("write: %v", err)
	}
}

func (c *wsClient) next() *OutgoingMessage {
	c.t.Helper()
	for len(c.pending) == 0 {
		_ = c.conn.SetReadDeadline(time.Now().Add(testTimeout))
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			c.t.Fatalf("read: %v", err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			var msg OutgoingMessage
			if err := json.Unmarshal([]byte(line), &msg); err != nil {
				c.t.Fatalf("decode %q: %v", line, err)
			}
			c.pending = append(c.pending, &msg)
		}
	}
	msg := c.pending[0]
	c.pending = c.pending[1:]
	return msg
}

// expect reads the next message and checks type, request id and error.
func (c *wsClient) expect(msgType, requestID, errMsg string) *OutgoingMessage {
	c.t.Helper()
	msg := c.next()
	if msg.Type != msgType || msg.RequestID != requestID || msg.Error != errMsg {
		c.t.Fatalf("got {type:%q request_id:%q error:%q data:%v}, want {%q %q %q}",
			msg.Type, msg.RequestID, msg.Error, msg.Data, msgType, requestID, errMsg)
	}
	return msg
}

func streamConfig() *config.WebSocketConfig {
	cfg := testConfig(0)
	cfg.WriteWait = "1s"
	cfg.Limits.MaxRequestsPerClient = 2
	return cfg
}

// blockingHandler blocks until its context is done and reports that on done.
func blockingHandler(started chan<- string, done chan<- string) StreamHandler {
	return func(ctx context.Context, req *StreamRequest, _ SendFunc) error {
		started <- req.ID
		<-ctx.Done()
		done <- req.ID
		return ctx.Err()
	}
}

func waitFor(t *testing.T, ch <-chan string, want string) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	case <-time.After(testTimeout):
		t.Fatalf("timed out waiting for %q", want)
	}
}

func TestStream_ChunksAndDone(t *testing.T) {
	srv, url := startTestServer(t, streamConfig(), nil)
	srv.handlers.RegisterStreamHandler("count", func(_ context.Context, req *StreamRequest, send SendFunc) error {
		var in struct{ N int }
		if err := json.Unmarshal(req.Data, &in); err != nil {
			return &ClientError{Message: "invalid data"}
		}
		for i := 1; i <= in.N; i++ {
			if err := send(map[string]int{"i": i}); err != nil {
				return err
			}
		}
		return nil
	})

	c := dialClient(t, url, nil)
	c.send(map[string]any{"type": "request", "request_id": "r1", "method": "count", "data": map[string]int{"n": 3}})

	for i := 1; i <= 3; i++ {
		msg := c.expect(MsgTypeChunk, "r1", "")
		if got := fmt.Sprint(msg.Data); got != fmt.Sprintf("map[i:%d]", i) {
			t.Fatalf("chunk %d data = %s", i, got)
		}
	}
	c.expect(MsgTypeDone, "r1", "")

	// The id is released after done and can be reused.
	c.send(map[string]any{"type": "request", "request_id": "r1", "method": "count", "data": map[string]int{"n": 0}})
	c.expect(MsgTypeDone, "r1", "")
}

func TestStream_Errors(t *testing.T) {
	srv, url := startTestServer(t, streamConfig(), nil)
	srv.handlers.RegisterStreamHandler("fail", func(_ context.Context, req *StreamRequest, _ SendFunc) error {
		switch string(req.Data) {
		case `"client"`:
			return &ClientError{Message: "bad input"}
		case `"grpc"`:
			return status.Error(codes.NotFound, "no such feed")
		case `"panic"`:
			panic("boom")
		default:
			return errors.New("secret internal detail")
		}
	})
	c := dialClient(t, url, nil)

	tests := []struct {
		msg     map[string]any
		name    string
		id      string
		wantErr string
	}{
		{name: "client error", msg: map[string]any{"method": "fail", "data": "client"}, wantErr: "bad input"},
		{name: "grpc status", msg: map[string]any{"method": "fail", "data": "grpc"}, wantErr: "NotFound: no such feed"},
		{name: "internal error is hidden", msg: map[string]any{"method": "fail", "data": "x"},
			wantErr: ErrMsgInternalError},
		{name: "panic", msg: map[string]any{"method": "fail", "data": "panic"}, wantErr: ErrMsgInternalError},
		{name: "unknown method", msg: map[string]any{"method": "nope"}, wantErr: ErrMsgUnknownMethod},
		{name: "missing request id", msg: map[string]any{"method": "fail"}, wantErr: ErrMsgMissingRequestID},
		{name: "cancel unknown", msg: map[string]any{"type": "cancel"}, wantErr: ErrMsgUnknownRequest},
	}

	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c.t = t
			msg := map[string]any{"type": "request"}
			for k, v := range tc.msg {
				msg[k] = v
			}
			id := ""
			if tc.wantErr != ErrMsgMissingRequestID {
				id = fmt.Sprintf("e%d", i)
				msg["request_id"] = id
			}
			c.send(msg)
			c.expect(MsgTypeError, id, tc.wantErr)
		})
	}
}

func TestStream_CancelStopsHandler(t *testing.T) {
	srv, url := startTestServer(t, streamConfig(), nil)
	started, done := make(chan string, 1), make(chan string, 1)
	srv.handlers.RegisterStreamHandler("wait", blockingHandler(started, done))

	c := dialClient(t, url, nil)
	c.send(map[string]any{"type": "request", "request_id": "r1", "method": "wait"})
	waitFor(t, started, "r1")

	c.send(map[string]any{"type": "cancel", "request_id": "r1"})
	waitFor(t, done, "r1")
	c.expect(MsgTypeError, "r1", ErrMsgRequestCanceled)
}

func TestStream_DisconnectCancels(t *testing.T) {
	srv, url := startTestServer(t, streamConfig(), nil)
	started, done := make(chan string, 2), make(chan string, 2)
	srv.handlers.RegisterStreamHandler("wait", blockingHandler(started, done))

	c := dialClient(t, url, nil)
	c.send(map[string]any{"type": "request", "request_id": "a", "method": "wait"})
	c.send(map[string]any{"type": "request", "request_id": "b", "method": "wait"})
	<-started
	<-started

	_ = c.conn.Close()
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(testTimeout):
			t.Fatal("handler not canceled on disconnect")
		}
	}
}

func TestStream_DuplicateAndLimit(t *testing.T) {
	srv, url := startTestServer(t, streamConfig(), nil) // max 2 per client
	started, done := make(chan string, 3), make(chan string, 3)
	srv.handlers.RegisterStreamHandler("wait", blockingHandler(started, done))

	c := dialClient(t, url, nil)
	c.send(map[string]any{"type": "request", "request_id": "a", "method": "wait"})
	waitFor(t, started, "a")

	c.send(map[string]any{"type": "request", "request_id": "a", "method": "wait"})
	c.expect(MsgTypeError, "a", ErrMsgDuplicateRequest)

	c.send(map[string]any{"type": "request", "request_id": "b", "method": "wait"})
	waitFor(t, started, "b")

	c.send(map[string]any{"type": "request", "request_id": "c", "method": "wait"})
	c.expect(MsgTypeError, "c", ErrMsgTooManyRequests)

	// Another client has its own budget.
	other := dialClient(t, url, nil)
	other.send(map[string]any{"type": "request", "request_id": "a", "method": "wait"})
	waitFor(t, started, "a")
}

func TestCustomHandlerDispatch(t *testing.T) {
	RegisterCustomHandler("test_echo", func(_ context.Context, client *Client, data json.RawMessage) error {
		if string(data) == `"fail"` {
			return &ClientError{Message: "echo failed"}
		}
		client.SendMessage(NewOutgoingMessage("test_echo_reply", data))
		return nil
	})
	t.Cleanup(func() {
		customHandlersMu.Lock()
		delete(customHandlers, "test_echo")
		customHandlersMu.Unlock()
	})

	_, url := startTestServer(t, streamConfig(), nil)
	c := dialClient(t, url, nil)

	c.send(map[string]any{"type": "test_echo", "data": "hello"})
	if msg := c.expect("test_echo_reply", "", ""); msg.Data != "hello" {
		t.Fatalf("data = %v", msg.Data)
	}

	c.send(map[string]any{"type": "test_echo", "data": "fail"})
	c.expect(MsgTypeError, "", "echo failed")

	c.send(map[string]any{"type": "no_such_type"})
	c.expect(MsgTypeError, "", ErrMsgUnknownType)
}

func TestClient_SlowClientIsClosed(t *testing.T) {
	conn := serverConn(t)
	client := NewClient(nil, conn, nil, &ClientConfig{WriteWait: 50 * time.Millisecond})

	// No write pump: the buffer fills up.
	for client.Send([]byte("x")) {
	}

	start := time.Now()
	err := client.enqueue(context.Background(), []byte("chunk"))
	if !errors.Is(err, errSlowClient) {
		t.Fatalf("enqueue = %v, want errSlowClient", err)
	}
	if time.Since(start) < 50*time.Millisecond {
		t.Fatal("enqueue did not wait for buffer space")
	}
	if !client.IsClosed() || client.Context().Err() == nil {
		t.Fatal("slow client must be closed and its context canceled")
	}
	if err := client.enqueue(context.Background(), []byte("x")); err == nil {
		t.Fatal("enqueue on a closed client must fail")
	}
}

func TestClient_EnqueueRespectsContext(t *testing.T) {
	conn := serverConn(t)
	client := NewClient(nil, conn, nil, &ClientConfig{WriteWait: time.Minute})
	defer client.Close()
	for client.Send([]byte("x")) {
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	var err error
	go func() {
		defer wg.Done()
		err = client.enqueue(ctx, []byte("chunk"))
	}()
	cancel()
	wg.Wait()

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("enqueue = %v, want context.Canceled", err)
	}
	if client.IsClosed() {
		t.Fatal("canceled send must not close the client")
	}
}

// serverConn returns the server side of a real WebSocket connection.
func serverConn(t *testing.T) *websocket.Conn {
	t.Helper()

	conns := make(chan *websocket.Conn, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		conns <- conn
	}))
	t.Cleanup(ts.Close)

	clientConn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientConn.Close() })

	conn := <-conns
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}
