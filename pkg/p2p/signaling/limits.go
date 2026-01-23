package signaling

import (
	"time"

	"github.com/quill-im/quill/pkg/protocol"
)

const (
	// MaxSDPSize максимальный размер SDP в байтах.
	// 64KB достаточно для сложных SDP с множеством media sections.
	MaxSDPSize = 64 * 1024

	// MaxCandidatesPerPeer максимальное количество ICE candidates на одно соединение.
	// 50 покрывает сложные NAT сценарии (STUN/TURN + relay).
	MaxCandidatesPerPeer = 50

	// CandidateRateLimit максимум candidates в секунду от одного peer.
	// 10/sec предотвращает flooding без влияния на UX.
	CandidateRateLimit = 10

	// SignalingTimeout таймаут на весь signaling процесс.
	SignalingTimeout = 30 * time.Second

	// FingerprintSize размер DTLS fingerprint SHA-256 в байтах.
	FingerprintSize = 32

	// SignatureSize размер ed25519 подписи в байтах.
	SignatureSize = 64

	// PubkeySize размер ed25519 public key в байтах.
	// Re-export из protocol.
	PubkeySize = protocol.PubkeySize
)
