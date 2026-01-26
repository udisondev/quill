package events

import (
	"encoding/hex"
	"log/slog"
	"sync"
	"time"

	"github.com/quill-im/quill/client"
)

// Emitter is the interface for emitting events to the frontend.
// In production, this is implemented by Wails runtime.
type Emitter interface {
	// Emit sends an event with the given name and data to the frontend.
	Emit(eventName string, data any)
}

// Dispatcher handles events from the client and emits them to the frontend.
type Dispatcher struct {
	emitter Emitter

	mu      sync.RWMutex
	started bool
}

// NewDispatcher creates a new Dispatcher with the given emitter.
func NewDispatcher(emitter Emitter) *Dispatcher {
	return &Dispatcher{
		emitter: emitter,
	}
}

// Start begins processing events.
func (d *Dispatcher) Start() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.started = true
}

// Stop stops processing events.
func (d *Dispatcher) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.started = false
}

// IsStarted returns true if the dispatcher is running.
func (d *Dispatcher) IsStarted() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.started
}

// Emit emits an event to the frontend.
// Does nothing if the dispatcher is not started.
func (d *Dispatcher) Emit(eventName string, data any) {
	d.mu.RLock()
	started := d.started
	d.mu.RUnlock()

	if !started {
		return
	}

	d.emitter.Emit(eventName, data)
	slog.Debug("event emitted",
		slog.String("event", eventName),
	)
}

// EmitContactOnline emits a contact online event.
func (d *Dispatcher) EmitContactOnline(pubkey []byte, direct bool) {
	d.Emit(EventContactOnline, ContactOnlinePayload{
		Pubkey: hex.EncodeToString(pubkey),
		Direct: direct,
	})
}

// EmitContactOffline emits a contact offline event.
// lastSeen is Unix timestamp in microseconds.
func (d *Dispatcher) EmitContactOffline(pubkey []byte, lastSeen int64) {
	d.Emit(EventContactOffline, ContactOfflinePayload{
		Pubkey:   hex.EncodeToString(pubkey),
		LastSeen: lastSeen,
	})
}

// EmitContactRequest emits a contact request event.
func (d *Dispatcher) EmitContactRequest(pubkey []byte, direction, status string) {
	d.Emit(EventContactRequest, ContactRequestPayload{
		Pubkey:    hex.EncodeToString(pubkey),
		Direction: direction,
		Status:    status,
	})
}

// EmitMessageReceived emits a message received event.
func (d *Dispatcher) EmitMessageReceived(id string, chatID []byte, content, msgType string, timestamp int64) {
	d.Emit(EventMessageReceived, MessageReceivedPayload{
		ID:        id,
		ChatID:    hex.EncodeToString(chatID),
		Content:   content,
		Type:      msgType,
		Timestamp: timestamp,
	})
}

// EmitFileProgress emits a file transfer progress event.
func (d *Dispatcher) EmitFileProgress(transferID, fileName string, progress float64, status string, err error) {
	payload := FileProgressPayload{
		TransferID: transferID,
		FileName:   fileName,
		Progress:   progress,
		Status:     status,
	}
	if err != nil {
		payload.Error = err.Error()
	}
	d.Emit(EventFileProgress, payload)
}

// EmitConnectionStatus emits a connection status event.
func (d *Dispatcher) EmitConnectionStatus(connected bool, transport string) {
	d.Emit(EventConnectionStatus, ConnectionStatusPayload{
		Connected: connected,
		Transport: transport,
	})
}

// HandleClientEvent processes a client.Event and emits the appropriate frontend event.
// This is meant to be registered as the client's OnEvent callback.
func (d *Dispatcher) HandleClientEvent(event client.Event) {
	switch e := event.(type) {
	case client.EventConnected:
		d.EmitContactOnline(e.RemotePubkey[:], e.Direct)

	case client.EventDisconnected:
		d.EmitContactOffline(e.RemotePubkey[:], time.Now().UnixMicro())

	case client.EventConnectionTypeChanged:
		// Re-emit as online with updated direct status.
		d.EmitContactOnline(e.RemotePubkey[:], e.Direct)

	case client.EventIncomingRequest:
		d.EmitContactRequest(e.RemotePubkey[:], "incoming", "pending")

	case client.EventMessageReceived:
		// Message data needs to be parsed by the caller.
		// This is a raw event; the MessagesService will handle it.
		slog.Debug("raw message received event",
			slog.String("from", hex.EncodeToString(e.RemotePubkey[:])),
		)

	case client.EventError:
		slog.Warn("client error event",
			slog.String("pubkey", hex.EncodeToString(e.RemotePubkey[:])),
			slog.String("error", e.Error.Error()),
		)

	case client.EventAccessDenied:
		slog.Debug("access denied event",
			slog.String("pubkey", hex.EncodeToString(e.RemotePubkey[:])),
			slog.String("reason", e.Reason),
		)

	default:
		slog.Debug("unhandled client event",
			slog.String("type", eventTypeName(event)),
		)
	}
}

// eventTypeName returns the type name of an event for logging.
func eventTypeName(event client.Event) string {
	switch event.(type) {
	case client.EventConnected:
		return "EventConnected"
	case client.EventDisconnected:
		return "EventDisconnected"
	case client.EventConnectionTypeChanged:
		return "EventConnectionTypeChanged"
	case client.EventIncomingRequest:
		return "EventIncomingRequest"
	case client.EventMessageReceived:
		return "EventMessageReceived"
	case client.EventError:
		return "EventError"
	case client.EventAccessDenied:
		return "EventAccessDenied"
	case client.EventICEProgress:
		return "EventICEProgress"
	default:
		return "unknown"
	}
}
