package core

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/quill-im/quill/pkg/challenge"
	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

func TestAuthenticator_CreateChallenge(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())

	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(tlsSessionID); err != nil {
		t.Fatalf("generate tls_session_id: %v", err)
	}

	chlng, err := auth.CreateChallenge(tlsSessionID)
	if err != nil {
		t.Fatalf("CreateChallenge() error = %v", err)
	}

	if chlng == nil {
		t.Fatal("CreateChallenge() returned nil")
	}

	if len(chlng.GetRandom()) != challenge.RandomSize {
		t.Errorf("random size = %d, want %d", len(chlng.GetRandom()), challenge.RandomSize)
	}
}

func TestAuthenticator_Verify_Success(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())

	// Генерируем ключи клиента
	pubkey, privkey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Создаём TLS session ID
	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(tlsSessionID); err != nil {
		t.Fatalf("generate tls_session_id: %v", err)
	}

	// Создаём challenge
	chlng, err := auth.CreateChallenge(tlsSessionID)
	if err != nil {
		t.Fatalf("CreateChallenge() error = %v", err)
	}

	// Подписываем challenge
	challengeBytes := ChallengeBytes(chlng)
	signature := ed25519.Sign(privkey, challengeBytes)

	// Создаём запрос
	request := &pb.AuthRequest{
		Pubkey:    pubkey,
		Signature: signature,
	}

	// Верифицируем
	result := auth.Verify(chlng, request, tlsSessionID)

	if !result.Success {
		t.Errorf("Verify() failed: %s", result.ErrorMessage)
	}

	if string(result.Pubkey) != string(pubkey) {
		t.Error("pubkey mismatch")
	}
}

func TestAuthenticator_Verify_TLSSessionMismatch(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())

	pubkey, privkey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	tlsSessionID1 := make([]byte, challenge.TLSSessionIDSize)
	tlsSessionID2 := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(tlsSessionID1); err != nil {
		t.Fatalf("generate tls_session_id: %v", err)
	}
	if _, err := rand.Read(tlsSessionID2); err != nil {
		t.Fatalf("generate tls_session_id: %v", err)
	}

	// Challenge создан с одним TLS session ID
	chlng, err := auth.CreateChallenge(tlsSessionID1)
	if err != nil {
		t.Fatalf("CreateChallenge() error = %v", err)
	}

	challengeBytes := ChallengeBytes(chlng)
	signature := ed25519.Sign(privkey, challengeBytes)

	request := &pb.AuthRequest{
		Pubkey:    pubkey,
		Signature: signature,
	}

	// Верифицируем с другим TLS session ID (MITM атака)
	result := auth.Verify(chlng, request, tlsSessionID2)

	if result.Success {
		t.Error("Verify() should fail for TLS session mismatch")
	}

	if result.Error != pb.AuthError_AUTH_ERROR_SESSION_MISMATCH {
		t.Errorf("error = %v, want AUTH_ERROR_SESSION_MISMATCH", result.Error)
	}
}

func TestAuthenticator_Verify_TimestampExpired(t *testing.T) {
	config := DefaultAuthenticatorConfig()
	config.TimestampWindow = 1 * time.Second // Короткое окно для теста
	auth := NewAuthenticator(config)

	pubkey, privkey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(tlsSessionID); err != nil {
		t.Fatalf("generate tls_session_id: %v", err)
	}

	// Создаём challenge с устаревшим timestamp
	chlng, err := auth.CreateChallenge(tlsSessionID)
	if err != nil {
		t.Fatalf("CreateChallenge() error = %v", err)
	}
	// Подменяем timestamp на устаревший
	chlng.Timestamp = time.Now().Unix() - 10

	challengeBytes := ChallengeBytes(chlng)
	signature := ed25519.Sign(privkey, challengeBytes)

	request := &pb.AuthRequest{
		Pubkey:    pubkey,
		Signature: signature,
	}

	result := auth.Verify(chlng, request, tlsSessionID)

	if result.Success {
		t.Error("Verify() should fail for expired timestamp")
	}

	if result.Error != pb.AuthError_AUTH_ERROR_TIMESTAMP_EXPIRED {
		t.Errorf("error = %v, want AUTH_ERROR_TIMESTAMP_EXPIRED", result.Error)
	}
}

