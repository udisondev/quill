// Package audit предоставляет структурированное логирование security событий.
//
// Audit log предназначен для:
// - Отслеживания security-значимых действий
// - Интеграции с SIEM системами
// - Compliance требований
package audit

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/netip"
	"sync"
	"time"
)

// EventType определяет тип audit события.
type EventType string

const (
	// Authentication events
	EventAuthSuccess     EventType = "auth.success"
	EventAuthFailure     EventType = "auth.failure"
	EventAuthChallenge   EventType = "auth.challenge"

	// Rate limiting events
	EventRateLimitIP     EventType = "ratelimit.ip"
	EventRateLimitNode   EventType = "ratelimit.node"

	// Connection events
	EventConnOpen        EventType = "conn.open"
	EventConnClose       EventType = "conn.close"

	// Certificate events
	EventCertReload      EventType = "cert.reload"
	EventCertExpiring    EventType = "cert.expiring"

	// Cluster events
	EventNodeJoin        EventType = "cluster.node_join"
	EventNodeLeave       EventType = "cluster.node_leave"

	// Message events
	EventMessageRouted   EventType = "message.routed"
	EventMessageDropped  EventType = "message.dropped"
)

// Result определяет результат операции.
type Result string

const (
	ResultSuccess Result = "success"
	ResultFailure Result = "failure"
	ResultDenied  Result = "denied"
)

// Event представляет audit событие.
type Event struct {
	// Timestamp — время события в UTC.
	Timestamp time.Time `json:"timestamp"`

	// Type — тип события.
	Type EventType `json:"type"`

	// Result — результат операции.
	Result Result `json:"result"`

	// Actor — идентификатор актора (pubkey hex, node ID).
	Actor string `json:"actor,omitempty"`

	// ActorIP — IP адрес актора.
	ActorIP string `json:"actor_ip,omitempty"`

	// Target — цель операции (pubkey получателя, node ID).
	Target string `json:"target,omitempty"`

	// Reason — причина (для failures).
	Reason string `json:"reason,omitempty"`

	// Details — дополнительные детали.
	Details map[string]any `json:"details,omitempty"`
}

// Logger записывает audit события.
type Logger struct {
	mu      sync.Mutex
	writer  io.Writer
	encoder *json.Encoder
	nodeID  string
}

// Option настраивает Logger.
type Option func(*Logger)

// WithNodeID устанавливает ID ноды для всех событий.
func WithNodeID(nodeID string) Option {
	return func(l *Logger) {
		l.nodeID = nodeID
	}
}

// NewLogger создаёт новый audit logger.
//
// writer — куда писать события (файл, stdout, сеть).
// Каждое событие записывается как JSON строка.
// Паникует если writer == nil.
func NewLogger(writer io.Writer, opts ...Option) *Logger {
	if writer == nil {
		panic("audit: writer is nil")
	}

	l := &Logger{
		writer:  writer,
		encoder: json.NewEncoder(writer),
	}

	for _, opt := range opts {
		opt(l)
	}

	return l
}

// Log записывает audit событие.
func (l *Logger) Log(event Event) error {
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}

	// Добавляем node_id в details если установлен
	if l.nodeID != "" {
		if event.Details == nil {
			event.Details = make(map[string]any)
		}
		event.Details["node_id"] = l.nodeID
	}

	l.mu.Lock()
	err := l.encoder.Encode(event)
	l.mu.Unlock()

	return err
}

// LogAuthSuccess записывает успешную аутентификацию.
func (l *Logger) LogAuthSuccess(pubkeyHex string, ip netip.Addr) {
	if err := l.Log(Event{
		Type:    EventAuthSuccess,
		Result:  ResultSuccess,
		Actor:   pubkeyHex,
		ActorIP: ip.String(),
	}); err != nil {
		slog.Error("audit log failed", slog.String("event", string(EventAuthSuccess)), slog.String("error", err.Error()))
	}
}

// LogAuthFailure записывает неудачную аутентификацию.
func (l *Logger) LogAuthFailure(ip netip.Addr, reason string) {
	if err := l.Log(Event{
		Type:    EventAuthFailure,
		Result:  ResultFailure,
		ActorIP: ip.String(),
		Reason:  reason,
	}); err != nil {
		slog.Error("audit log failed", slog.String("event", string(EventAuthFailure)), slog.String("error", err.Error()))
	}
}

// LogRateLimitIP записывает превышение rate limit по IP.
func (l *Logger) LogRateLimitIP(ip netip.Addr) {
	if err := l.Log(Event{
		Type:    EventRateLimitIP,
		Result:  ResultDenied,
		ActorIP: ip.String(),
		Reason:  "rate limit exceeded",
	}); err != nil {
		slog.Error("audit log failed", slog.String("event", string(EventRateLimitIP)), slog.String("error", err.Error()))
	}
}

// LogRateLimitNode записывает превышение rate limit ноды.
func (l *Logger) LogRateLimitNode(nodeID string) {
	if err := l.Log(Event{
		Type:   EventRateLimitNode,
		Result: ResultDenied,
		Actor:  nodeID,
		Reason: "rate limit exceeded",
	}); err != nil {
		slog.Error("audit log failed", slog.String("event", string(EventRateLimitNode)), slog.String("error", err.Error()))
	}
}

