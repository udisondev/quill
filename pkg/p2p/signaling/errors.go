package signaling

import (
	"errors"

	"github.com/quill-im/quill/pkg/protocol"
)

var (
	// ErrSDPTooLarge возвращается когда SDP превышает MaxSDPSize.
	ErrSDPTooLarge = errors.New("SDP exceeds maximum size")

	// ErrInvalidFingerprint возвращается когда DTLS fingerprint невалиден.
	ErrInvalidFingerprint = errors.New("invalid DTLS fingerprint")

	// ErrFingerprintMismatch возвращается когда fingerprint в сообщении
	// не совпадает с извлечённым из SDP.
	ErrFingerprintMismatch = errors.New("fingerprint mismatch")

	// ErrInvalidSignature возвращается когда подпись fingerprint невалидна.
	ErrInvalidSignature = errors.New("invalid signature")

	// ErrCandidateLimitExceeded возвращается когда превышен лимит candidates.
	ErrCandidateLimitExceeded = errors.New("candidate limit exceeded")

	// ErrCandidateRateLimited возвращается когда превышен rate limit candidates.
	ErrCandidateRateLimited = errors.New("candidate rate limited")

	// ErrTransportClosed возвращается когда transport закрыт.
	ErrTransportClosed = errors.New("signaling transport closed")

	// ErrNoPubkey возвращается когда pubkey не указан.
	ErrNoPubkey = errors.New("pubkey is required")

	// ErrInvalidPubkeySize re-export из protocol для обратной совместимости.
	ErrInvalidPubkeySize = protocol.ErrInvalidPubkeySize
)
