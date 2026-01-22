package core

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	"github.com/quill-im/quill/pkg/challenge"
	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

func TestChallengeBytes(t *testing.T) {
	random := make([]byte, challenge.RandomSize)
	for i := range random {
		random[i] = byte(i)
	}

	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	for i := range tlsSessionID {
		tlsSessionID[i] = byte(i + 100)
	}

	challengeID := make([]byte, challenge.IDSize)
	for i := range challengeID {
		challengeID[i] = byte(i + 200)
	}

	timestamp := int64(1705920000)

	chlng := &pb.Challenge{
		Random:       random,
		TlsSessionId: tlsSessionID,
		Timestamp:    timestamp,
		ChallengeId:  challengeID,
	}

	result := ChallengeBytes(chlng)

	// Проверяем длину
	if len(result) != challenge.TotalSize {
		t.Errorf("ChallengeBytes() len = %d, want %d", len(result), challenge.TotalSize)
	}

	// Проверяем random (первые 32 байта)
	if !bytes.Equal(result[0:32], random) {
		t.Error("random bytes mismatch")
	}

	// Проверяем tls_session_id (байты 32-64)
	if !bytes.Equal(result[32:64], tlsSessionID) {
		t.Error("tls_session_id bytes mismatch")
	}

	// Проверяем timestamp (байты 64-72)
	gotTimestamp := int64(binary.BigEndian.Uint64(result[64:72]))
	if gotTimestamp != timestamp {
		t.Errorf("timestamp = %d, want %d", gotTimestamp, timestamp)
	}

	// Проверяем challenge_id (байты 72-80)
	if !bytes.Equal(result[72:80], challengeID) {
		t.Error("challenge_id bytes mismatch")
	}
}

func TestGenerateChallenge(t *testing.T) {
	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	for i := range tlsSessionID {
		tlsSessionID[i] = byte(i)
	}

	chlng, err := GenerateChallenge(tlsSessionID)
	if err != nil {
		t.Fatalf("GenerateChallenge() error = %v", err)
	}

	// Проверяем random
	if len(chlng.GetRandom()) != challenge.RandomSize {
		t.Errorf("random size = %d, want %d", len(chlng.GetRandom()), challenge.RandomSize)
	}

	// Проверяем, что random не все нули
	allZeros := true
	for _, b := range chlng.GetRandom() {
		if b != 0 {
			allZeros = false
			break
		}
	}
	if allZeros {
		t.Error("random should not be all zeros")
	}

	// Проверяем tls_session_id
	if !bytes.Equal(chlng.GetTlsSessionId(), tlsSessionID) {
		t.Error("tls_session_id mismatch")
	}

	// Проверяем timestamp близок к текущему времени
	now := time.Now().Unix()
	if chlng.GetTimestamp() < now-1 || chlng.GetTimestamp() > now+1 {
		t.Errorf("timestamp = %d, want ~%d", chlng.GetTimestamp(), now)
	}

	// Проверяем challenge_id
	if len(chlng.GetChallengeId()) != challenge.IDSize {
		t.Errorf("challenge_id size = %d, want %d", len(chlng.GetChallengeId()), challenge.IDSize)
	}
}

func TestGenerateChallenge_Uniqueness(t *testing.T) {
	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)

	// Генерируем несколько challenge и проверяем уникальность
	challenges := make([]*pb.Challenge, 100)
	for i := range challenges {
		c, err := GenerateChallenge(tlsSessionID)
		if err != nil {
			t.Fatalf("GenerateChallenge() error = %v", err)
		}
		challenges[i] = c
	}

	// Проверяем уникальность random
	randoms := make(map[string]bool)
	for _, c := range challenges {
		key := string(c.GetRandom())
		if randoms[key] {
			t.Error("duplicate random found")
		}
		randoms[key] = true
	}

	// Проверяем уникальность challenge_id
	ids := make(map[string]bool)
	for _, c := range challenges {
		key := string(c.GetChallengeId())
		if ids[key] {
			t.Error("duplicate challenge_id found")
		}
		ids[key] = true
	}
}

func TestExtractChallengeID(t *testing.T) {
	challengeID := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	chlng := &pb.Challenge{
		ChallengeId: challengeID,
	}

	id := ExtractChallengeID(chlng)

	expected := ChallengeID{1, 2, 3, 4, 5, 6, 7, 8}
	if id != expected {
		t.Errorf("ExtractChallengeID() = %v, want %v", id, expected)
	}
}

func TestValidateTimestamp(t *testing.T) {
	tests := []struct {
		name      string
		timestamp int64
		window    time.Duration
		want      bool
	}{
		{
			name:      "current timestamp",
			timestamp: time.Now().Unix(),
			window:    5 * time.Second,
			want:      true,
		},
		{
			name:      "1 second ago",
			timestamp: time.Now().Unix() - 1,
			window:    5 * time.Second,
			want:      true,
		},
		{
			name:      "5 seconds ago (boundary)",
			timestamp: time.Now().Unix() - 5,
			window:    5 * time.Second,
			want:      true,
		},
		{
			name:      "6 seconds ago (expired)",
			timestamp: time.Now().Unix() - 6,
			window:    5 * time.Second,
			want:      false,
		},
		{
			name:      "1 second in future",
			timestamp: time.Now().Unix() + 1,
			window:    5 * time.Second,
			want:      true,
		},
		{
			name:      "5 seconds in future (boundary)",
			timestamp: time.Now().Unix() + 5,
			window:    5 * time.Second,
			want:      true,
		},
		{
			name:      "6 seconds in future (invalid)",
			timestamp: time.Now().Unix() + 6,
			window:    5 * time.Second,
			want:      false,
		},
		{
			name:      "very old timestamp",
			timestamp: time.Now().Unix() - 3600,
			window:    5 * time.Second,
			want:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ValidateTimestamp(tt.timestamp, tt.window)
			if got != tt.want {
				t.Errorf("ValidateTimestamp() = %v, want %v", got, tt.want)
			}
		})
	}
}
