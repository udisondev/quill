package events

import (
	"errors"
	"sync"
	"testing"

	"github.com/quill-im/quill/client"
	"github.com/quill-im/quill/pkg/protocol"
)

// mockEmitter records emitted events for testing.
type mockEmitter struct {
	mu     sync.Mutex
	events []emittedEvent
}

type emittedEvent struct {
	name string
	data any
}

func (m *mockEmitter) Emit(eventName string, data any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, emittedEvent{name: eventName, data: data})
}

func (m *mockEmitter) Events() []emittedEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]emittedEvent, len(m.events))
	copy(result, m.events)
	return result
}

func (m *mockEmitter) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = nil
}

func TestNewDispatcher(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	if d == nil {
		t.Fatal("NewDispatcher returned nil")
	}
}

func TestDispatcher_StartStop(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)

	if d.IsStarted() {
		t.Error("dispatcher should not be started initially")
	}

	d.Start()
	if !d.IsStarted() {
		t.Error("dispatcher should be started after Start()")
	}

	d.Stop()
	if d.IsStarted() {
		t.Error("dispatcher should not be started after Stop()")
	}
}

func TestDispatcher_Emit_NotStarted(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)

	// Should not emit when not started.
	d.Emit("test:event", map[string]string{"key": "value"})

	events := emitter.Events()
	if len(events) != 0 {
		t.Errorf("expected 0 events when not started, got %d", len(events))
	}
}

func TestDispatcher_Emit_Started(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	d.Emit("test:event", map[string]string{"key": "value"})

	events := emitter.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	if events[0].name != "test:event" {
		t.Errorf("event name = %q, want test:event", events[0].name)
	}
}

func TestDispatcher_EmitContactOnline(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	pubkey := make([]byte, 32)
	pubkey[0] = 0xAB
	d.EmitContactOnline(pubkey, true)

	events := emitter.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	if events[0].name != EventContactOnline {
		t.Errorf("event name = %q, want %s", events[0].name, EventContactOnline)
	}

	payload, ok := events[0].data.(ContactOnlinePayload)
	if !ok {
		t.Fatalf("expected ContactOnlinePayload, got %T", events[0].data)
	}

	if !payload.Direct {
		t.Error("expected Direct = true")
	}

	// Check pubkey is hex-encoded.
	if len(payload.Pubkey) != 64 { // 32 bytes * 2 hex chars
		t.Errorf("pubkey length = %d, want 64", len(payload.Pubkey))
	}
}

func TestDispatcher_EmitContactOffline(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	pubkey := make([]byte, 32)
	lastSeen := int64(1234567890)
	d.EmitContactOffline(pubkey, lastSeen)

	events := emitter.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	if events[0].name != EventContactOffline {
		t.Errorf("event name = %q, want %s", events[0].name, EventContactOffline)
	}

	payload, ok := events[0].data.(ContactOfflinePayload)
	if !ok {
		t.Fatalf("expected ContactOfflinePayload, got %T", events[0].data)
	}

	if payload.LastSeen != lastSeen {
		t.Errorf("LastSeen = %d, want %d", payload.LastSeen, lastSeen)
	}
}

func TestDispatcher_EmitContactRequest(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	pubkey := make([]byte, 32)
	d.EmitContactRequest(pubkey, "incoming", "pending")

	events := emitter.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	payload, ok := events[0].data.(ContactRequestPayload)
	if !ok {
		t.Fatalf("expected ContactRequestPayload, got %T", events[0].data)
	}

	if payload.Direction != "incoming" {
		t.Errorf("Direction = %q, want incoming", payload.Direction)
	}
	if payload.Status != "pending" {
		t.Errorf("Status = %q, want pending", payload.Status)
	}
}

func TestDispatcher_EmitMessageReceived(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	chatID := make([]byte, 32)
	d.EmitMessageReceived("msg-123", chatID, "Hello", "text", 1234567890)

	events := emitter.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	payload, ok := events[0].data.(MessageReceivedPayload)
	if !ok {
		t.Fatalf("expected MessageReceivedPayload, got %T", events[0].data)
	}

	if payload.ID != "msg-123" {
		t.Errorf("ID = %q, want msg-123", payload.ID)
	}
	if payload.Content != "Hello" {
		t.Errorf("Content = %q, want Hello", payload.Content)
	}
	if payload.Type != "text" {
		t.Errorf("Type = %q, want text", payload.Type)
	}
}