func TestAuthenticator_Verify_ChallengeReused(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())

	pubkey, privkey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(tlsSessionID); err != nil {
		t.Fatalf("generate tls_session_id: %v", err)
	}

	chlng, err := auth.CreateChallenge(tlsSessionID)
	if err != nil {
		t.Fatalf("CreateChallenge() error = %v", err)
	}

	challengeBytes := ChallengeBytes(chlng)
	signature := ed25519.Sign(privkey, challengeBytes)

	request := &pb.AuthRequest{
		Pubkey:    pubkey,
		Signature: signature,
	}

	// Первая верификация — успех
	result1 := auth.Verify(chlng, request, tlsSessionID)
	if !result1.Success {
		t.Errorf("first Verify() failed: %s", result1.ErrorMessage)
	}

	// Вторая верификация — replay attack
	result2 := auth.Verify(chlng, request, tlsSessionID)
	if result2.Success {
		t.Error("second Verify() should fail (replay attack)")
	}

	if result2.Error != pb.AuthError_AUTH_ERROR_CHALLENGE_REUSED {
		t.Errorf("error = %v, want AUTH_ERROR_CHALLENGE_REUSED", result2.Error)
	}
}

func TestAuthenticator_Verify_InvalidSignature(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())

	pubkey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Другой ключ для неправильной подписи
	_, wrongPrivkey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(tlsSessionID); err != nil {
		t.Fatalf("generate tls_session_id: %v", err)
	}

	chlng, err := auth.CreateChallenge(tlsSessionID)
	if err != nil {
		t.Fatalf("CreateChallenge() error = %v", err)
	}

	// Подписываем неправильным ключом
	challengeBytes := ChallengeBytes(chlng)
	signature := ed25519.Sign(wrongPrivkey, challengeBytes)

	request := &pb.AuthRequest{
		Pubkey:    pubkey,
		Signature: signature,
	}

	result := auth.Verify(chlng, request, tlsSessionID)

	if result.Success {
		t.Error("Verify() should fail for invalid signature")
	}

	if result.Error != pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE {
		t.Errorf("error = %v, want AUTH_ERROR_INVALID_SIGNATURE", result.Error)
	}
}

// TestAuthenticator_Verify_InvalidSignature_DoesNotBurnChallenge проверяет,
// что неверная подпись НЕ помечает challenge как использованный.
// Это критично для безопасности: атакующий не должен иметь возможность
// "сжечь" валидный challenge, отправив запрос с неверной подписью.
func TestAuthenticator_Verify_InvalidSignature_DoesNotBurnChallenge(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())

	// Генерируем ключи легитимного клиента
	pubkey, privkey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Генерируем ключи атакующего
	_, attackerPrivkey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate attacker key: %v", err)
	}

	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(tlsSessionID); err != nil {
		t.Fatalf("generate tls_session_id: %v", err)
	}

	chlng, err := auth.CreateChallenge(tlsSessionID)
	if err != nil {
		t.Fatalf("CreateChallenge() error = %v", err)
	}

	challengeBytes := ChallengeBytes(chlng)

	// Атакующий пытается "сжечь" challenge:
	// использует pubkey легитимного клиента, но подпись своим ключом
	attackerSignature := ed25519.Sign(attackerPrivkey, challengeBytes)
	attackerRequest := &pb.AuthRequest{
		Pubkey:    pubkey, // pubkey жертвы
		Signature: attackerSignature,
	}

	result1 := auth.Verify(chlng, attackerRequest, tlsSessionID)
	if result1.Success {
		t.Fatal("attacker verification should fail")
	}
	if result1.Error != pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE {
		t.Errorf("error = %v, want AUTH_ERROR_INVALID_SIGNATURE", result1.Error)
	}

	// Challenge НЕ должен быть помечен как использованный
	// Легитимный клиент должен успешно аутентифицироваться
	legitimateSignature := ed25519.Sign(privkey, challengeBytes)
	legitimateRequest := &pb.AuthRequest{
		Pubkey:    pubkey,
		Signature: legitimateSignature,
	}

	result2 := auth.Verify(chlng, legitimateRequest, tlsSessionID)
	if !result2.Success {
		t.Errorf("legitimate verification should succeed after attacker's failed attempt: %s", result2.ErrorMessage)
	}

	// Проверяем, что теперь challenge использован
	result3 := auth.Verify(chlng, legitimateRequest, tlsSessionID)
	if result3.Success {
		t.Error("replay should fail after successful verification")
	}
	if result3.Error != pb.AuthError_AUTH_ERROR_CHALLENGE_REUSED {
		t.Errorf("error = %v, want AUTH_ERROR_CHALLENGE_REUSED", result3.Error)
	}
}

