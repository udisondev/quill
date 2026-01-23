package conn

import "errors"

var (
	// Err0RTTDataRejected возвращается когда application data
	// получены в 0-RTT фазе до завершения TLS handshake.
	Err0RTTDataRejected = errors.New("0-RTT application data rejected")

	// ErrHandshakeNotComplete возвращается при попытке выполнить
	// операцию, требующую завершённого TLS handshake.
	ErrHandshakeNotComplete = errors.New("TLS handshake not complete")

	// ErrConnectionClosed возвращается при попытке отправить сообщение
	// через закрытое клиентское соединение.
	ErrConnectionClosed = errors.New("connection closed")

	// ErrNoTLSConnection возвращается когда соединение не использует TLS.
	ErrNoTLSConnection = errors.New("no TLS connection")

	// ErrUnexpectedMessageType возвращается когда получен неожиданный тип WebSocket сообщения.
	ErrUnexpectedMessageType = errors.New("unexpected message type")
)
