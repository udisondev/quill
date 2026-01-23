package p2p

import "errors"

var (
	// ErrPeerConnectionClosed возвращается когда соединение закрыто.
	ErrPeerConnectionClosed = errors.New("peer connection closed")

	// ErrICEFailed возвращается когда ICE соединение не удалось установить.
	ErrICEFailed = errors.New("ICE connection failed")

	// ErrICETimeout возвращается когда истёк таймаут ICE соединения.
	ErrICETimeout = errors.New("ICE connection timeout")

	// ErrFingerprintMismatch возвращается когда remote fingerprint не совпадает.
	ErrFingerprintMismatch = errors.New("remote fingerprint mismatch")

	// ErrAccessDenied возвращается когда соединение отклонено access control.
	ErrAccessDenied = errors.New("access denied")

	// ErrInvalidState возвращается когда операция невозможна в текущем состоянии.
	ErrInvalidState = errors.New("invalid connection state")

	// ErrDataChannelNotReady возвращается когда data channel не готов.
	ErrDataChannelNotReady = errors.New("data channel not ready")

	// ErrAlreadyConnecting возвращается при повторной попытке подключения.
	ErrAlreadyConnecting = errors.New("already connecting")

	// ErrAlreadyConnected возвращается когда соединение уже установлено.
	ErrAlreadyConnected = errors.New("already connected")

	// ErrNilSignaling возвращается когда signaling transport не задан.
	ErrNilSignaling = errors.New("signaling transport is nil")

	// ErrNilPrivateKey возвращается когда private key не задан.
	ErrNilPrivateKey = errors.New("private key is nil")

	// ErrPeerNotFound возвращается когда peer не найден.
	ErrPeerNotFound = errors.New("peer not found")
)
