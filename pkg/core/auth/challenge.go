package auth

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/quill-im/quill/pkg/challenge"
	pb "github.com/quill-im/quill/pkg/core/proto/v1"
)

// ChallengeBytes формирует байты challenge для подписи.
// Порядок: random || tls_session_id || timestamp || challenge_id
func ChallengeBytes(c *pb.Challenge) []byte {
	buf := make([]byte, challenge.TotalSize)

	offset := 0

	// random (32 bytes)
	copy(buf[offset:offset+challenge.RandomSize], c.GetRandom())
	offset += challenge.RandomSize

	// tls_session_id (32 bytes)
	copy(buf[offset:offset+challenge.TLSSessionIDSize], c.GetTlsSessionId())
	offset += challenge.TLSSessionIDSize

	// timestamp (8 bytes, big-endian)
	binary.BigEndian.PutUint64(buf[offset:offset+challenge.TimestampSize], uint64(c.GetTimestamp()))
	offset += challenge.TimestampSize

	// challenge_id (8 bytes)
	copy(buf[offset:offset+challenge.IDSize], c.GetChallengeId())

	return buf
}

// GenerateChallenge создаёт новый challenge с указанным TLS session ID.
// tlsSessionID должен быть размером challenge.TLSSessionIDSize байт.
func GenerateChallenge(tlsSessionID []byte) (*pb.Challenge, error) {
	// Валидация размера TLS session ID
	if len(tlsSessionID) != challenge.TLSSessionIDSize {
		return nil, fmt.Errorf("invalid tls_session_id size: got %d, want %d",
			len(tlsSessionID), challenge.TLSSessionIDSize)
	}

	random := make([]byte, challenge.RandomSize)
	if _, err := rand.Read(random); err != nil {
		return nil, fmt.Errorf("generate random: %w", err)
	}

	challengeID := make([]byte, challenge.IDSize)
	if _, err := rand.Read(challengeID); err != nil {
		return nil, fmt.Errorf("generate challenge_id: %w", err)
	}

	return &pb.Challenge{
		Random:       random,
		TlsSessionId: tlsSessionID,
		Timestamp:    time.Now().Unix(),
		ChallengeId:  challengeID,
	}, nil
}

// ExtractChallengeID извлекает ChallengeID из challenge.
func ExtractChallengeID(c *pb.Challenge) ChallengeID {
	var id ChallengeID
	copy(id[:], c.GetChallengeId())
	return id
}

// ValidateTimestamp проверяет, что timestamp в допустимом окне.
func ValidateTimestamp(challengeTimestamp int64, window time.Duration) bool {
	now := time.Now().Unix()
	diff := now - challengeTimestamp

	windowSec := int64(window.Seconds())
	return diff >= -windowSec && diff <= windowSec
}
