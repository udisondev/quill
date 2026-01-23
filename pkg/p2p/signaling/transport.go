package signaling

import (
	"context"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/protocol"
)

// Transport определяет интерфейс для WebRTC signaling через ядро Quill.
//
// Реализация должна:
//   - Отправлять signaling сообщения через Envelope с правильным типом
//   - Диспетчеризовать входящие сообщения по зарегистрированным callbacks
//   - Валидировать подписи для Offer/Answer
//   - Применять rate limiting для ICE candidates
type Transport interface {
	// SendOffer отправляет подписанный SDP offer.
	// Offer должен содержать подпись DTLS fingerprint.
	SendOffer(ctx context.Context, toPubkey protocol.Pubkey, offer *SignedOffer) error

	// SendAnswer отправляет подписанный SDP answer.
	// Answer должен содержать подпись DTLS fingerprint.
	SendAnswer(ctx context.Context, toPubkey protocol.Pubkey, answer *SignedAnswer) error

	// SendCandidate отправляет ICE candidate.
	// Подлежит rate limiting (CandidateRateLimit/sec).
	SendCandidate(ctx context.Context, toPubkey protocol.Pubkey, candidate *ICECandidate) error

	// OnOffer регистрирует callback для входящих offer.
	// Callback вызывается после успешной верификации подписи.
	// fromPubkey — authenticated pubkey отправителя из Envelope.
	OnOffer(fn func(fromPubkey protocol.Pubkey, offer *SignedOffer))

	// OnAnswer регистрирует callback для входящих answer.
	// Callback вызывается после успешной верификации подписи.
	OnAnswer(fn func(fromPubkey protocol.Pubkey, answer *SignedAnswer))

	// OnCandidate регистрирует callback для входящих ICE candidates.
	// Подлежит rate limiting на стороне получателя.
	OnCandidate(fn func(fromPubkey protocol.Pubkey, candidate *ICECandidate))

	// Start запускает обработку входящих сообщений.
	// Должен вызываться после регистрации всех callbacks.
	Start(ctx context.Context) error

	// Close останавливает transport и освобождает ресурсы.
	Close() error
}

// MessageSender интерфейс для отправки сообщений через ядро.
// Абстрагирует client.Connection для тестирования.
type MessageSender interface {
	// Send отправляет Envelope.
	Send(ctx context.Context, env *pb.Envelope) error
}

// MessageReceiver интерфейс для получения сообщений от ядра.
// Абстрагирует client.Connection для тестирования.
type MessageReceiver interface {
	// IncomeCh возвращает канал входящих сообщений.
	IncomeCh() <-chan *pb.Envelope
}

// MessageTransport комбинирует отправку и получение сообщений.
type MessageTransport interface {
	MessageSender
	MessageReceiver
}
