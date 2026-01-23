// Package auth предоставляет challenge-response аутентификацию для Quill Core.
package auth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"fmt"
	"log/slog"
	"time"

	"github.com/quill-im/quill/pkg/challenge"
	pb "github.com/quill-im/quill/pkg/core/proto/v1"
)

// Config содержит настройки аутентификации.
type Config struct {
	// TimestampWindow — допустимое окно для timestamp (по умолчанию ±5 сек).
	TimestampWindow time.Duration

	// ChallengeTTL — время жизни challenge_id в хранилище (по умолчанию 10 сек).
	ChallengeTTL time.Duration

	// CleanupInterval — интервал очистки устаревших challenge_id.
	CleanupInterval time.Duration
}

// DefaultConfig возвращает конфигурацию по умолчанию.
func DefaultConfig() Config {
	return Config{
		TimestampWindow: challenge.DefaultTimestampWindow,
		ChallengeTTL:    10 * time.Second,
		CleanupInterval: 5 * time.Second,
	}
}

// Authenticator выполняет challenge-response аутентификацию клиентов.
type Authenticator struct {
	config         Config
	usedChallenges *UsedChallenges
}

// NewAuthenticator создаёт новый Authenticator.
func NewAuthenticator(config Config) *Authenticator {
	return &Authenticator{
		config:         config,
		usedChallenges: NewUsedChallenges(config.ChallengeTTL),
	}
}

// Start запускает фоновые процессы (очистка challenge).
func (a *Authenticator) Start(ctx context.Context) {
	a.usedChallenges.StartCleanup(ctx, a.config.CleanupInterval)
	slog.Info("authenticator started",
		slog.Duration("timestamp_window", a.config.TimestampWindow),
		slog.Duration("challenge_ttl", a.config.ChallengeTTL),
	)
}

// CreateChallenge создаёт новый challenge для клиента.
func (a *Authenticator) CreateChallenge(tlsSessionID []byte) (*pb.Challenge, error) {
	ch, err := GenerateChallenge(tlsSessionID)
	if err != nil {
		return nil, fmt.Errorf("generate challenge: %w", err)
	}

	slog.Debug("challenge created",
		slog.Int64("timestamp", ch.GetTimestamp()),
	)

	return ch, nil
}

// Result содержит результат аутентификации.
type Result struct {
	Success      bool
	Pubkey       ed25519.PublicKey
	Error        pb.AuthError
	ErrorMessage string
}

// Verify проверяет ответ клиента на challenge.
// Параметры:
//   - challenge: исходный challenge, отправленный клиенту
//   - request: ответ клиента (pubkey + signature)
//   - currentTLSSessionID: TLS session ID текущего соединения
func (a *Authenticator) Verify(
	ch *pb.Challenge,
	request *pb.AuthRequest,
	currentTLSSessionID []byte,
) Result {
	// 1. Проверяем TLS session ID (защита от MITM)
	if !bytes.Equal(ch.GetTlsSessionId(), currentTLSSessionID) {
		slog.Warn("auth failed: TLS session mismatch")
		return Result{
			Success:      false,
			Error:        pb.AuthError_AUTH_ERROR_SESSION_MISMATCH,
			ErrorMessage: "TLS session ID mismatch",
		}
	}

	// 2. Проверяем timestamp (защита от replay старых challenge)
	if !ValidateTimestamp(ch.GetTimestamp(), a.config.TimestampWindow) {
		slog.Warn("auth failed: timestamp expired",
			slog.Int64("challenge_ts", ch.GetTimestamp()),
			slog.Int64("now", time.Now().Unix()),
		)
		return Result{
			Success:      false,
			Error:        pb.AuthError_AUTH_ERROR_TIMESTAMP_EXPIRED,
			ErrorMessage: "challenge timestamp expired",
		}
	}

	// 3. Проверяем pubkey
	pubkey := request.GetPubkey()
	if len(pubkey) != ed25519.PublicKeySize {
		slog.Warn("auth failed: invalid pubkey size",
			slog.Int("size", len(pubkey)),
		)
		return Result{
			Success:      false,
			Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
			ErrorMessage: "invalid pubkey size",
		}
	}

	// 4. Проверяем подпись
	signature := request.GetSignature()
	if len(signature) != ed25519.SignatureSize {
		slog.Warn("auth failed: invalid signature size",
			slog.Int("size", len(signature)),
		)
		return Result{
			Success:      false,
			Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
			ErrorMessage: "invalid signature size",
		}
	}

	challengeBytes := ChallengeBytes(ch)
	if !ed25519.Verify(pubkey, challengeBytes, signature) {
		slog.Warn("auth failed: invalid signature")
		return Result{
			Success:      false,
			Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
			ErrorMessage: "signature verification failed",
		}
	}

	// 5. Помечаем challenge как использованный (только после успешной верификации)
	// Важно: MarkUsed вызывается ПОСЛЕ проверки подписи, чтобы атакующий
	// не мог "сжечь" валидный challenge, отправив запрос с неверной подписью.
	challengeID := ExtractChallengeID(ch)
	if !a.usedChallenges.MarkUsed(challengeID) {
		slog.Warn("auth failed: challenge_id reused")
		return Result{
			Success:      false,
			Error:        pb.AuthError_AUTH_ERROR_CHALLENGE_REUSED,
			ErrorMessage: "challenge already used",
		}
	}

	slog.Debug("auth success",
		slog.String("pubkey", fmt.Sprintf("%x", pubkey[:8])),
	)

	return Result{
		Success: true,
		Pubkey:  pubkey,
	}
}

// UsedChallengesCount возвращает количество сохранённых challenge_id.
// Полезно для метрик и мониторинга.
func (a *Authenticator) UsedChallengesCount() int {
	return a.usedChallenges.Len()
}
