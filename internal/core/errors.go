package core

import "errors"

var (
	// Err0RTTDataRejected возвращается когда application data
	// получены в 0-RTT фазе до завершения TLS handshake.
	Err0RTTDataRejected = errors.New("0-RTT application data rejected")

	// ErrHandshakeNotComplete возвращается при попытке выполнить
	// операцию, требующую завершённого TLS handshake.
	ErrHandshakeNotComplete = errors.New("TLS handshake not complete")

	// ErrRecipientNotFound возвращается когда pubkey получателя
	// не найден в connMap (клиент не подключён к кластеру).
	ErrRecipientNotFound = errors.New("recipient not found")

	// ErrTargetNodeUnavailable возвращается когда целевая нода недоступна.
	// Клиент должен ретраить через другую ноду.
	ErrTargetNodeUnavailable = errors.New("target node unavailable")

	// ErrUnknownNode возвращается когда нода-источник события неизвестна.
	ErrUnknownNode = errors.New("unknown node")

	// ErrInvalidSignature возвращается когда подпись события невалидна.
	ErrInvalidSignature = errors.New("invalid signature")

	// ErrTimestampOutOfWindow возвращается когда timestamp события
	// находится за пределами допустимого окна.
	ErrTimestampOutOfWindow = errors.New("timestamp out of window")

	// ErrRateLimitExceeded возвращается когда превышен rate limit.
	ErrRateLimitExceeded = errors.New("rate limit exceeded")

	// ErrSenderClosed возвращается когда NodeSender закрыт.
	ErrSenderClosed = errors.New("node sender closed")

	// ErrConnectionClosed возвращается при попытке отправить сообщение
	// через закрытое клиентское соединение.
	ErrConnectionClosed = errors.New("connection closed")

	// ErrNoTLSConnection возвращается когда соединение не использует TLS.
	ErrNoTLSConnection = errors.New("no TLS connection")
)
