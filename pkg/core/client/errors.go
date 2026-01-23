package client

import (
	"errors"

	"github.com/quill-im/quill/pkg/core/transport"
)

// Реэкспорт ошибок из transport для удобства.
var (
	ErrConnectionClosed = transport.ErrConnectionClosed
	ErrMessageTooLarge  = transport.ErrMessageTooLarge
)

// Ошибки соединения.
var (
	ErrNotConnected        = errors.New("not connected")
	ErrAlreadyConnected    = errors.New("already connected")
	ErrAuthFailed          = errors.New("authentication failed")
	ErrAllTransportsFailed = errors.New("all transports failed")
	ErrUseIncomeCh         = errors.New("connection in channel mode, use IncomeCh()")
	ErrInvalidMessage      = errors.New("invalid message")
)

// Ошибки валидации challenge.
var (
	ErrInvalidChallengeSize    = errors.New("invalid challenge size")
	ErrInvalidRandomSize       = errors.New("invalid random size")
	ErrInvalidTLSSessionIDSize = errors.New("invalid TLS session ID size")
	ErrInvalidChallengeIDSize  = errors.New("invalid challenge ID size")
	ErrTimestampExpired        = errors.New("challenge timestamp expired")
	ErrInvalidPrivateKey       = errors.New("invalid private key")
)
