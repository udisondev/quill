package client

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/quill-im/quill/pkg/challenge"
	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

// generateValidChallenge создаёт валидный challenge для тестов.
func generateValidChallenge(t *testing.T) *pb.Challenge {
	t.Helper()

	random := make([]byte, challenge.RandomSize)
	if _, err := rand.Read(random); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}

	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(tlsSessionID); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}

	challengeID := make([]byte, challenge.IDSize)
	if _, err := rand.Read(challengeID); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}

	return &pb.Challenge{
		Random:       random,
		TlsSessionId: tlsSessionID,
		Timestamp:    time.Now().Unix(),
		ChallengeId:  challengeID,
	}
}

func TestValidateChallenge_Success(t *testing.T) {
	chlng := generateValidChallenge(t)

	err := ValidateChallenge(chlng, challenge.DefaultTimestampWindow)
	if err != nil {
		t.Errorf("ValidateChallenge: %v", err)
	}
}

func TestValidateChallenge_InvalidRandomSize(t *testing.T) {
	chlng := generateValidChallenge(t)
	chlng.Random = make([]byte, 10) // Invalid size

	err := ValidateChallenge(chlng, challenge.DefaultTimestampWindow)
	if err == nil {
		t.Error("ValidateChallenge should fail with invalid random size")
	}
	if !errors.Is(err, ErrInvalidRandomSize) {
		t.Errorf("expected ErrInvalidRandomSize, got: %v", err)
	}
}

func TestValidateChallenge_InvalidTLSSessionIDSize(t *testing.T) {
	chlng := generateValidChallenge(t)
	chlng.TlsSessionId = make([]byte, 16) // Invalid size

	err := ValidateChallenge(chlng, challenge.DefaultTimestampWindow)
	if err == nil {
		t.Error("ValidateChallenge should fail with invalid TLS session ID size")
	}
	if !errors.Is(err, ErrInvalidTLSSessionIDSize) {
		t.Errorf("expected ErrInvalidTLSSessionIDSize, got: %v", err)
	}
}

func TestValidateChallenge_InvalidChallengeIDSize(t *testing.T) {
	chlng := generateValidChallenge(t)
	chlng.ChallengeId = make([]byte, 4) // Invalid size

	err := ValidateChallenge(chlng, challenge.DefaultTimestampWindow)
	if err == nil {
		t.Error("ValidateChallenge should fail with invalid challenge ID size")
	}
	if !errors.Is(err, ErrInvalidChallengeIDSize) {
		t.Errorf("expected ErrInvalidChallengeIDSize, got: %v", err)
	}
}

func TestValidateChallenge_TimestampExpired(t *testing.T) {
	chlng := generateValidChallenge(t)
	chlng.Timestamp = time.Now().Add(-1 * time.Hour).Unix() // Expired

	err := ValidateChallenge(chlng, challenge.DefaultTimestampWindow)
	if err == nil {
		t.Error("ValidateChallenge should fail with expired timestamp")
	}
	if !errors.Is(err, ErrTimestampExpired) {
		t.Errorf("expected ErrTimestampExpired, got: %v", err)
	}
}

func TestValidateChallenge_TimestampFuture(t *testing.T) {
	chlng := generateValidChallenge(t)
	chlng.Timestamp = time.Now().Add(1 * time.Hour).Unix() // Too far in future

	err := ValidateChallenge(chlng, challenge.DefaultTimestampWindow)
	if err == nil {
		t.Error("ValidateChallenge should fail with future timestamp")
	}
	if !errors.Is(err, ErrTimestampExpired) {
		t.Errorf("expected ErrTimestampExpired, got: %v", err)
	}
}

func TestValidateChallenge_TimestampInWindow(t *testing.T) {
	tests := []struct {
		name   string
		offset time.Duration
	}{
		{"current time", 0},
		{"3 sec ago", -3 * time.Second},
		{"3 sec future", 3 * time.Second},
		{"4 sec ago", -4 * time.Second},
		{"4 sec future", 4 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chlng := generateValidChallenge(t)
			chlng.Timestamp = time.Now().Add(tt.offset).Unix()

			err := ValidateChallenge(chlng, challenge.DefaultTimestampWindow)
			if err != nil {
				t.Errorf("ValidateChallenge should pass for %s: %v", tt.name, err)
			}
		})
	}
}

func TestSignChallenge_Success(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	chlng := generateValidChallenge(t)

	request, err := SignChallenge(chlng, priv)
	if err != nil {
		t.Fatalf("SignChallenge: %v", err)
	}

	// Check pubkey
	if len(request.Pubkey) != ed25519.PublicKeySize {
		t.Errorf("pubkey size: got %d, want %d", len(request.Pubkey), ed25519.PublicKeySize)
	}
	if string(request.Pubkey) != string(pub) {
		t.Error("pubkey mismatch")
	}

	// Check signature
	if len(request.Signature) != ed25519.SignatureSize {
		t.Errorf("signature size: got %d, want %d", len(request.Signature), ed25519.SignatureSize)
	}

	// Verify signature
	data := ChallengeBytes(chlng)
	if !ed25519.Verify(pub, data, request.Signature) {
		t.Error("signature verification failed")
	}
}

func TestSignChallenge_InvalidPrivateKey(t *testing.T) {
	chlng := generateValidChallenge(t)
	invalidKey := make([]byte, 10)

	_, err := SignChallenge(chlng, invalidKey)
	if err == nil {
		t.Error("SignChallenge should fail with invalid private key")
	}
	if !errors.Is(err, ErrInvalidPrivateKey) {
		t.Errorf("expected ErrInvalidPrivateKey, got: %v", err)
	}
}

