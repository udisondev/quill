//go:build integration

package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
)

// ============================================================================
// Integration Test: Auth - Parallel challenges (bd-13x)
// ============================================================================

// TestIntegration_Auth_Parallel_MultipleConcurrentClients проверяет,
// что сервер корректно обрабатывает множество параллельных подключений.
func TestIntegration_Auth_Parallel_MultipleConcurrentClients(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	const numClients = 10

	// Генерируем ключи для всех клиентов
	keys := make([]ed25519.PrivateKey, numClients)
	pubkeys := make([]ed25519.PublicKey, numClients)
	for i := range numClients {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("generate key %d: %v", i, err)
		}
		keys[i] = priv
		pubkeys[i] = pub
	}

	// Сервер который принимает любые pubkey
	var authCount atomic.Int32
	server := newParallelAuthServer(t, parallelAuthServerConfig{
		OnVerify: func(chlng *pb.Challenge, req *pb.AuthRequest) *pb.AuthResponse {
			// Верифицируем подпись
			challengeBytes := ChallengeBytes(chlng)
			if ed25519.Verify(req.GetPubkey(), challengeBytes, req.GetSignature()) {
				authCount.Add(1)
				return &pb.AuthResponse{Success: true}
			}
			return &pb.AuthResponse{
				Success:      false,
				Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
				ErrorMessage: "invalid signature",
			}
		},
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	// Запускаем всех клиентов параллельно
	var wg sync.WaitGroup
	errors := make(chan error, numClients)

	for i := range numClients {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()

			config := DefaultConnectionConfig()
			config.PrivateKey = keys[idx]
			config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

			conn := NewConnection(config)

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			if err := conn.Connect(ctx); err != nil {
				errors <- err
				return
			}

			if !conn.IsConnected() {
				t.Errorf("client %d: expected connected", idx)
			}

			_ = conn.Close()
		}(i)
	}

	wg.Wait()
	close(errors)

	// Проверяем ошибки
	for err := range errors {
		t.Errorf("client error: %v", err)
	}

	// Все клиенты должны успешно аутентифицироваться
	if got := authCount.Load(); got != int32(numClients) {
		t.Errorf("expected %d successful auths, got %d", numClients, got)
	}

	t.Log("Auth parallel multiple concurrent clients - PASS")
}

// TestIntegration_Auth_Parallel_ChallengeIsolation проверяет,
// что каждое соединение получает уникальный challenge.
func TestIntegration_Auth_Parallel_ChallengeIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	const numClients = 5

	// Собираем все выданные challenge
	var mu sync.Mutex
	challenges := make(map[string]int) // challenge_id -> count

	server := newParallelAuthServer(t, parallelAuthServerConfig{
		OnChallenge: func(chlng *pb.Challenge) *pb.Challenge {
			mu.Lock()
			defer mu.Unlock()
			challengeID := string(chlng.GetChallengeId())
			challenges[challengeID]++
			return chlng
		},
		OnVerify: func(chlng *pb.Challenge, req *pb.AuthRequest) *pb.AuthResponse {
			challengeBytes := ChallengeBytes(chlng)
			if ed25519.Verify(req.GetPubkey(), challengeBytes, req.GetSignature()) {
				return &pb.AuthResponse{Success: true}
			}
			return &pb.AuthResponse{
				Success:      false,
				Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
				ErrorMessage: "invalid signature",
			}
		},
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	// Подключаемся последовательно, чтобы гарантировать сбор всех challenge
	for i := range numClients {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("generate key: %v", err)
		}
		_ = pub

		config := DefaultConnectionConfig()
		config.PrivateKey = priv
		config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

		conn := NewConnection(config)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := conn.Connect(ctx); err != nil {
			cancel()
			t.Fatalf("connect %d: %v", i, err)
		}

		_ = conn.Close()
		cancel()
	}

	// Проверяем, что все challenge уникальны
	mu.Lock()
	defer mu.Unlock()

	if len(challenges) != numClients {
		t.Errorf("expected %d unique challenges, got %d", numClients, len(challenges))
	}

	for id, count := range challenges {
		if count > 1 {
			t.Errorf("challenge %x was issued %d times (should be 1)", id[:8], count)
		}
	}

	t.Log("Auth parallel challenge isolation - PASS")
}

