package websocket

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"

	"microservice-template/internal/auth"
	"microservice-template/pkg/logger"
)

// errSlowClient is returned when a stream message cannot be queued within
// the write timeout because the client does not drain its send buffer.
var errSlowClient = errors.New("client too slow: send buffer full")

// Client represents a single WebSocket connection.
type Client struct {
	hub      *Hub
	conn     *websocket.Conn
	send     chan []byte
	rooms    map[string]bool
	handlers *MessageHandlers

	// ctx is canceled when the connection closes; it carries the principal.
	ctx       context.Context
	cancel    context.CancelFunc
	principal *auth.Principal

	// Running stream requests by request_id (see streams.go).
	streams map[string]context.CancelFunc

	id        string
	streamsMu sync.Mutex

	// Configuration.
	pongWait     time.Duration
	pingInterval time.Duration
	writeWait    time.Duration
	maxMsgSize   int64
	mu           sync.RWMutex
	closed       bool
}

// ClientConfig holds configuration for a client connection.
type ClientConfig struct {
	PongWait     time.Duration
	PingInterval time.Duration
	WriteWait    time.Duration
	MaxMsgSize   int64
}

// NewClient creates a new WebSocket client.
func NewClient(hub *Hub, conn *websocket.Conn, handlers *MessageHandlers, cfg *ClientConfig) *Client {
	clientID := uuid.Must(uuid.NewV4()).String()
	ctx, cancel := context.WithCancel(context.Background())

	return &Client{
		id:           clientID,
		ctx:          ctx,
		cancel:       cancel,
		streams:      make(map[string]context.CancelFunc),
		hub:          hub,
		conn:         conn,
		send:         make(chan []byte, 256),
		rooms:        make(map[string]bool),
		handlers:     handlers,
		pongWait:     cfg.PongWait,
		pingInterval: cfg.PingInterval,
		writeWait:    cfg.WriteWait,
		maxMsgSize:   cfg.MaxMsgSize,
	}
}

// setPrincipal attaches the authenticated principal. Call before the pumps start.
func (c *Client) setPrincipal(p *auth.Principal) {
	c.principal = p
	c.ctx = auth.WithPrincipal(c.ctx, p)
}

// Principal returns the principal authenticated on upgrade (nil when
// websocket.auth is disabled).
func (c *Client) Principal() *auth.Principal {
	return c.principal
}

// Context returns the connection context: canceled when the connection
// closes, carrying the principal (auth.FromContext).
func (c *Client) Context() context.Context {
	return c.ctx
}

// ID returns the client's unique identifier.
func (c *Client) ID() string {
	return c.id
}

// Send queues a message to be sent to the client.
func (c *Client) Send(data []byte) bool {
	// Hold the read lock while sending so Close cannot close c.send concurrently.
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed {
		return false
	}

	select {
	case c.send <- data:
		return true
	default:
		// Channel full, client is slow
		logger.Log().Warnf("client %s send buffer full, dropping message", c.id)
		return false
	}
}

// enqueue queues data, waiting up to the write timeout for buffer space
// (backpressure for streams, which must not silently drop messages). It fails
// when ctx is done or the client is closed; when the buffer stays full the
// client is too slow and its connection is closed.
func (c *Client) enqueue(ctx context.Context, data []byte) error {
	err := c.enqueueWait(ctx, data)
	if errors.Is(err, errSlowClient) {
		logger.Log().Warnf("client %s: %v; closing connection", c.id, err)
		c.Close()
	}
	return err
}

func (c *Client) enqueueWait(ctx context.Context, data []byte) error {
	// The read lock keeps Close from closing c.send while we wait; Close
	// cancels c.ctx first, which wakes us up (stream contexts derive from it).
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed {
		return ErrClientNotFound
	}

	select {
	case c.send <- data:
		return nil
	default:
	}

	timer := time.NewTimer(c.writeWait)
	defer timer.Stop()

	select {
	case c.send <- data:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-c.ctx.Done():
		return ErrClientNotFound
	case <-timer.C:
		return errSlowClient
	}
}

