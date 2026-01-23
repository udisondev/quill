//go:build integration

package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
)

// ============================================================================
// Integration Test: Auth - WebSocket transport (bd-2hv)
// ============================================================================

// authTestServerConfig настройки тестового сервера аутентификации.
type authTestServerConfig struct {
	// OnChallenge позволяет модифицировать challenge перед отправкой.
	OnChallenge func(*pb.Challenge) *pb.Challenge

	// OnVerify позволяет кастомизировать верификацию.
	// Если возвращает nil, используется стандартная верификация.
	OnVerify func(challenge *pb.Challenge, request *pb.AuthRequest) *pb.AuthResponse

	// ExpectedPubkey — ожидаемый pubkey клиента для верификации.
	ExpectedPubkey ed25519.PublicKey
}

// newAuthTestServer создаёт тестовый сервер для аутентификации.
func newAuthTestServer(t *testing.T, config authTestServerConfig) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("websocket accept: %v", err)
			return
		}
		defer func() {
			_ = conn.Close(websocket.StatusNormalClosure, "done")
		}()

		ctx := r.Context()

		// 1. Создаём и отправляем challenge
		chlng := createTestChallengeIntegration(t)
		if config.OnChallenge != nil {
			chlng = config.OnChallenge(chlng)
		}

		if err := sendAuthMessage(ctx, conn, &pb.AuthMessage{
			Message: &pb.AuthMessage_Challenge{Challenge: chlng},
		}); err != nil {
			t.Errorf("send challenge: %v", err)
			return
		}

		// 2. Получаем auth request
		// Если challenge невалидный, клиент закроет соединение и мы получим ошибку.
		// Это ожидаемое поведение для тестов с невалидными challenge.
		authMsg, err := receiveAuthMessage(ctx, conn)
		if err != nil {
			// Не логируем как ошибку - клиент мог отклонить challenge
			return
		}

		authReq := authMsg.GetAuthRequest()
		if authReq == nil {
			t.Errorf("expected auth request, got %T", authMsg.GetMessage())
			return
		}

		// 3. Верифицируем
		var response *pb.AuthResponse
		if config.OnVerify != nil {
			response = config.OnVerify(chlng, authReq)
		}

		if response == nil {
			// Стандартная верификация
			challengeBytes := ChallengeBytes(chlng)
			valid := ed25519.Verify(config.ExpectedPubkey, challengeBytes, authReq.GetSignature())

			if valid {
				response = &pb.AuthResponse{Success: true}
			} else {
				response = &pb.AuthResponse{
					Success:      false,
					Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
					ErrorMessage: "invalid signature",
				}
			}
		}

		// 4. Отправляем response
		if err := sendAuthMessage(ctx, conn, &pb.AuthMessage{
			Message: &pb.AuthMessage_AuthResponse{AuthResponse: response},
		}); err != nil {
			t.Errorf("send response: %v", err)
			return
		}

		// 5. Если успех — держим соединение открытым некоторое время
		if response.GetSuccess() {
			time.Sleep(100 * time.Millisecond)
		}
	}))
}

// sendAuthMessage отправляет AuthMessage через WebSocket.
func sendAuthMessage(ctx context.Context, conn *websocket.Conn, msg *pb.AuthMessage) error {
	data, err := proto.Marshal(msg)
	if err != nil {
		return err
	}

	packet := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(packet[:4], uint32(len(data)))
	copy(packet[4:], data)

	return conn.Write(ctx, websocket.MessageBinary, packet)
}

// receiveAuthMessage получает AuthMessage через WebSocket.
func receiveAuthMessage(ctx context.Context, conn *websocket.Conn) (*pb.AuthMessage, error) {
	msgType, data, err := conn.Read(ctx)
	if err != nil {
		return nil, err
	}

	if msgType != websocket.MessageBinary {
		return nil, errors.New("expected binary message")
	}

	if len(data) < 4 {
		return nil, errors.New("message too short")
	}

	length := binary.BigEndian.Uint32(data[:4])
	msg := &pb.AuthMessage{}
	if err := proto.Unmarshal(data[4:4+length], msg); err != nil {
		return nil, err
	}

	return msg, nil
}

