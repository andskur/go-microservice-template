package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"microservice-template/internal/auth"
	"microservice-template/pkg/logger"
)

// StreamRequest is a client "request" message being served by a StreamHandler.
type StreamRequest struct {
	Principal *auth.Principal // Authenticated caller (nil when websocket.auth is disabled)
	Client    *Client         // Requesting client
	ID        string          // Client-chosen request_id (unique among its running requests)
	Method    string          // Handler name
	Data      json.RawMessage // Request payload
}

// SendFunc sends one "chunk" to the client. data is JSON-encoded; proto
// messages are encoded with protojson. It blocks while the client's send
// buffer is full (up to websocket.write_wait) and returns an error once the
// request is canceled or the client is gone; handlers must then return.
type SendFunc func(data any) error

// StreamHandler serves one stream request. It runs in its own goroutine;
// ctx is canceled when the client sends "cancel" or disconnects, and carries
// the principal (auth.FromContext), so gRPC calls made with ctx forward it.
// Returning nil sends "done"; returning an error sends "error". Do not use
// send after returning.
type StreamHandler func(ctx context.Context, req *StreamRequest, send SendFunc) error

// RegisterStreamHandler registers the handler for "request" messages with
// the given method. Register before the server starts.
func (h *MessageHandlers) RegisterStreamHandler(method string, handler StreamHandler) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.streamHandlers[method] = handler
}

func (h *MessageHandlers) streamHandler(method string) (StreamHandler, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	handler, ok := h.streamHandlers[method]
	return handler, ok
}

// handleRequest validates a "request" message and starts its handler.
func (h *MessageHandlers) handleRequest(client *Client, msg *IncomingMessage) {
	if msg.RequestID == "" {
		client.SendMessage(NewErrorMessage(ErrMsgMissingRequestID))
		return
	}

	handler, ok := h.streamHandler(msg.Method)
	if !ok {
		client.SendMessage(newRequestError(msg.RequestID, ErrMsgUnknownMethod))
		return
	}

	ctx, errMsg := client.startStream(msg.RequestID, h.maxRequests)
	if errMsg != "" {
		client.SendMessage(newRequestError(msg.RequestID, errMsg))
		return
	}

	req := &StreamRequest{
		ID:        msg.RequestID,
		Method:    msg.Method,
		Data:      msg.Data,
		Principal: client.Principal(),
		Client:    client,
	}

	h.streams.Add(1)
	go func() {
		defer h.streams.Done()
		h.runStream(ctx, handler, req)
	}()
}

// runStream runs the handler and sends the terminal "done" or "error".
func (h *MessageHandlers) runStream(ctx context.Context, handler StreamHandler, req *StreamRequest) {
	client := req.Client

	err := callStreamHandler(ctx, handler, req, func(data any) error {
		return client.sendChunk(ctx, req.ID, data)
	})

	var final *OutgoingMessage
	switch {
	case client.ctx.Err() != nil:
		final = nil // disconnected: nobody to tell
	case ctx.Err() != nil:
		final = newRequestError(req.ID, ErrMsgRequestCanceled)
	case err != nil:
		final = newRequestError(req.ID, clientErrorMessage(client, "request "+req.ID+" ("+req.Method+")", err))
	default:
		final = &OutgoingMessage{Type: MsgTypeDone, RequestID: req.ID, Timestamp: time.Now().UnixMilli()}
	}

	// Release the id before the terminal message, so the client may reuse it
	// as soon as it sees "done"/"error".
	client.endStream(req.ID)
	if final == nil {
		return
	}

	data, mErr := final.ToJSON()
	if mErr != nil {
		logger.Log().Errorf("client %s: serialize %s: %v", client.ID(), final.Type, mErr)
		return
	}
	if sErr := client.enqueue(client.ctx, data); sErr != nil {
		logger.Log().Debugf("client %s: request %s: send %s: %v", client.ID(), req.ID, final.Type, sErr)
	}
}

// ClientError is an error whose message is safe to show to the client.
// Other handler errors are logged and reported as "internal server error",
// except gRPC status errors, which are reported as "<code>: <message>".
type ClientError struct {
	Message string
}

// Error implements error.
func (e *ClientError) Error() string {
	return e.Message
}

