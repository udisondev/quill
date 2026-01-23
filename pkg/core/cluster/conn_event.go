package cluster

import (
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	v1 "github.com/quill-im/quill/pkg/core/proto/v1"
)

// ConnEventTimestampWindow — окно валидации timestamp для ConnEvent.
// Защита от replay атак: событие валидно только в пределах ±30 сек.
// Отличается от DefaultTimestampWindow (±5 сек для challenge-response).
const ConnEventTimestampWindow = 30 * time.Second

// SignConnEvent подписывает ConnEvent приватным ключом ноды.
// Устанавливает поле Signature в событии.
//
// Формат данных для подписи:
//
//	type (1 byte) || pubkey (32 bytes) || node_id (variable) || timestamp (8 bytes big-endian)
func SignConnEvent(event *v1.ConnEvent, privateKey ed25519.PrivateKey) error {
	if len(privateKey) != ed25519.PrivateKeySize {
		return fmt.Errorf("invalid private key size: got %d, want %d", len(privateKey), ed25519.PrivateKeySize)
	}
	if len(event.GetPubkey()) != ed25519.PublicKeySize {
		return fmt.Errorf("invalid pubkey size: got %d, want %d", len(event.GetPubkey()), ed25519.PublicKeySize)
	}
	if event.GetNodeId() == "" {
		return errors.New("node_id is required")
	}
	if event.GetType() == v1.ConnEventType_CONN_EVENT_TYPE_UNSPECIFIED {
		return errors.New("event type is required")
	}

	data := buildSignatureData(event)
	event.Signature = ed25519.Sign(privateKey, data)

	return nil
}

// VerifyConnEvent проверяет подпись ConnEvent публичным ключом ноды.
// Возвращает true если подпись валидна.
func VerifyConnEvent(event *v1.ConnEvent, publicKey ed25519.PublicKey) bool {
	if len(publicKey) != ed25519.PublicKeySize {
		return false
	}
	if len(event.GetSignature()) != ed25519.SignatureSize {
		return false
	}
	if len(event.GetPubkey()) != ed25519.PublicKeySize {
		return false
	}
	if event.GetNodeId() == "" {
		return false
	}

	data := buildSignatureData(event)

	return ed25519.Verify(publicKey, data, event.GetSignature())
}

// ValidateConnEventTimestamp проверяет, что timestamp события находится в пределах окна.
// Используется для защиты от replay атак — старые события отклоняются.
func ValidateConnEventTimestamp(timestamp int64, window time.Duration) bool {
	eventTime := time.Unix(timestamp, 0)
	now := time.Now()

	// Событие должно быть в пределах ±window от текущего времени
	return eventTime.After(now.Add(-window)) && eventTime.Before(now.Add(window))
}

// ValidateConnEvent выполняет полную валидацию ConnEvent:
// - Проверяет подпись публичным ключом ноды
// - Проверяет timestamp в пределах окна
func ValidateConnEvent(event *v1.ConnEvent, publicKey ed25519.PublicKey, timestampWindow time.Duration) error {
	if !VerifyConnEvent(event, publicKey) {
		return errors.New("invalid signature")
	}
	if !ValidateConnEventTimestamp(event.GetTimestamp(), timestampWindow) {
		return fmt.Errorf("timestamp out of window: event=%d, window=%v", event.GetTimestamp(), timestampWindow)
	}

	return nil
}

// buildSignatureData собирает данные для подписи ConnEvent.
// Формат: type (1 byte) || pubkey (32 bytes) || node_id (variable) || timestamp (8 bytes big-endian)
func buildSignatureData(event *v1.ConnEvent) []byte {
	nodeIDBytes := []byte(event.GetNodeId())
	// 1 byte type + 32 bytes pubkey + len(nodeID) + 8 bytes timestamp
	data := make([]byte, 1+ed25519.PublicKeySize+len(nodeIDBytes)+8)

	offset := 0

	// Type (1 byte)
	data[offset] = byte(event.GetType())
	offset++

	// Pubkey (32 bytes)
	copy(data[offset:offset+ed25519.PublicKeySize], event.GetPubkey())
	offset += ed25519.PublicKeySize

	// NodeID (variable length)
	copy(data[offset:offset+len(nodeIDBytes)], nodeIDBytes)
	offset += len(nodeIDBytes)

	// Timestamp (8 bytes big-endian)
	binary.BigEndian.PutUint64(data[offset:], uint64(event.GetTimestamp()))

	return data
}

// NewConnEvent создаёт новый ConnEvent с указанными параметрами.
// Timestamp устанавливается автоматически.
// Подпись НЕ устанавливается — используйте SignConnEvent.
func NewConnEvent(eventType v1.ConnEventType, pubkey []byte, nodeID string) *v1.ConnEvent {
	return &v1.ConnEvent{
		Type:      eventType,
		Pubkey:    pubkey,
		NodeId:    nodeID,
		Timestamp: time.Now().Unix(),
	}
}