func TestIntegration_Auth_WebSocket_Success(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	server := newAuthTestServer(t, authTestServerConfig{
		ExpectedPubkey: pubKey,
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	if !conn.IsConnected() {
		t.Error("expected connected after successful auth")
	}

	_ = conn.Close()

	t.Log("Auth WebSocket success - PASS")
}

func TestIntegration_Auth_WebSocket_InvalidSignature(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	// Клиент использует один ключ
	_, clientPrivKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}

	// Сервер ожидает другой ключ
	differentPubKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate different key: %v", err)
	}

	server := newAuthTestServer(t, authTestServerConfig{
		ExpectedPubkey: differentPubKey, // Сервер ожидает другой ключ!
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	config := DefaultConnectionConfig()
	config.PrivateKey = clientPrivKey
	config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err = conn.Connect(ctx)
	if err == nil {
		t.Error("expected error for invalid signature")
		_ = conn.Close()
		return
	}

	if conn.IsConnected() {
		t.Error("should not be connected after invalid signature")
	}

	t.Logf("Auth WebSocket invalid signature - error: %v - PASS", err)
}

func TestIntegration_Auth_WebSocket_ExpiredTimestamp(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	server := newAuthTestServer(t, authTestServerConfig{
		ExpectedPubkey: pubKey,
		OnChallenge: func(c *pb.Challenge) *pb.Challenge {
			// Делаем timestamp устаревшим
			c.Timestamp = time.Now().Add(-1 * time.Hour).Unix()
			return c
		},
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err = conn.Connect(ctx)
	if err == nil {
		t.Error("expected error for expired timestamp")
		_ = conn.Close()
		return
	}

	t.Logf("Auth WebSocket expired timestamp - error: %v - PASS", err)
}

func TestIntegration_Auth_WebSocket_InvalidRandomSize(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	server := newAuthTestServer(t, authTestServerConfig{
		ExpectedPubkey: pubKey,
		OnChallenge: func(c *pb.Challenge) *pb.Challenge {
			// Делаем random слишком коротким
			c.Random = make([]byte, 10) // invalid
			return c
		},
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err = conn.Connect(ctx)
	if err == nil {
		t.Error("expected error for invalid random size")
		_ = conn.Close()
		return
	}

	t.Logf("Auth WebSocket invalid random size - error: %v - PASS", err)
}

func TestIntegration_Auth_WebSocket_ServerRejectsWithRateLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	server := newAuthTestServer(t, authTestServerConfig{
		ExpectedPubkey: pubKey,
		OnVerify: func(c *pb.Challenge, r *pb.AuthRequest) *pb.AuthResponse {
			// Сервер отклоняет из-за rate limit
			return &pb.AuthResponse{
				Success:      false,
				Error:        pb.AuthError_AUTH_ERROR_RATE_LIMITED,
				ErrorMessage: "too many auth attempts",
			}
		},
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err = conn.Connect(ctx)
	if err == nil {
		t.Error("expected error for rate limited")
		_ = conn.Close()
		return
	}

	t.Logf("Auth WebSocket rate limited - error: %v - PASS", err)
}

func TestIntegration_Auth_WebSocket_ServerRejectsWithChallengeReused(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	server := newAuthTestServer(t, authTestServerConfig{
		ExpectedPubkey: pubKey,
		OnVerify: func(c *pb.Challenge, r *pb.AuthRequest) *pb.AuthResponse {
			// Сервер отклоняет из-за повторного использования challenge
			return &pb.AuthResponse{
				Success:      false,
				Error:        pb.AuthError_AUTH_ERROR_CHALLENGE_REUSED,
				ErrorMessage: "challenge already used",
			}
		},
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err = conn.Connect(ctx)
	if err == nil {
		t.Error("expected error for challenge reused")
		_ = conn.Close()
		return
	}

	t.Logf("Auth WebSocket challenge reused - error: %v - PASS", err)
}

func TestIntegration_Auth_WebSocket_MultipleAttempts(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	server := newAuthTestServer(t, authTestServerConfig{
		ExpectedPubkey: pubKey,
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	// Несколько последовательных подключений
	for i := range 3 {
		config := DefaultConnectionConfig()
		config.PrivateKey = privKey
		config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

		conn := NewConnection(config)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)

		if err := conn.Connect(ctx); err != nil {
			t.Fatalf("connect attempt %d: %v", i+1, err)
		}

		if !conn.IsConnected() {
			t.Errorf("attempt %d: expected connected", i+1)
		}

		_ = conn.Close()
		cancel()
	}

	t.Log("Auth WebSocket multiple attempts - PASS")
}

func TestIntegration_Auth_WebSocket_ContextCancellation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Сервер который медленно отвечает
	slowServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() {
			_ = conn.Close(websocket.StatusNormalClosure, "done")
		}()

		ctx := r.Context()

		// Отправляем challenge
		chlng := createTestChallengeIntegration(t)
		if err := sendAuthMessage(ctx, conn, &pb.AuthMessage{
			Message: &pb.AuthMessage_Challenge{Challenge: chlng},
		}); err != nil {
			return
		}

		// Медленно получаем request (эмуляция задержки)
		time.Sleep(5 * time.Second)

		// Этот код не выполнится если клиент отменил контекст
		_, _ = receiveAuthMessage(ctx, conn)
	}))
	defer slowServer.Close()

	_ = pubKey // не используется в этом тесте

	wsURL := "ws" + slowServer.URL[4:]

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

	conn := NewConnection(config)

	// Короткий таймаут
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err = conn.Connect(ctx)
	if err == nil {
		t.Error("expected error due to context cancellation")
		_ = conn.Close()
		return
	}

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Logf("Auth WebSocket context cancellation - error: %v (type may vary)", err)
	}

	t.Log("Auth WebSocket context cancellation - PASS")
}

// createTestChallengeIntegration определена в connection_integration_test.go
