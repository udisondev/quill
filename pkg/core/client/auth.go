package client

import (
	"crypto/ed25519"
	"encoding/binary"
	"fmt"
	"log/slog"
	"time"

	"github.com/quill-im/quill/pkg/challenge"
	"github.com/quill-im/quill/pkg/core/proto/v1"
)

// ValidateChallenge проверяет полученный от ноды challenge.
// Клиент должен валидировать challenge перед подписью:
// - Проверка размеров полей
// - Проверка timestamp в пределах ±5 сек
func ValidateChallenge(chlng *v1.Challenge, timestampWindow time.Duration) error {
	// Проверка размера random
	if len(chlng.GetRandom()) != challenge.RandomSize {
		slog.Warn("challenge validation failed: invalid random size",
			slog.Int("got", len(chlng.GetRandom())),
			slog.Int("want", challenge.RandomSize),
		)
		return fmt.Errorf("%w: got %d, want %d", ErrInvalidRandomSize,
			len(chlng.GetRandom()), challenge.RandomSize)
	}

	// Проверка размера tls_session_id
	if len(chlng.GetTlsSessionId()) != challenge.TLSSessionIDSize {
		slog.Warn("challenge validation failed: invalid TLS session ID size",
			slog.Int("got", len(chlng.GetTlsSessionId())),
			slog.Int("want", challenge.TLSSessionIDSize),
		)
		return fmt.Errorf("%w: got %d, want %d", ErrInvalidTLSSessionIDSize,
			len(chlng.GetTlsSessionId()), challenge.TLSSessionIDSize)
	}

	// Проверка размера challenge_id
	if len(chlng.GetChallengeId()) != challenge.IDSize {
		slog.Warn("challenge validation failed: invalid challenge ID size",
			slog.Int("got", len(chlng.GetChallengeId())),
			slog.Int("want", challenge.IDSize),
		)
		return fmt.Errorf("%w: got %d, want %d", ErrInvalidChallengeIDSize,
			len(chlng.GetChallengeId()), challenge.IDSize)
	}

	// Проверка timestamp
	if !validateTimestamp(chlng.GetTimestamp(), timestampWindow) {
		slog.Warn("challenge validation failed: timestamp expired",
			slog.Int64("challenge_ts", chlng.GetTimestamp()),
			slog.Int64("now", time.Now().Unix()),
			slog.Duration("window", timestampWindow),
		)
		return fmt.Errorf("%w: challenge_ts=%d, now=%d, window=%v",
			ErrTimestampExpired, chlng.GetTimestamp(), time.Now().Unix(), timestampWindow)
	}

	return nil
}

// SignChallenge подписывает challenge приватным ключом клиента.
// Возвращает AuthRequest с pubkey и signature для отправки на ноду.
//
// Перед вызовом рекомендуется вызвать ValidateChallenge для проверки challenge.
func SignChallenge(chlng *v1.Challenge, privateKey ed25519.PrivateKey) (*v1.AuthRequest, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrInvalidPrivateKey,
			len(privateKey), ed25519.PrivateKeySize)
	}

	// Формируем байты challenge для подписи
	data := ChallengeBytes(chlng)

	// Подписываем
	signature := ed25519.Sign(privateKey, data)

	// Извлекаем публичный ключ из приватного
	publicKey := privateKey.Public().(ed25519.PublicKey)

	slog.Debug("challenge signed",
		slog.String("pubkey", fmt.Sprintf("%x", publicKey[:8])),
	)

	return &v1.AuthRequest{
		Pubkey:    publicKey,
		Signature: signature,
	}, nil
}

// Authenticate выполняет полную клиентскую аутентификацию:
// 1. Валидирует challenge
// 2. Подписывает challenge
// 3. Возвращает AuthRequest для отправки на ноду
func Authenticate(chlng *v1.Challenge, privateKey ed25519.PrivateKey) (*v1.AuthRequest, error) {
	// Валидация challenge
	if err := ValidateChallenge(chlng, challenge.DefaultTimestampWindow); err != nil {
		return nil, fmt.Errorf("validate challenge: %w", err)
	}

	// Подпись challenge
	request, err := SignChallenge(chlng, privateKey)
	if err != nil {
		return nil, fmt.Errorf("sign challenge: %w", err)
	}

	return request, nil
}

// HandleAuthResponse обрабатывает ответ ноды на аутентификацию.
// Логирует результат и возвращает ошибку если аутентификация не удалась.
func HandleAuthResponse(response *v1.AuthResponse) error {
	if response.GetSuccess() {
		slog.Info("authentication successful")
		return nil
	}

	err := fmt.Errorf("authentication failed: %s (code: %s)",
		response.GetErrorMessage(), response.GetError().String())

	slog.Error("authentication failed",
		slog.String("error", response.GetErrorMessage()),
		slog.String("code", response.GetError().String()),
	)

	return err
}

// ChallengeBytes формирует байты challenge для подписи.
// Порядок: random || tls_session_id || timestamp || challenge_id
func ChallengeBytes(c *v1.Challenge) []byte {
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

// validateTimestamp проверяет, что timestamp в допустимом окне.
func validateTimestamp(challengeTimestamp int64, window time.Duration) bool {
	now := time.Now().Unix()
	diff := now - challengeTimestamp

	windowSec := int64(window.Seconds())
	return diff >= -windowSec && diff <= windowSec
}