// LogConnOpen записывает открытие соединения.
func (l *Logger) LogConnOpen(pubkeyHex string, ip netip.Addr) {
	if err := l.Log(Event{
		Type:    EventConnOpen,
		Result:  ResultSuccess,
		Actor:   pubkeyHex,
		ActorIP: ip.String(),
	}); err != nil {
		slog.Error("audit log failed", slog.String("event", string(EventConnOpen)), slog.String("error", err.Error()))
	}
}

// LogConnClose записывает закрытие соединения.
func (l *Logger) LogConnClose(pubkeyHex string, ip netip.Addr, reason string) {
	if err := l.Log(Event{
		Type:    EventConnClose,
		Result:  ResultSuccess,
		Actor:   pubkeyHex,
		ActorIP: ip.String(),
		Reason:  reason,
	}); err != nil {
		slog.Error("audit log failed", slog.String("event", string(EventConnClose)), slog.String("error", err.Error()))
	}
}

// LogCertReload записывает перезагрузку сертификатов.
func (l *Logger) LogCertReload(success bool, details map[string]any) {
	result := ResultSuccess
	if !success {
		result = ResultFailure
	}

	if err := l.Log(Event{
		Type:    EventCertReload,
		Result:  result,
		Details: details,
	}); err != nil {
		slog.Error("audit log failed", slog.String("event", string(EventCertReload)), slog.String("error", err.Error()))
	}
}

// LogNodeJoin записывает присоединение ноды к кластеру.
func (l *Logger) LogNodeJoin(nodeID string, ip netip.Addr) {
	if err := l.Log(Event{
		Type:    EventNodeJoin,
		Result:  ResultSuccess,
		Actor:   nodeID,
		ActorIP: ip.String(),
	}); err != nil {
		slog.Error("audit log failed", slog.String("event", string(EventNodeJoin)), slog.String("error", err.Error()))
	}
}

// LogNodeLeave записывает выход ноды из кластера.
func (l *Logger) LogNodeLeave(nodeID string, reason string) {
	if err := l.Log(Event{
		Type:   EventNodeLeave,
		Result: ResultSuccess,
		Actor:  nodeID,
		Reason: reason,
	}); err != nil {
		slog.Error("audit log failed", slog.String("event", string(EventNodeLeave)), slog.String("error", err.Error()))
	}
}

// SlogHandler — slog.Handler для audit событий.
// Позволяет использовать стандартный slog API для audit логов.
type SlogHandler struct {
	logger *Logger
	attrs  []slog.Attr
	groups []string
}

// NewSlogHandler создаёт slog handler для audit логов.
func NewSlogHandler(logger *Logger) *SlogHandler {
	return &SlogHandler{logger: logger}
}

// Enabled возвращает true для Warn и выше (audit события).
func (h *SlogHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn
}

// Handle обрабатывает slog Record и записывает как audit event.
func (h *SlogHandler) Handle(_ context.Context, r slog.Record) error {
	event := Event{
		Timestamp: r.Time.UTC(),
		Type:      EventType(r.Message),
		Result:    ResultSuccess,
		Details:   make(map[string]any),
	}

	// Собираем атрибуты
	r.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "actor":
			event.Actor = a.Value.String()
		case "actor_ip":
			event.ActorIP = a.Value.String()
		case "target":
			event.Target = a.Value.String()
		case "reason":
			event.Reason = a.Value.String()
		case "result":
			event.Result = Result(a.Value.String())
		default:
			event.Details[a.Key] = a.Value.Any()
		}
		return true
	})

	// Добавляем предыдущие attrs
	for _, a := range h.attrs {
		event.Details[a.Key] = a.Value.Any()
	}

	return h.logger.Log(event)
}

// WithAttrs возвращает новый handler с дополнительными атрибутами.
func (h *SlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	newAttrs := make([]slog.Attr, len(h.attrs)+len(attrs))
	copy(newAttrs, h.attrs)
	copy(newAttrs[len(h.attrs):], attrs)

	return &SlogHandler{
		logger: h.logger,
		attrs:  newAttrs,
		groups: h.groups,
	}
}

// WithGroup возвращает handler с группой.
func (h *SlogHandler) WithGroup(name string) slog.Handler {
	newGroups := make([]string, len(h.groups)+1)
	copy(newGroups, h.groups)
	newGroups[len(h.groups)] = name

	return &SlogHandler{
		logger: h.logger,
		attrs:  h.attrs,
		groups: newGroups,
	}
}

// NopLogger — no-op audit logger.
type NopLogger struct{}

// Log — no-op.
func (NopLogger) Log(Event) error { return nil }

// LogAuthSuccess — no-op.
func (NopLogger) LogAuthSuccess(string, netip.Addr) {}

// LogAuthFailure — no-op.
func (NopLogger) LogAuthFailure(netip.Addr, string) {}

// AuditLogger интерфейс для audit логирования.
type AuditLogger interface {
	Log(event Event) error
	LogAuthSuccess(pubkeyHex string, ip netip.Addr)
	LogAuthFailure(ip netip.Addr, reason string)
}

// Compile-time checks.
var (
	_ AuditLogger  = (*Logger)(nil)
	_ AuditLogger  = NopLogger{}
	_ slog.Handler = (*SlogHandler)(nil)
)