func TestAuthenticate_Success(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	chlng := generateValidChallenge(t)

	request, err := Authenticate(chlng, priv)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}

	// Verify pubkey
	if string(request.Pubkey) != string(pub) {
		t.Error("pubkey mismatch")
	}

	// Verify signature
	data := ChallengeBytes(chlng)
	if !ed25519.Verify(pub, data, request.Signature) {
		t.Error("signature verification failed")
	}
}

func TestAuthenticate_InvalidChallenge(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	chlng := generateValidChallenge(t)
	chlng.Random = make([]byte, 10) // Invalid

	_, err = Authenticate(chlng, priv)
	if err == nil {
		t.Error("Authenticate should fail with invalid challenge")
	}
}

func TestAuthenticate_ExpiredChallenge(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	chlng := generateValidChallenge(t)
	chlng.Timestamp = time.Now().Add(-1 * time.Hour).Unix() // Expired

	_, err = Authenticate(chlng, priv)
	if err == nil {
		t.Error("Authenticate should fail with expired challenge")
	}
}

func TestHandleAuthResponse_Success(t *testing.T) {
	response := &pb.AuthResponse{
		Success: true,
	}

	err := HandleAuthResponse(response)
	if err != nil {
		t.Errorf("HandleAuthResponse: %v", err)
	}
}

func TestHandleAuthResponse_Failure(t *testing.T) {
	tests := []struct {
		name    string
		errCode pb.AuthError
		errMsg  string
	}{
		{
			name:    "invalid signature",
			errCode: pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
			errMsg:  "signature verification failed",
		},
		{
			name:    "challenge reused",
			errCode: pb.AuthError_AUTH_ERROR_CHALLENGE_REUSED,
			errMsg:  "challenge already used",
		},
		{
			name:    "timestamp expired",
			errCode: pb.AuthError_AUTH_ERROR_TIMESTAMP_EXPIRED,
			errMsg:  "challenge timestamp expired",
		},
		{
			name:    "session mismatch",
			errCode: pb.AuthError_AUTH_ERROR_SESSION_MISMATCH,
			errMsg:  "TLS session ID mismatch",
		},
		{
			name:    "rate limited",
			errCode: pb.AuthError_AUTH_ERROR_RATE_LIMITED,
			errMsg:  "too many auth attempts",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := &pb.AuthResponse{
				Success:      false,
				Error:        tt.errCode,
				ErrorMessage: tt.errMsg,
			}

			err := HandleAuthResponse(response)
			if err == nil {
				t.Error("HandleAuthResponse should return error for failed auth")
			}
		})
	}
}

func TestChallengeBytes(t *testing.T) {
	// Create challenge with known values
	chlng := &pb.Challenge{
		Random:       make([]byte, challenge.RandomSize),
		TlsSessionId: make([]byte, challenge.TLSSessionIDSize),
		Timestamp:    0x0102030405060708,
		ChallengeId:  make([]byte, challenge.IDSize),
	}

	// Fill with known patterns
	for i := range challenge.RandomSize {
		chlng.Random[i] = byte(i)
	}
	for i := range challenge.TLSSessionIDSize {
		chlng.TlsSessionId[i] = byte(i + 100)
	}
	for i := range challenge.IDSize {
		chlng.ChallengeId[i] = byte(i + 200)
	}

	data := ChallengeBytes(chlng)

	// Check total size
	if len(data) != challenge.TotalSize {
		t.Errorf("data length: got %d, want %d", len(data), challenge.TotalSize)
	}

	// Check random
	for i := range challenge.RandomSize {
		if data[i] != byte(i) {
			t.Errorf("random[%d]: got %d, want %d", i, data[i], i)
		}
	}

	// Check tls_session_id
	offset := challenge.RandomSize
	for i := range challenge.TLSSessionIDSize {
		if data[offset+i] != byte(i+100) {
			t.Errorf("tls_session_id[%d]: got %d, want %d", i, data[offset+i], i+100)
		}
	}

	// Check timestamp (big-endian)
	offset = challenge.RandomSize + challenge.TLSSessionIDSize
	expectedTS := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}
	for i := range challenge.TimestampSize {
		if data[offset+i] != expectedTS[i] {
			t.Errorf("timestamp[%d]: got %02x, want %02x", i, data[offset+i], expectedTS[i])
		}
	}

	// Check challenge_id
	offset = challenge.RandomSize + challenge.TLSSessionIDSize + challenge.TimestampSize
	for i := range challenge.IDSize {
		if data[offset+i] != byte(i+200) {
			t.Errorf("challenge_id[%d]: got %d, want %d", i, data[offset+i], i+200)
		}
	}
}

// TestClientServerCompatibility проверяет совместимость клиентской подписи
// с серверной верификацией (формат данных одинаковый).
func TestClientServerCompatibility(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	chlng := generateValidChallenge(t)

	// Клиент подписывает
	request, err := SignChallenge(chlng, priv)
	if err != nil {
		t.Fatalf("SignChallenge: %v", err)
	}

	// "Сервер" верифицирует (используем тот же формат данных)
	data := ChallengeBytes(chlng)
	if !ed25519.Verify(pub, data, request.Signature) {
		t.Error("server-side verification failed - data format mismatch")
	}
}