func TestAuthenticator_Verify_InvalidPubkeySize(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())

	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(tlsSessionID); err != nil {
		t.Fatalf("generate tls_session_id: %v", err)
	}

	chlng, err := auth.CreateChallenge(tlsSessionID)
	if err != nil {
		t.Fatalf("CreateChallenge() error = %v", err)
	}

	// Неправильный размер pubkey
	request := &pb.AuthRequest{
		Pubkey:    []byte{1, 2, 3}, // слишком короткий
		Signature: make([]byte, ed25519.SignatureSize),
	}

	result := auth.Verify(chlng, request, tlsSessionID)

	if result.Success {
		t.Error("Verify() should fail for invalid pubkey size")
	}

	if result.Error != pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE {
		t.Errorf("error = %v, want AUTH_ERROR_INVALID_SIGNATURE", result.Error)
	}
}

func TestAuthenticator_Verify_InvalidSignatureSize(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())

	pubkey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(tlsSessionID); err != nil {
		t.Fatalf("generate tls_session_id: %v", err)
	}

	chlng, err := auth.CreateChallenge(tlsSessionID)
	if err != nil {
		t.Fatalf("CreateChallenge() error = %v", err)
	}

	// Неправильный размер signature
	request := &pb.AuthRequest{
		Pubkey:    pubkey,
		Signature: []byte{1, 2, 3}, // слишком короткий
	}

	result := auth.Verify(chlng, request, tlsSessionID)

	if result.Success {
		t.Error("Verify() should fail for invalid signature size")
	}

	if result.Error != pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE {
		t.Errorf("error = %v, want AUTH_ERROR_INVALID_SIGNATURE", result.Error)
	}
}

func TestAuthenticator_UsedChallengesCount(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())

	if auth.UsedChallengesCount() != 0 {
		t.Errorf("initial count = %d, want 0", auth.UsedChallengesCount())
	}

	pubkey, privkey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Выполняем несколько успешных аутентификаций
	for range 5 {
		tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
		if _, err := rand.Read(tlsSessionID); err != nil {
			t.Fatalf("generate tls_session_id: %v", err)
		}

		chlng, err := auth.CreateChallenge(tlsSessionID)
		if err != nil {
			t.Fatalf("CreateChallenge() error = %v", err)
		}

		challengeBytes := ChallengeBytes(chlng)
		signature := ed25519.Sign(privkey, challengeBytes)

		request := &pb.AuthRequest{
			Pubkey:    pubkey,
			Signature: signature,
		}

		auth.Verify(chlng, request, tlsSessionID)
	}

	if auth.UsedChallengesCount() != 5 {
		t.Errorf("count = %d, want 5", auth.UsedChallengesCount())
	}
}