func TestDispatcher_EmitFileProgress(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	// Without error.
	d.EmitFileProgress("transfer-1", "file.txt", 0.5, "transferring", nil)

	events := emitter.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	payload, ok := events[0].data.(FileProgressPayload)
	if !ok {
		t.Fatalf("expected FileProgressPayload, got %T", events[0].data)
	}

	if payload.TransferID != "transfer-1" {
		t.Errorf("TransferID = %q, want transfer-1", payload.TransferID)
	}
	if payload.Progress != 0.5 {
		t.Errorf("Progress = %f, want 0.5", payload.Progress)
	}
	if payload.Error != "" {
		t.Errorf("Error = %q, want empty", payload.Error)
	}

	// With error.
	emitter.Clear()
	d.EmitFileProgress("transfer-2", "file.txt", 0, "failed", errors.New("network error"))

	events = emitter.Events()
	payload = events[0].data.(FileProgressPayload)
	if payload.Error != "network error" {
		t.Errorf("Error = %q, want network error", payload.Error)
	}
}

func TestDispatcher_EmitConnectionStatus(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	d.EmitConnectionStatus(true, "quic")

	events := emitter.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	payload, ok := events[0].data.(ConnectionStatusPayload)
	if !ok {
		t.Fatalf("expected ConnectionStatusPayload, got %T", events[0].data)
	}

	if !payload.Connected {
		t.Error("expected Connected = true")
	}
	if payload.Transport != "quic" {
		t.Errorf("Transport = %q, want quic", payload.Transport)
	}
}

func TestDispatcher_HandleClientEvent_Connected(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	var pubkey protocol.Pubkey
	pubkey[0] = 0x01

	d.HandleClientEvent(client.EventConnected{
		RemotePubkey: pubkey,
		Direct:       true,
	})

	events := emitter.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	if events[0].name != EventContactOnline {
		t.Errorf("event name = %q, want %s", events[0].name, EventContactOnline)
	}
}

func TestDispatcher_HandleClientEvent_Disconnected(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	var pubkey protocol.Pubkey
	d.HandleClientEvent(client.EventDisconnected{
		RemotePubkey: pubkey,
		Reason:       "closed",
	})

	events := emitter.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	if events[0].name != EventContactOffline {
		t.Errorf("event name = %q, want %s", events[0].name, EventContactOffline)
	}
}

func TestDispatcher_HandleClientEvent_ConnectionTypeChanged(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	var pubkey protocol.Pubkey
	d.HandleClientEvent(client.EventConnectionTypeChanged{
		RemotePubkey: pubkey,
		Direct:       false,
	})

	events := emitter.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	if events[0].name != EventContactOnline {
		t.Errorf("event name = %q, want %s", events[0].name, EventContactOnline)
	}

	payload := events[0].data.(ContactOnlinePayload)
	if payload.Direct {
		t.Error("expected Direct = false")
	}
}

func TestDispatcher_HandleClientEvent_IncomingRequest(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	var pubkey protocol.Pubkey
	d.HandleClientEvent(client.EventIncomingRequest{
		RemotePubkey: pubkey,
	})

	events := emitter.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	if events[0].name != EventContactRequest {
		t.Errorf("event name = %q, want %s", events[0].name, EventContactRequest)
	}

	payload := events[0].data.(ContactRequestPayload)
	if payload.Direction != "incoming" {
		t.Errorf("Direction = %q, want incoming", payload.Direction)
	}
}

func TestDispatcher_HandleClientEvent_Error(t *testing.T) {
	emitter := &mockEmitter{}
	d := NewDispatcher(emitter)
	d.Start()

	var pubkey protocol.Pubkey
	d.HandleClientEvent(client.EventError{
		RemotePubkey: pubkey,
		Error:        errors.New("test error"),
	})

	// Error events are logged but not emitted to frontend.
	events := emitter.Events()
	if len(events) != 0 {
		t.Errorf("expected 0 events for error, got %d", len(events))
	}
}

func TestEventTypeName(t *testing.T) {
	tests := []struct {
		event client.Event
		want  string
	}{
		{client.EventConnected{}, "EventConnected"},
		{client.EventDisconnected{}, "EventDisconnected"},
		{client.EventConnectionTypeChanged{}, "EventConnectionTypeChanged"},
		{client.EventIncomingRequest{}, "EventIncomingRequest"},
		{client.EventMessageReceived{}, "EventMessageReceived"},
		{client.EventError{}, "EventError"},
		{client.EventAccessDenied{}, "EventAccessDenied"},
		{client.EventICEProgress{}, "EventICEProgress"},
	}

	for _, tt := range tests {
		got := eventTypeName(tt.event)
		if got != tt.want {
			t.Errorf("eventTypeName(%T) = %q, want %q", tt.event, got, tt.want)
		}
	}
}
