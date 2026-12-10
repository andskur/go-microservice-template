package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"microservice-template/internal/service"
	"microservice-template/pkg/logger"
)

// MessageHandlers handles incoming WebSocket messages.
type MessageHandlers struct {
	hub            *Hub
	service        service.IService
	streamHandlers map[string]StreamHandler
	streams        sync.WaitGroup // running stream handlers
	maxRequests    int            // concurrent stream requests per client (0 = unlimited)
	mu             sync.RWMutex
}

// NewMessageHandlers creates a new MessageHandlers instance.
func NewMessageHandlers(hub *Hub, svc service.IService) *MessageHandlers {
	return &MessageHandlers{
		hub:            hub,
		service:        svc,
		streamHandlers: make(map[string]StreamHandler),
	}
}

// HandleMessage routes an incoming message to the appropriate handler.
func (h *MessageHandlers) HandleMessage(client *Client, msg *IncomingMessage) {
	switch msg.Type {
	case MsgTypeSubscribe:
		h.handleSubscribe(client, msg)
	case MsgTypeUnsubscribe:
		h.handleUnsubscribe(client, msg)
	case MsgTypePublish:
		h.handlePublish(client, msg)
	case MsgTypeBroadcast:
		h.handleBroadcast(client, msg)
	case MsgTypePing:
		h.handlePing(client)
	case MsgTypeRequest:
		h.handleRequest(client, msg)
	case MsgTypeCancel:
		h.handleCancel(client, msg)
	default:
		h.handleCustom(client, msg)
	}
}

// handleCustom dispatches other message types to handlers registered with
// RegisterCustomHandler (synchronously, in the client's read loop).
func (h *MessageHandlers) handleCustom(client *Client, msg *IncomingMessage) {
	err := h.HandleCustomMessage(client.Context(), client, msg.Type, msg.Data)
	switch {
	case err == nil:
	case errors.Is(err, ErrUnknownMessageType):
		client.SendMessage(NewErrorMessage(ErrMsgUnknownType))
	default:
		client.SendMessage(NewErrorMessage(clientErrorMessage(client, "custom handler "+msg.Type, err)))
	}
}

// handleSubscribe handles a subscribe request.
func (h *MessageHandlers) handleSubscribe(client *Client, msg *IncomingMessage) {
	if msg.Room == "" {
		client.SendMessage(NewErrorMessage(ErrMsgEmptyRoom))
		return
	}

	// Check if already subscribed
	if client.IsInRoom(msg.Room) {
		client.SendMessage(NewRoomMessage(MsgTypeSubscribed, msg.Room, &SubscribedData{
			Room:        msg.Room,
			ClientCount: h.hub.RoomClientCount(msg.Room),
		}))
		return
	}

	// Join the room
	if err := h.hub.JoinRoom(client, msg.Room); err != nil {
		if errors.Is(err, ErrRoomFull) {
			client.SendMessage(NewErrorMessage(ErrMsgRoomFull))
		} else {
			client.SendMessage(NewErrorMessage(ErrMsgInternalError))
		}
		return
	}

	// Send confirmation
	client.SendMessage(NewRoomMessage(MsgTypeSubscribed, msg.Room, &SubscribedData{
		Room:        msg.Room,
		ClientCount: h.hub.RoomClientCount(msg.Room),
	}))
}

// handleUnsubscribe handles an unsubscribe request.
func (h *MessageHandlers) handleUnsubscribe(client *Client, msg *IncomingMessage) {
	if msg.Room == "" {
		client.SendMessage(NewErrorMessage(ErrMsgEmptyRoom))
		return
	}

	// Check if subscribed
	if !client.IsInRoom(msg.Room) {
		client.SendMessage(NewErrorMessage(ErrMsgNotSubscribed))
		return
	}

	// Leave the room
	if err := h.hub.LeaveRoom(client, msg.Room); err != nil {
		client.SendMessage(NewErrorMessage(ErrMsgInternalError))
		return
	}

	// Send confirmation
	client.SendMessage(NewRoomMessage(MsgTypeUnsubscribed, msg.Room, &UnsubscribedData{
		Room: msg.Room,
	}))
}

// handlePublish handles a publish request to a room.
func (h *MessageHandlers) handlePublish(client *Client, msg *IncomingMessage) {
	if msg.Room == "" {
		client.SendMessage(NewErrorMessage(ErrMsgEmptyRoom))
		return
	}

	// Check if client is subscribed to the room
	if !client.IsInRoom(msg.Room) {
		client.SendMessage(NewErrorMessage(ErrMsgNotSubscribed))
		return
	}

	// Parse the data if needed for business logic
	// For now, we just relay the message to the room

	// Create outgoing message
	outMsg := &OutgoingMessage{
		Type:      MsgTypeMessage,
		Room:      msg.Room,
		Data:      msg.Data,
		ClientID:  client.ID(),
		Timestamp: time.Now().UnixMilli(),
	}

	// Broadcast to the room (excluding sender)
	h.hub.RoomBroadcast(msg.Room, outMsg, client)

	logger.Log().Debugf("client %s published to room %s", client.ID(), msg.Room)
}

// handleBroadcast handles a broadcast request to all clients.
func (h *MessageHandlers) handleBroadcast(client *Client, msg *IncomingMessage) {
	// Create outgoing message
	outMsg := &OutgoingMessage{
		Type:      MsgTypeMessage,
		Data:      msg.Data,
		ClientID:  client.ID(),
		Timestamp: time.Now().UnixMilli(),
	}

	// Broadcast to all clients (excluding sender)
	h.hub.Broadcast(outMsg, client)

	logger.Log().Debugf("client %s broadcast to all", client.ID())
}

// handlePing handles a ping request.
func (h *MessageHandlers) handlePing(client *Client) {
	client.SendMessage(NewOutgoingMessage(MsgTypePong, nil))
}

// Service returns the service layer for custom handlers.
func (h *MessageHandlers) Service() service.IService {
	return h.service
}

// Hub returns the hub for custom handlers.
func (h *MessageHandlers) Hub() *Hub {
	return h.hub
}

// CustomHandler is a function type for custom message handlers. ctx is the
// connection context (canceled on disconnect, carries the principal). A
// returned *ClientError is shown to the client; other errors are logged and
// reported as "internal server error".
type CustomHandler func(ctx context.Context, client *Client, data json.RawMessage) error

// customHandlers stores registered custom handlers (process-wide).
var (
	customHandlers   = make(map[string]CustomHandler)
	customHandlersMu sync.RWMutex
)

// RegisterCustomHandler registers a handler for messages of type msgType
// (any type not built in). HandleMessage dispatches unknown types to it.
func RegisterCustomHandler(msgType string, handler CustomHandler) {
	customHandlersMu.Lock()
	defer customHandlersMu.Unlock()
	customHandlers[msgType] = handler
}

// HandleCustomMessage handles a custom message type.
// This allows extending the WebSocket functionality with business-specific handlers.
func (h *MessageHandlers) HandleCustomMessage(ctx context.Context, client *Client, msgType string, data json.RawMessage) error {
	customHandlersMu.RLock()
	handler, exists := customHandlers[msgType]
	customHandlersMu.RUnlock()

	if !exists {
		return ErrUnknownMessageType
	}
	return handler(ctx, client, data)
}