// TestIntegration_Auth_Parallel_NoRaceConditions проверяет отсутствие race conditions
// при параллельной аутентификации.
func TestIntegration_Auth_Parallel_NoRaceConditions(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	const numClients = 20

	var authCount atomic.Int32

	server := newParallelAuthServer(t, parallelAuthServerConfig{
		OnVerify: func(chlng *pb.Challenge, req *pb.AuthRequest) *pb.AuthResponse {
			challengeBytes := ChallengeBytes(chlng)
			if ed25519.Verify(req.GetPubkey(), challengeBytes, req.GetSignature()) {
				authCount.Add(1)
				return &pb.AuthResponse{Success: true}
			}
			return &pb.AuthResponse{
				Success:      false,
				Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
				ErrorMessage: "invalid signature",
			}
		},
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	// Все клиенты стартуют одновременно
	var wg sync.WaitGroup
	start := make(chan struct{})
	errCh := make(chan error, numClients)

	for i := range numClients {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()

			_, priv, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				errCh <- err
				return
			}

			config := DefaultConnectionConfig()
			config.PrivateKey = priv
			config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

			conn := NewConnection(config)

			// Ждём сигнала для синхронного старта
			<-start

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			if err := conn.Connect(ctx); err != nil {
				errCh <- err
				return
			}

			_ = conn.Close()
		}(i)
	}

	// Синхронный старт всех клиентов
	close(start)

	wg.Wait()
	close(errCh)

	var errs []error
	for err := range errCh {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		t.Errorf("got %d errors: %v", len(errs), errs[0])
	}

	if got := authCount.Load(); got != int32(numClients) {
		t.Errorf("expected %d successful auths, got %d", numClients, got)
	}

	t.Log("Auth parallel no race conditions - PASS")
}

