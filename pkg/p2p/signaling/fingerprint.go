package signaling

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/protocol"
)

// fingerprintRegex извлекает DTLS fingerprint из SDP.
// Формат: a=fingerprint:sha-256 XX:XX:XX:... (32 байта = 64 hex символа + 31 двоеточие)
var fingerprintRegex = regexp.MustCompile(`a=fingerprint:sha-256\s+([0-9A-Fa-f:]+)`)

// ExtractFingerprint извлекает DTLS fingerprint из SDP.
// Возвращает raw binary (32 bytes), не hex строку.
func ExtractFingerprint(sdp string) ([]byte, error) {
	matches := fingerprintRegex.FindStringSubmatch(sdp)
	if len(matches) < 2 {
		return nil, fmt.Errorf("%w: fingerprint not found in SDP", ErrInvalidFingerprint)
	}

	// Удаляем двоеточия: XX:XX:XX -> XXXXXX
	hexStr := strings.ReplaceAll(matches[1], ":", "")

	fingerprint, err := hex.DecodeString(hexStr)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid hex encoding: %v", ErrInvalidFingerprint, err)
	}

	if len(fingerprint) != FingerprintSize {
		return nil, fmt.Errorf("%w: got %d bytes, want %d", ErrInvalidFingerprint, len(fingerprint), FingerprintSize)
	}

	return fingerprint, nil
}

// SignFingerprint подписывает DTLS fingerprint ed25519 ключом.
func SignFingerprint(fingerprint []byte, privateKey ed25519.PrivateKey) ([]byte, error) {
	if len(fingerprint) != FingerprintSize {
		return nil, fmt.Errorf("%w: got %d bytes, want %d", ErrInvalidFingerprint, len(fingerprint), FingerprintSize)
	}

	signature := ed25519.Sign(privateKey, fingerprint)
	return signature, nil
}

// VerifyFingerprint верифицирует подпись DTLS fingerprint.
func VerifyFingerprint(fingerprint, signature []byte, pubkey protocol.Pubkey) error {
	if len(fingerprint) != FingerprintSize {
		return fmt.Errorf("%w: got %d bytes, want %d", ErrInvalidFingerprint, len(fingerprint), FingerprintSize)
	}

	if len(signature) != SignatureSize {
		return fmt.Errorf("%w: invalid signature size: got %d, want %d", ErrInvalidSignature, len(signature), SignatureSize)
	}

	if !ed25519.Verify(pubkey.Ed25519(), fingerprint, signature) {
		return ErrInvalidSignature
	}

	return nil
}

// ValidateSignedOffer валидирует SignedOffer:
// 1. Размер SDP не превышает лимит
// 2. Fingerprint в сообщении совпадает с извлечённым из SDP
// 3. Подпись валидна.
func ValidateSignedOffer(offer *SignedOffer, fromPubkey protocol.Pubkey) error {
	if offer == nil || offer.SignedOffer == nil {
		return fmt.Errorf("%w: offer is nil", ErrInvalidFingerprint)
	}

	// Проверяем размер SDP
	if len(offer.SDP()) > MaxSDPSize {
		return ErrSDPTooLarge
	}

	// Извлекаем fingerprint из SDP
	extractedFP, err := ExtractFingerprint(offer.SDP())
	if err != nil {
		return fmt.Errorf("extract fingerprint: %w", err)
	}

	// Сравниваем с fingerprint в сообщении
	if !fingerprintsEqual(extractedFP, offer.Fingerprint()) {
		return ErrFingerprintMismatch
	}

	// Верифицируем подпись
	if err := VerifyFingerprint(offer.Fingerprint(), offer.Sig(), fromPubkey); err != nil {
		return fmt.Errorf("verify signature: %w", err)
	}

	return nil
}

// ValidateSignedAnswer валидирует SignedAnswer аналогично ValidateSignedOffer.
func ValidateSignedAnswer(answer *SignedAnswer, fromPubkey protocol.Pubkey) error {
	if answer == nil || answer.SignedAnswer == nil {
		return fmt.Errorf("%w: answer is nil", ErrInvalidFingerprint)
	}

	// Проверяем размер SDP
	if len(answer.SDP()) > MaxSDPSize {
		return ErrSDPTooLarge
	}

	// Извлекаем fingerprint из SDP
	extractedFP, err := ExtractFingerprint(answer.SDP())
	if err != nil {
		return fmt.Errorf("extract fingerprint: %w", err)
	}

	// Сравниваем с fingerprint в сообщении
	if !fingerprintsEqual(extractedFP, answer.Fingerprint()) {
		return ErrFingerprintMismatch
	}

	// Верифицируем подпись
	if err := VerifyFingerprint(answer.Fingerprint(), answer.Sig(), fromPubkey); err != nil {
		return fmt.Errorf("verify signature: %w", err)
	}

	return nil
}

// fingerprintsEqual сравнивает два fingerprint в constant time.
func fingerprintsEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

// CreateSignedOffer создаёт SignedOffer из SDP и приватного ключа.
func CreateSignedOffer(sdp string, privateKey ed25519.PrivateKey) (*SignedOffer, error) {
	if len(sdp) > MaxSDPSize {
		return nil, ErrSDPTooLarge
	}

	fingerprint, err := ExtractFingerprint(sdp)
	if err != nil {
		return nil, fmt.Errorf("extract fingerprint: %w", err)
	}

	signature, err := SignFingerprint(fingerprint, privateKey)
	if err != nil {
		return nil, fmt.Errorf("sign fingerprint: %w", err)
	}

	return &SignedOffer{
		SignedOffer: &pb.SignedOffer{
			Sdp:             sdp,
			DtlsFingerprint: fingerprint,
			Signature:       signature,
		},
	}, nil
}

// CreateSignedAnswer создаёт SignedAnswer из SDP и приватного ключа.
func CreateSignedAnswer(sdp string, privateKey ed25519.PrivateKey) (*SignedAnswer, error) {
	if len(sdp) > MaxSDPSize {
		return nil, ErrSDPTooLarge
	}

	fingerprint, err := ExtractFingerprint(sdp)
	if err != nil {
		return nil, fmt.Errorf("extract fingerprint: %w", err)
	}

	signature, err := SignFingerprint(fingerprint, privateKey)
	if err != nil {
		return nil, fmt.Errorf("sign fingerprint: %w", err)
	}

	return &SignedAnswer{
		SignedAnswer: &pb.SignedAnswer{
			Sdp:             sdp,
			DtlsFingerprint: fingerprint,
			Signature:       signature,
		},
	}, nil
}
