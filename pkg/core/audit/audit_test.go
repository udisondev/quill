package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestLogger_Log(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)

	event := Event{
		Type:   EventAuthSuccess,
		Result: ResultSuccess,
		Actor:  "abc123",
	}

	if err := logger.Log(event); err != nil {
		t.Fatalf("Log() error: %v", err)
	}

	// Проверяем JSON
	var decoded Event
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if decoded.Type != EventAuthSuccess {
		t.Errorf("Type = %q, want %q", decoded.Type, EventAuthSuccess)
	}
	if decoded.Result != ResultSuccess {
		t.Errorf("Result = %q, want %q", decoded.Result, ResultSuccess)
	}
	if decoded.Actor != "abc123" {
		t.Errorf("Actor = %q, want %q", decoded.Actor, "abc123")
	}
	if decoded.Timestamp.IsZero() {
		t.Error("Timestamp should be set")
	}
}

func TestLogger_Log_WithNodeID(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, WithNodeID("node-1"))

	event := Event{
		Type:   EventAuthSuccess,
		Result: ResultSuccess,
	}

	if err := logger.Log(event); err != nil {
		t.Fatalf("Log() error: %v", err)
	}

	var decoded Event
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	nodeID, ok := decoded.Details["node_id"]
	if !ok {
		t.Error("node_id should be in details")
	}
	if nodeID != "node-1" {
		t.Errorf("node_id = %q, want %q", nodeID, "node-1")
	}
}

func TestLogger_LogAuthSuccess(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)

	ip := netip.MustParseAddr("192.168.1.1")
	logger.LogAuthSuccess("pubkey123", ip)

	var event Event
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if event.Type != EventAuthSuccess {
		t.Errorf("Type = %q, want %q", event.Type, EventAuthSuccess)
	}
	if event.Actor != "pubkey123" {
		t.Errorf("Actor = %q, want %q", event.Actor, "pubkey123")
	}
	if event.ActorIP != "192.168.1.1" {
		t.Errorf("ActorIP = %q, want %q", event.ActorIP, "192.168.1.1")
	}
}

func TestLogger_LogAuthFailure(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)

	ip := netip.MustParseAddr("10.0.0.1")
	logger.LogAuthFailure(ip, "invalid signature")

	var event Event
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if event.Type != EventAuthFailure {
		t.Errorf("Type = %q, want %q", event.Type, EventAuthFailure)
	}
	if event.Result != ResultFailure {
		t.Errorf("Result = %q, want %q", event.Result, ResultFailure)
	}
	if event.Reason != "invalid signature" {
		t.Errorf("Reason = %q, want %q", event.Reason, "invalid signature")
	}
}

func TestLogger_LogRateLimitIP(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)

	ip := netip.MustParseAddr("10.0.0.1")
	logger.LogRateLimitIP(ip)

	var event Event
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if event.Type != EventRateLimitIP {
		t.Errorf("Type = %q, want %q", event.Type, EventRateLimitIP)
	}
	if event.Result != ResultDenied {
		t.Errorf("Result = %q, want %q", event.Result, ResultDenied)
	}
}

func TestLogger_LogConnOpen(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)

	ip := netip.MustParseAddr("192.168.1.100")
	logger.LogConnOpen("pubkey456", ip)

	var event Event
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if event.Type != EventConnOpen {
		t.Errorf("Type = %q, want %q", event.Type, EventConnOpen)
	}
}

func TestLogger_LogConnClose(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)

	ip := netip.MustParseAddr("192.168.1.100")
	logger.LogConnClose("pubkey456", ip, "client disconnect")

	var event Event
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if event.Type != EventConnClose {
		t.Errorf("Type = %q, want %q", event.Type, EventConnClose)
	}
	if event.Reason != "client disconnect" {
		t.Errorf("Reason = %q, want %q", event.Reason, "client disconnect")
	}
}

func TestLogger_LogCertReload(t *testing.T) {
	tests := []struct {
		name    string
		success bool
		want    Result
	}{
		{"success", true, ResultSuccess},
		{"failure", false, ResultFailure},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := NewLogger(&buf)

			logger.LogCertReload(tt.success, map[string]any{"cert": "node.pem"})

			var event Event
			if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
				t.Fatalf("unmarshal error: %v", err)
			}

			if event.Result != tt.want {
				t.Errorf("Result = %q, want %q", event.Result, tt.want)
			}
		})
	}
}

func TestLogger_LogNodeJoin(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)

	ip := netip.MustParseAddr("10.0.0.5")
	logger.LogNodeJoin("node-2", ip)

	var event Event
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if event.Type != EventNodeJoin {
		t.Errorf("Type = %q, want %q", event.Type, EventNodeJoin)
	}
	if event.Actor != "node-2" {
		t.Errorf("Actor = %q, want %q", event.Actor, "node-2")
	}
}