// clientErrorMessage returns the message sent to the client for a handler error.
func clientErrorMessage(client *Client, what string, err error) string {
	var ce *ClientError
	if errors.As(err, &ce) {
		return ce.Message
	}
	if st, ok := status.FromError(err); ok && st.Code() != codes.Unknown && st.Code() != codes.Internal {
		return st.Code().String() + ": " + st.Message()
	}
	logger.Log().Errorf("client %s: %s: %v", client.ID(), what, err)
	return ErrMsgInternalError
}

// callStreamHandler runs handler, converting a panic into an error.
func callStreamHandler(ctx context.Context, handler StreamHandler, req *StreamRequest, send SendFunc) (err error) {
	defer func() {
		if r := recover(); r != nil {
			logger.Log().Errorf("websocket stream handler %q panic: %v\n%s", req.Method, r, debug.Stack())
			err = errors.New(ErrMsgInternalError)
		}
	}()
	return handler(ctx, req, send)
}

// handleCancel cancels a running request of the client.
func (h *MessageHandlers) handleCancel(client *Client, msg *IncomingMessage) {
	if msg.RequestID == "" {
		client.SendMessage(NewErrorMessage(ErrMsgMissingRequestID))
		return
	}
	if !client.cancelStream(msg.RequestID) {
		client.SendMessage(newRequestError(msg.RequestID, ErrMsgUnknownRequest))
	}
	// The handler goroutine sends the terminal "error" (request canceled).
}

// waitStreams waits for running stream handlers to return (after their
// contexts were canceled by closing the clients) or for ctx to be done.
func (h *MessageHandlers) waitStreams(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		h.streams.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for stream handlers: %w", ctx.Err())
	}
}

// startStream registers a running request. It returns the request context or
// a client error message (duplicate id, concurrency limit; limit <= 0 = unlimited).
func (c *Client) startStream(id string, limit int) (context.Context, string) {
	c.streamsMu.Lock()
	defer c.streamsMu.Unlock()

	if _, exists := c.streams[id]; exists {
		return nil, ErrMsgDuplicateRequest
	}
	if limit > 0 && len(c.streams) >= limit {
		return nil, ErrMsgTooManyRequests
	}

	ctx, cancel := context.WithCancel(c.ctx)
	c.streams[id] = cancel
	return ctx, ""
}

// endStream releases a finished request.
func (c *Client) endStream(id string) {
	c.streamsMu.Lock()
	cancel, ok := c.streams[id]
	delete(c.streams, id)
	c.streamsMu.Unlock()

	if ok {
		cancel()
	}
}

// cancelStream cancels a running request; false if id is unknown.
func (c *Client) cancelStream(id string) bool {
	c.streamsMu.Lock()
	defer c.streamsMu.Unlock()

	cancel, ok := c.streams[id]
	if ok {
		cancel()
	}
	return ok
}

// StreamCount returns the number of running stream requests of the client.
func (c *Client) StreamCount() int {
	c.streamsMu.Lock()
	defer c.streamsMu.Unlock()
	return len(c.streams)
}

// sendChunk encodes data and queues a "chunk" for request id.
func (c *Client) sendChunk(ctx context.Context, id string, data any) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if m, ok := data.(proto.Message); ok {
		raw, err := protojson.Marshal(m)
		if err != nil {
			return fmt.Errorf("encode chunk: %w", err)
		}
		data = json.RawMessage(raw)
	}

	msg := &OutgoingMessage{Type: MsgTypeChunk, RequestID: id, Data: data, Timestamp: time.Now().UnixMilli()}
	raw, err := msg.ToJSON()
	if err != nil {
		return fmt.Errorf("encode chunk: %w", err)
	}
	return c.enqueue(ctx, raw)
}

// newRequestError builds an "error" message for a request.
func newRequestError(id, errMsg string) *OutgoingMessage {
	msg := NewErrorMessage(errMsg)
	msg.RequestID = id
	return msg
}

// RelayServerStream relays a server stream to the client: it calls recv
// until io.EOF (returns nil) or an error (returned), sending every item as a
// chunk. recv is typically the Recv method of a gRPC server-streaming client
// opened with the handler's ctx, so canceling the request cancels the RPC:
//
//	stream, err := pb.NewFeedClient(conn).Watch(ctx, in)
//	if err != nil { return err }
//	return websocket.RelayServerStream(stream.Recv, send)
func RelayServerStream[T any](recv func() (T, error), send SendFunc) error {
	for {
		item, err := recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := send(item); err != nil {
			return err
		}
	}
}