// SendMessage sends an OutgoingMessage to the client.
func (c *Client) SendMessage(msg *OutgoingMessage) bool {
	data, err := msg.ToJSON()
	if err != nil {
		logger.Log().Errorf("client %s: failed to serialize message: %v", c.id, err)
		return false
	}
	return c.Send(data)
}

// Rooms returns a copy of the rooms the client is subscribed to.
func (c *Client) Rooms() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	rooms := make([]string, 0, len(c.rooms))
	for room := range c.rooms {
		rooms = append(rooms, room)
	}
	return rooms
}

// IsInRoom checks if the client is subscribed to a room.
func (c *Client) IsInRoom(room string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.rooms[room]
}

// JoinRoom adds the client to a room.
func (c *Client) JoinRoom(room string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rooms[room] = true
}

// LeaveRoom removes the client from a room.
func (c *Client) LeaveRoom(room string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.rooms, room)
}

// LeaveAllRooms removes the client from all rooms.
func (c *Client) LeaveAllRooms() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	rooms := make([]string, 0, len(c.rooms))
	for room := range c.rooms {
		rooms = append(rooms, room)
	}
	c.rooms = make(map[string]bool)
	return rooms
}

// Close closes the client connection and cancels its context, which stops
// all running stream requests.
func (c *Client) Close() {
	c.cancel() // first: wakes senders waiting in enqueue (they hold the read lock)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	close(c.send)
	c.mu.Unlock()

	c.conn.Close() //nolint:errcheck // Best effort close
}

// IsClosed returns true if the client connection is closed.
func (c *Client) IsClosed() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.closed
}

// ReadPump pumps messages from the WebSocket connection to the hub.
// This method runs in a dedicated goroutine per client.
func (c *Client) ReadPump() {
	defer func() {
		c.hub.Unregister(c)
		c.Close()
	}()

	c.conn.SetReadLimit(c.maxMsgSize)
	if err := c.conn.SetReadDeadline(time.Now().Add(c.pongWait)); err != nil {
		logger.Log().Errorf("client %s: set read deadline: %v", c.id, err)
		return
	}
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(c.pongWait))
	})

	for {
		_, message, err := c.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				logger.Log().Warnf("client %s: unexpected close: %v", c.id, err)
			}
			break
		}

		// Parse and handle the incoming message
		incoming, err := ParseIncomingMessage(message)
		if err != nil {
			c.SendMessage(NewErrorMessage(ErrMsgInvalidJSON))
			continue
		}

		// Process the message through handlers
		if c.handlers != nil {
			c.handlers.HandleMessage(c, incoming)
		}
	}
}

// WritePump pumps messages from the hub to the WebSocket connection.
// This method runs in a dedicated goroutine per client.
//
//nolint:gocognit // WebSocket write pump requires handling multiple cases
func (c *Client) WritePump() {
	ticker := time.NewTicker(c.pingInterval)
	defer func() {
		ticker.Stop()
		c.Close()
	}()

	for {
		select {
		case message, ok := <-c.send:
			if err := c.conn.SetWriteDeadline(time.Now().Add(c.writeWait)); err != nil {
				logger.Log().Errorf("client %s: set write deadline: %v", c.id, err)
				return
			}
			if !ok {
				// The hub closed the channel.
				c.conn.WriteMessage(websocket.CloseMessage, []byte{}) //nolint:errcheck // Best effort
				return
			}

			w, err := c.conn.NextWriter(websocket.TextMessage)
			if err != nil {
				return
			}
			if _, err = w.Write(message); err != nil {
				logger.Log().Errorf("client %s: write message: %v", c.id, err)
				return
			}

			// Add queued messages to the current websocket message.
			n := len(c.send)
			for i := 0; i < n; i++ {
				if _, err = w.Write([]byte{'\n'}); err != nil {
					break
				}
				if _, err = w.Write(<-c.send); err != nil {
					break
				}
			}

			if err := w.Close(); err != nil {
				return
			}
		case <-ticker.C:
			if err := c.conn.SetWriteDeadline(time.Now().Add(c.writeWait)); err != nil {
				logger.Log().Errorf("client %s: set ping deadline: %v", c.id, err)
				return
			}
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