// TestIntegration_Auth_Parallel_SequentialReconnect проверяет,
// что один клиент может последовательно переподключаться и получать новые challenge.
func TestIntegration_Auth_Parallel_SequentialReconnect(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	const reconnectCount = 5

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	var mu sync.Mutex
	challenges := make(map[string]bool)

	server := newParallelAuthServer(t, parallelAuthServerConfig{
		OnChallenge: func(chlng *pb.Challenge) *pb.Challenge {
			mu.Lock()
			defer mu.Unlock()
			challenges[string(chlng.GetChallengeId())] = true
			return chlng
		},
		OnVerify: func(chlng *pb.Challenge, req *pb.AuthRequest) *pb.AuthResponse {
			challengeBytes := ChallengeBytes(chlng)
			if ed25519.Verify(pubKey, challengeBytes, req.GetSignature()) {
				return &pb.AuthResponse{Success: true}
			}
			return &pb.AuthResponse{
				Success:      false,
				Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
				ErrorMessage: "invalid signature",
			}
		},
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	for i := range reconnectCount {
		config := DefaultConnectionConfig()
		config.PrivateKey = privKey
		config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

		conn := NewConnection(config)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := conn.Connect(ctx); err != nil {
			cancel()
			t.Fatalf("reconnect %d: %v", i, err)
		}

		if !conn.IsConnected() {
			t.Errorf("reconnect %d: expected connected", i)
		}

		_ = conn.Close()
		cancel()
	}

	// Все challenge должны быть уникальными
	mu.Lock()
	defer mu.Unlock()

	if len(challenges) != reconnectCount {
		t.Errorf("expected %d unique challenges, got %d", reconnectCount, len(challenges))
	}

	t.Log("Auth parallel sequential reconnect - PASS")
}

// TestIntegration_Auth_Parallel_MixedSuccessAndFailure проверяет,
// что сервер корректно обрабатывает смесь успешных и неуспешных аутентификаций.
func TestIntegration_Auth_Parallel_MixedSuccessAndFailure(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	const numClients = 10
	const failEvery = 3 // Каждый третий клиент "не знаем"

	// Сервер отклоняет каждого третьего клиента
	var clientNum atomic.Int32
	var successCount, failCount atomic.Int32

	server := newParallelAuthServer(t, parallelAuthServerConfig{
		OnVerify: func(chlng *pb.Challenge, req *pb.AuthRequest) *pb.AuthResponse {
			num := clientNum.Add(1)

			// Отклоняем каждого третьего
			if num%failEvery == 0 {
				failCount.Add(1)
				return &pb.AuthResponse{
					Success:      false,
					Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
					ErrorMessage: "simulated failure",
				}
			}

			// Остальных принимаем
			challengeBytes := ChallengeBytes(chlng)
			if ed25519.Verify(req.GetPubkey(), challengeBytes, req.GetSignature()) {
				successCount.Add(1)
				return &pb.AuthResponse{Success: true}
			}
			return &pb.AuthResponse{
				Success:      false,
				Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
				ErrorMessage: "invalid signature",
			}
		},
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	var wg sync.WaitGroup
	successClients := make(chan int, numClients)
	failedClients := make(chan int, numClients)

	for i := range numClients {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()

			_, priv, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				return
			}

			config := DefaultConnectionConfig()
			config.PrivateKey = priv
			config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

			conn := NewConnection(config)

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			if err := conn.Connect(ctx); err != nil {
				failedClients <- idx
				return
			}

			successClients <- idx
			_ = conn.Close()
		}(i)
	}

	wg.Wait()
	close(successClients)
	close(failedClients)

	var successList, failedList []int
	for idx := range successClients {
		successList = append(successList, idx)
	}
	for idx := range failedClients {
		failedList = append(failedList, idx)
	}

	expectedFailed := numClients / failEvery
	expectedSuccess := numClients - expectedFailed

	// Допускаем небольшое расхождение из-за race conditions в порядке обработки
	if len(successList) < expectedSuccess-1 || len(successList) > expectedSuccess+1 {
		t.Errorf("expected ~%d successful clients, got %d", expectedSuccess, len(successList))
	}

	t.Logf("Auth parallel mixed: success=%d, failed=%d - PASS", len(successList), len(failedList))
}

// TestIntegration_Auth_Parallel_StaggeredConnections проверяет
// постепенное подключение клиентов с небольшими задержками.
func TestIntegration_Auth_Parallel_StaggeredConnections(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	const numClients = 8
	const staggerInterval = 50 * time.Millisecond

	var authCount atomic.Int32

	server := newParallelAuthServer(t, parallelAuthServerConfig{
		OnVerify: func(chlng *pb.Challenge, req *pb.AuthRequest) *pb.AuthResponse {
			challengeBytes := ChallengeBytes(chlng)
			if ed25519.Verify(req.GetPubkey(), challengeBytes, req.GetSignature()) {
				authCount.Add(1)
				return &pb.AuthResponse{Success: true}
			}
			return &pb.AuthResponse{
				Success:      false,
				Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
				ErrorMessage: "invalid signature",
			}
		},
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]

	var wg sync.WaitGroup
	errCh := make(chan error, numClients)

	for i := range numClients {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()

			// Staggered start
			time.Sleep(time.Duration(idx) * staggerInterval)

			_, priv, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				errCh <- err
				return
			}

			config := DefaultConnectionConfig()
			config.PrivateKey = priv
			config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

			conn := NewConnection(config)

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			if err := conn.Connect(ctx); err != nil {
				errCh <- err
				return
			}

			_ = conn.Close()
		}(i)
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Errorf("client error: %v", err)
	}

	if got := authCount.Load(); got != int32(numClients) {
		t.Errorf("expected %d successful auths, got %d", numClients, got)
	}

	t.Log("Auth parallel staggered connections - PASS")
}

// ============================================================================
// Helper: Parallel Auth Test Server
// ============================================================================

type parallelAuthServerConfig struct {
	// OnChallenge позволяет модифицировать/отслеживать challenge.
	OnChallenge func(*pb.Challenge) *pb.Challenge

	// OnVerify позволяет кастомизировать верификацию.
	OnVerify func(challenge *pb.Challenge, request *pb.AuthRequest) *pb.AuthResponse
}

// newParallelAuthServer создаёт тестовый сервер для параллельной аутентификации.
// В отличие от newAuthTestServer, он может обрабатывать множество соединений.
func newParallelAuthServer(t *testing.T, config parallelAuthServerConfig) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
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
			return
		}

		// 2. Получаем auth request
		authMsg, err := receiveAuthMessage(ctx, conn)
		if err != nil {
			return
		}

		authReq := authMsg.GetAuthRequest()
		if authReq == nil {
			return
		}

		// 3. Верифицируем
		var response *pb.AuthResponse
		if config.OnVerify != nil {
			response = config.OnVerify(chlng, authReq)
		}

		if response == nil {
			response = &pb.AuthResponse{
				Success:      false,
				Error:        pb.AuthError_AUTH_ERROR_UNSPECIFIED,
				ErrorMessage: "no verifier configured",
			}
		}

		// 4. Отправляем response
		if err := sendAuthMessage(ctx, conn, &pb.AuthMessage{
			Message: &pb.AuthMessage_AuthResponse{AuthResponse: response},
		}); err != nil {
			return
		}

		// 5. Держим соединение открытым
		if response.GetSuccess() {
			time.Sleep(100 * time.Millisecond)
		}
	}))
}