func TestLogger_LogNodeLeave(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)

	logger.LogNodeLeave("node-3", "timeout")

	var event Event
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if event.Type != EventNodeLeave {
		t.Errorf("Type = %q, want %q", event.Type, EventNodeLeave)
	}
	if event.Reason != "timeout" {
		t.Errorf("Reason = %q, want %q", event.Reason, "timeout")
	}
}

func TestLogger_Timestamp(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)

	before := time.Now().UTC()
	if err := logger.Log(Event{Type: EventAuthSuccess}); err != nil {
		t.Fatal(err)
	}
	after := time.Now().UTC()

	var event Event
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatal(err)
	}

	if event.Timestamp.Before(before) || event.Timestamp.After(after) {
		t.Errorf("Timestamp %v not in range [%v, %v]", event.Timestamp, before, after)
	}
}

func TestLogger_CustomTimestamp(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)

	customTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)

	if err := logger.Log(Event{
		Type:      EventAuthSuccess,
		Timestamp: customTime,
	}); err != nil {
		t.Fatal(err)
	}

	var event Event
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatal(err)
	}

	if !event.Timestamp.Equal(customTime) {
		t.Errorf("Timestamp = %v, want %v", event.Timestamp, customTime)
	}
}

func TestSlogHandler_Handle(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)
	handler := NewSlogHandler(logger)
	slogger := slog.New(handler)

	slogger.Warn(string(EventAuthFailure),
		slog.String("actor", "user1"),
		slog.String("actor_ip", "10.0.0.1"),
		slog.String("reason", "bad password"),
		slog.String("result", string(ResultFailure)),
	)

	var event Event
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if event.Type != EventAuthFailure {
		t.Errorf("Type = %q, want %q", event.Type, EventAuthFailure)
	}
	if event.Actor != "user1" {
		t.Errorf("Actor = %q, want %q", event.Actor, "user1")
	}
	if event.ActorIP != "10.0.0.1" {
		t.Errorf("ActorIP = %q, want %q", event.ActorIP, "10.0.0.1")
	}
	if event.Reason != "bad password" {
		t.Errorf("Reason = %q, want %q", event.Reason, "bad password")
	}
	if event.Result != ResultFailure {
		t.Errorf("Result = %q, want %q", event.Result, ResultFailure)
	}
}

func TestSlogHandler_Enabled(t *testing.T) {
	handler := NewSlogHandler(nil)

	tests := []struct {
		level slog.Level
		want  bool
	}{
		{slog.LevelDebug, false},
		{slog.LevelInfo, false},
		{slog.LevelWarn, true},
		{slog.LevelError, true},
	}

	for _, tt := range tests {
		t.Run(tt.level.String(), func(t *testing.T) {
			if got := handler.Enabled(context.Background(), tt.level); got != tt.want {
				t.Errorf("Enabled(%v) = %v, want %v", tt.level, got, tt.want)
			}
		})
	}
}

func TestSlogHandler_WithAttrs(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)
	handler := NewSlogHandler(logger)

	handlerWithAttrs := handler.WithAttrs([]slog.Attr{
		slog.String("service", "quill"),
	})

	slogger := slog.New(handlerWithAttrs)
	slogger.Warn(string(EventAuthSuccess))

	var event Event
	if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	service, ok := event.Details["service"]
	if !ok {
		t.Error("service should be in details")
	}
	if service != "quill" {
		t.Errorf("service = %q, want %q", service, "quill")
	}
}

func TestNopLogger(t *testing.T) {
	var nop NopLogger

	// Не должно паниковать
	if err := nop.Log(Event{}); err != nil {
		t.Errorf("Log() error: %v", err)
	}
	nop.LogAuthSuccess("", netip.Addr{})
	nop.LogAuthFailure(netip.Addr{}, "")
}

func TestNewLogger_NilWriter_Panics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("NewLogger(nil) should panic")
		}
	}()

	NewLogger(nil)
}

func TestEventTypes(t *testing.T) {
	// Проверяем что все типы событий имеют правильный формат
	types := []EventType{
		EventAuthSuccess,
		EventAuthFailure,
		EventAuthChallenge,
		EventRateLimitIP,
		EventRateLimitNode,
		EventConnOpen,
		EventConnClose,
		EventCertReload,
		EventCertExpiring,
		EventNodeJoin,
		EventNodeLeave,
		EventMessageRouted,
		EventMessageDropped,
	}

	for _, et := range types {
		if !strings.Contains(string(et), ".") {
			t.Errorf("EventType %q should contain '.'", et)
		}
	}
}

func TestResults(t *testing.T) {
	results := []Result{
		ResultSuccess,
		ResultFailure,
		ResultDenied,
	}

	for _, r := range results {
		if r == "" {
			t.Error("Result should not be empty")
		}
	}
}
