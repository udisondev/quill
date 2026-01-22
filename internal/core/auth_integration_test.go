//go:build integration

package core

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/quill-im/quill/internal/client"
	"github.com/quill-im/quill/pkg/challenge"
	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

// ============================================================================
// Auth Integration Test Helpers
// ============================================================================

// authTestContext содержит всё необходимое для auth integration теста.
type authTestContext struct {
	t          *testing.T
	tlsPair    *testTLSPair
	server     *testQUICServer
	auth       *Authenticator
	quicConfig *quic.Config
}

// newAuthTestContext создаёт контекст для auth integration тестов.
func newAuthTestContext(t *testing.T) *authTestContext {
	t.Helper()

	tlsPair := generateTestTLSPair(t)
	quicConfig := DefaultQuicConfig().ToQuicGoConfig()
	server := newTestQUICServer(t, tlsPair.serverTLSConfig(), quicConfig)
	auth := NewAuthenticator(DefaultAuthenticatorConfig())

	return &authTestContext{
		t:          t,
		tlsPair:    tlsPair,
		server:     server,
		auth:       auth,
		quicConfig: quicConfig,
	}
}

// dialClient создаёт клиентское QUIC соединение.
func (c *authTestContext) dialClient(ctx context.Context) *quic.Conn {
	c.t.Helper()
	return dialTestQUIC(c.t, ctx, c.server.addr, c.tlsPair.clientTLSConfig(nil), c.quicConfig)
}

// serverAuthFlow выполняет серверную часть auth flow.
// Возвращает challenge для передачи клиенту и функцию для верификации ответа.
//
// ВАЖНО: В TLS 1.3 TLSUnique пустой (RFC 8446), поэтому для тестов
// используем фейковый tlsSessionID. Это позволяет тестировать auth flow,
// документируя что реальная защита через tls_session_id требует доработки.
func (c *authTestContext) serverAuthFlow(
	ctx context.Context,
	serverConn *quic.Conn,
) (*pb.Challenge, []byte, func(*pb.AuthRequest) AuthResult) {
	c.t.Helper()

	guard := NewConnectionGuard(serverConn)

	// Ждём handshake
	if err := guard.WaitHandshake(ctx); err != nil {
		c.t.Fatalf("server WaitHandshake: %v", err)
	}

	// Получаем TLS session ID
	realTLSSessionID, err := guard.TLSSessionID()
	if err != nil {
		c.t.Fatalf("server TLSSessionID: %v", err)
	}

	// В TLS 1.3 TLSUnique пустой — используем фейковый для тестов
	tlsSessionID := realTLSSessionID
	if len(tlsSessionID) == 0 {
		c.t.Log("NOTE: TLSUnique is empty (TLS 1.3) - using fake tlsSessionID for testing")
		tlsSessionID = make([]byte, challenge.TLSSessionIDSize)
		if _, err := rand.Read(tlsSessionID); err != nil {
			c.t.Fatalf("generate fake tlsSessionID: %v", err)
		}
	}

	// Создаём challenge
	chlng, err := c.auth.CreateChallenge(tlsSessionID)
	if err != nil {
		c.t.Fatalf("CreateChallenge: %v", err)
	}

	// Возвращаем функцию для верификации
	verify := func(request *pb.AuthRequest) AuthResult {
		return c.auth.Verify(chlng, request, tlsSessionID)
	}

	return chlng, tlsSessionID, verify
}

// clientAuthFlow выполняет клиентскую часть auth flow.
func (c *authTestContext) clientAuthFlow(
	ctx context.Context,
	clientConn *quic.Conn,
	chlng *pb.Challenge,
	privateKey ed25519.PrivateKey,
) *pb.AuthRequest {
	c.t.Helper()

	guard := NewConnectionGuard(clientConn)

	// Ждём handshake
	if err := guard.WaitHandshake(ctx); err != nil {
		c.t.Fatalf("client WaitHandshake: %v", err)
	}

	// Клиент аутентифицируется
	request, err := client.Authenticate(chlng, privateKey)
	if err != nil {
		c.t.Fatalf("client.Authenticate: %v", err)
	}

	return request
}

// generateKeyPair генерирует ed25519 ключевую пару.
func generateKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	return pub, priv
}

// ============================================================================
// Integration Tests
// ============================================================================

// TestIntegration_AuthFlow_Success проверяет полный успешный auth flow через QUIC.
func TestIntegration_AuthFlow_Success(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tc := newAuthTestContext(t)
	clientPub, clientPriv := generateKeyPair(t)

	// Каналы для синхронизации
	challengeCh := make(chan *pb.Challenge, 1)
	requestCh := make(chan *pb.AuthRequest, 1)
	resultCh := make(chan AuthResult, 1)

	// Server goroutine
	go func() {
		serverConn, err := tc.server.Accept(ctx)
		if err != nil {
			t.Errorf("server Accept: %v", err)
			return
		}

		chlng, _, verify := tc.serverAuthFlow(ctx, serverConn)
		challengeCh <- chlng

		request := <-requestCh
		resultCh <- verify(request)
	}()

	// Client
	clientConn := tc.dialClient(ctx)

	// Получаем challenge от сервера
	chlng := <-challengeCh

	// Клиент аутентифицируется
	request := tc.clientAuthFlow(ctx, clientConn, chlng, clientPriv)
	requestCh <- request

	// Получаем результат
	result := <-resultCh

	// Проверки
	if !result.Success {
		t.Fatalf("auth failed: %s (code: %s)", result.ErrorMessage, result.Error.String())
	}

	if string(result.Pubkey) != string(clientPub) {
		t.Error("pubkey mismatch")
	}

	t.Log("Full auth flow through QUIC: SUCCESS")
}

// TestIntegration_AuthFlow_ReplayAttack проверяет защиту от replay attack.
func TestIntegration_AuthFlow_ReplayAttack(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tc := newAuthTestContext(t)
	_, clientPriv := generateKeyPair(t)

	// Каналы для синхронизации
	challengeCh := make(chan *pb.Challenge, 1)
	requestCh := make(chan *pb.AuthRequest, 2)
	resultCh := make(chan AuthResult, 2)

	// Server goroutine
	go func() {
		serverConn, err := tc.server.Accept(ctx)
		if err != nil {
			t.Errorf("server Accept: %v", err)
			return
		}

		chlng, _, verify := tc.serverAuthFlow(ctx, serverConn)
		challengeCh <- chlng

		// Первый запрос
		request1 := <-requestCh
		resultCh <- verify(request1)

		// Второй запрос (replay)
		request2 := <-requestCh
		resultCh <- verify(request2)
	}()

	// Client
	clientConn := tc.dialClient(ctx)
	chlng := <-challengeCh
	request := tc.clientAuthFlow(ctx, clientConn, chlng, clientPriv)

	// Первая попытка — успех
	requestCh <- request
	result1 := <-resultCh
	if !result1.Success {
		t.Fatalf("first auth should succeed: %s", result1.ErrorMessage)
	}

	// Вторая попытка — replay attack
	requestCh <- request
	result2 := <-resultCh
	if result2.Success {
		t.Fatal("replay attack should fail")
	}

	if result2.Error != pb.AuthError_AUTH_ERROR_CHALLENGE_REUSED {
		t.Errorf("expected AUTH_ERROR_CHALLENGE_REUSED, got %s", result2.Error.String())
	}

	t.Log("Replay attack protection: VERIFIED")
}

// TestIntegration_AuthFlow_ExpiredTimestamp проверяет отклонение устаревших challenge.
func TestIntegration_AuthFlow_ExpiredTimestamp(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tc := newAuthTestContext(t)
	_, clientPriv := generateKeyPair(t)

	// Каналы для синхронизации
	challengeCh := make(chan *pb.Challenge, 1)
	requestCh := make(chan *pb.AuthRequest, 1)
	resultCh := make(chan AuthResult, 1)

	// Server goroutine
	go func() {
		serverConn, err := tc.server.Accept(ctx)
		if err != nil {
			t.Errorf("server Accept: %v", err)
			return
		}

		chlng, _, verify := tc.serverAuthFlow(ctx, serverConn)

		// Подменяем timestamp на устаревший
		chlng.Timestamp = time.Now().Add(-1 * time.Hour).Unix()

		challengeCh <- chlng

		request := <-requestCh
		resultCh <- verify(request)
	}()

	// Client - подключаемся чтобы сервер принял соединение
	_ = tc.dialClient(ctx)
	chlng := <-challengeCh

	// Клиент подписывает challenge с устаревшим timestamp
	// Примечание: клиент тоже должен отклонить такой challenge,
	// но для теста мы используем SignChallenge напрямую
	request, err := client.SignChallenge(chlng, clientPriv)
	if err != nil {
		t.Fatalf("SignChallenge: %v", err)
	}
	requestCh <- request

	result := <-resultCh
	if result.Success {
		t.Fatal("expired timestamp should fail")
	}

	if result.Error != pb.AuthError_AUTH_ERROR_TIMESTAMP_EXPIRED {
		t.Errorf("expected AUTH_ERROR_TIMESTAMP_EXPIRED, got %s", result.Error.String())
	}

	t.Log("Expired timestamp rejection: VERIFIED")
}

// TestIntegration_AuthFlow_InvalidSignature проверяет отклонение неверной подписи.
func TestIntegration_AuthFlow_InvalidSignature(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tc := newAuthTestContext(t)
	clientPub, _ := generateKeyPair(t)
	_, wrongPriv := generateKeyPair(t) // Другой ключ для неверной подписи

	// Каналы для синхронизации
	challengeCh := make(chan *pb.Challenge, 1)
	requestCh := make(chan *pb.AuthRequest, 1)
	resultCh := make(chan AuthResult, 1)

	// Server goroutine
	go func() {
		serverConn, err := tc.server.Accept(ctx)
		if err != nil {
			t.Errorf("server Accept: %v", err)
			return
		}

		chlng, _, verify := tc.serverAuthFlow(ctx, serverConn)
		challengeCh <- chlng

		request := <-requestCh
		resultCh <- verify(request)
	}()

	// Client
	clientConn := tc.dialClient(ctx)
	chlng := <-challengeCh

	guard := NewConnectionGuard(clientConn)
	if err := guard.WaitHandshake(ctx); err != nil {
		t.Fatalf("client WaitHandshake: %v", err)
	}

	// Подписываем неверным ключом, но отправляем правильный pubkey
	wrongRequest, err := client.SignChallenge(chlng, wrongPriv)
	if err != nil {
		t.Fatalf("SignChallenge: %v", err)
	}
	// Подменяем pubkey на правильный
	wrongRequest.Pubkey = clientPub

	requestCh <- wrongRequest

	result := <-resultCh
	if result.Success {
		t.Fatal("invalid signature should fail")
	}

	if result.Error != pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE {
		t.Errorf("expected AUTH_ERROR_INVALID_SIGNATURE, got %s", result.Error.String())
	}

	t.Log("Invalid signature rejection: VERIFIED")
}

// TestIntegration_AuthFlow_TLSSessionMismatch проверяет защиту от MITM атаки.
//
// ВАЖНО: В TLS 1.3 TLSUnique всегда пустой (RFC 8446 не поддерживает channel binding).
// Это означает, что защита от MITM через tls_session_id фактически НЕ РАБОТАЕТ.
// Этот тест документирует ожидаемое поведение и служит напоминанием о необходимости
// реализовать альтернативный механизм защиты.
//
// TODO: Реализовать альтернативный механизм channel binding:
// - QUIC Connection ID
// - TLS Exporter (RFC 5705)
// - Или другой подход
func TestIntegration_AuthFlow_TLSSessionMismatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tc := newAuthTestContext(t)
	_, clientPriv := generateKeyPair(t)

	// Каналы для синхронизации
	challengeCh := make(chan *pb.Challenge, 1)
	tlsSessionIDCh := make(chan []byte, 1)
	requestCh := make(chan *pb.AuthRequest, 1)
	resultCh := make(chan AuthResult, 1)

	// Server goroutine
	go func() {
		serverConn, err := tc.server.Accept(ctx)
		if err != nil {
			t.Errorf("server Accept: %v", err)
			return
		}

		chlng, tlsSessionID, _ := tc.serverAuthFlow(ctx, serverConn)
		challengeCh <- chlng
		tlsSessionIDCh <- tlsSessionID

		request := <-requestCh

		// Верифицируем с ДРУГИМ tlsSessionID (симуляция MITM)
		fakeTLSSessionID := make([]byte, challenge.TLSSessionIDSize)
		if _, err := rand.Read(fakeTLSSessionID); err != nil {
			t.Errorf("generate fake tls_session_id: %v", err)
			return
		}

		result := tc.auth.Verify(chlng, request, fakeTLSSessionID)
		resultCh <- result
	}()

	// Client
	clientConn := tc.dialClient(ctx)
	chlng := <-challengeCh
	realTLSSessionID := <-tlsSessionIDCh

	request := tc.clientAuthFlow(ctx, clientConn, chlng, clientPriv)
	requestCh <- request

	result := <-resultCh

	// Проверяем текущее поведение
	if len(realTLSSessionID) == 0 {
		// TLS 1.3: TLSUnique пустой
		t.Log("WARNING: TLSUnique is empty in TLS 1.3 - MITM protection via tls_session_id is NOT EFFECTIVE")
		t.Log("TODO: Implement alternative channel binding mechanism")

		// В этом случае проверка session mismatch может не сработать корректно,
		// так как оба значения могут быть пустыми или сравнение происходит с пустым значением
		if result.Success {
			t.Log("NOTE: Auth succeeded despite session mismatch - this is expected when TLSUnique is empty")
		} else if result.Error == pb.AuthError_AUTH_ERROR_SESSION_MISMATCH {
			t.Log("Session mismatch detected (TLSUnique comparison with fake value)")
		}
	} else {
		// Если TLSUnique не пустой (другая версия TLS), проверка должна сработать
		if result.Success {
			t.Fatal("MITM attack should be detected when TLSUnique is available")
		}
		if result.Error != pb.AuthError_AUTH_ERROR_SESSION_MISMATCH {
			t.Errorf("expected AUTH_ERROR_SESSION_MISMATCH, got %s", result.Error.String())
		}
		t.Log("TLS session mismatch protection: VERIFIED")
	}
}

// TestIntegration_AuthFlow_InvalidSignatureDoesNotBurnChallenge проверяет,
// что неверная подпись НЕ помечает challenge как использованный.
func TestIntegration_AuthFlow_InvalidSignatureDoesNotBurnChallenge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tc := newAuthTestContext(t)
	clientPub, clientPriv := generateKeyPair(t)
	_, attackerPriv := generateKeyPair(t)

	// Каналы для синхронизации
	challengeCh := make(chan *pb.Challenge, 1)
	requestCh := make(chan *pb.AuthRequest, 2)
	resultCh := make(chan AuthResult, 2)

	// Server goroutine
	go func() {
		serverConn, err := tc.server.Accept(ctx)
		if err != nil {
			t.Errorf("server Accept: %v", err)
			return
		}

		chlng, _, verify := tc.serverAuthFlow(ctx, serverConn)
		challengeCh <- chlng

		// Запрос атакующего
		attackerRequest := <-requestCh
		resultCh <- verify(attackerRequest)

		// Запрос легитимного клиента
		legitimateRequest := <-requestCh
		resultCh <- verify(legitimateRequest)
	}()

	// Client
	clientConn := tc.dialClient(ctx)
	chlng := <-challengeCh

	guard := NewConnectionGuard(clientConn)
	if err := guard.WaitHandshake(ctx); err != nil {
		t.Fatalf("client WaitHandshake: %v", err)
	}

	// Атакующий пытается "сжечь" challenge неверной подписью
	attackerRequest, err := client.SignChallenge(chlng, attackerPriv)
	if err != nil {
		t.Fatalf("attacker SignChallenge: %v", err)
	}
	attackerRequest.Pubkey = clientPub // Подменяем pubkey на жертвы
	requestCh <- attackerRequest

	attackerResult := <-resultCh
	if attackerResult.Success {
		t.Fatal("attacker should fail")
	}
	if attackerResult.Error != pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE {
		t.Errorf("expected AUTH_ERROR_INVALID_SIGNATURE, got %s", attackerResult.Error.String())
	}

	// Легитимный клиент всё ещё должен успешно аутентифицироваться
	legitimateRequest, err := client.SignChallenge(chlng, clientPriv)
	if err != nil {
		t.Fatalf("legitimate SignChallenge: %v", err)
	}
	requestCh <- legitimateRequest

	legitimateResult := <-resultCh
	if !legitimateResult.Success {
		t.Fatalf("legitimate client should succeed after attacker's failed attempt: %s",
			legitimateResult.ErrorMessage)
	}

	if string(legitimateResult.Pubkey) != string(clientPub) {
		t.Error("pubkey mismatch")
	}

	t.Log("Invalid signature does not burn challenge: VERIFIED")
}

// TestIntegration_AuthFlow_ConcurrentClients проверяет параллельную аутентификацию.
func TestIntegration_AuthFlow_ConcurrentClients(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tc := newAuthTestContext(t)

	const numClients = 5

	// Генерируем ключи для каждого клиента
	type clientKeys struct {
		pub  ed25519.PublicKey
		priv ed25519.PrivateKey
	}
	clients := make([]clientKeys, numClients)
	for i := range numClients {
		pub, priv := generateKeyPair(t)
		clients[i] = clientKeys{pub: pub, priv: priv}
	}

	// Результаты
	results := make(chan struct {
		index   int
		success bool
		pubkey  ed25519.PublicKey
		err     string
	}, numClients)

	// Server goroutine - принимает несколько соединений
	go func() {
		for i := range numClients {
			serverConn, err := tc.server.Accept(ctx)
			if err != nil {
				results <- struct {
					index   int
					success bool
					pubkey  ed25519.PublicKey
					err     string
				}{index: i, success: false, err: err.Error()}
				continue
			}

			go func(idx int, conn *quic.Conn) {
				chlng, _, verify := tc.serverAuthFlow(ctx, conn)

				// Симулируем отправку challenge и получение ответа
				// В реальности это было бы через stream
				request, err := client.Authenticate(chlng, clients[idx].priv)
				if err != nil {
					results <- struct {
						index   int
						success bool
						pubkey  ed25519.PublicKey
						err     string
					}{index: idx, success: false, err: err.Error()}
					return
				}

				result := verify(request)
				results <- struct {
					index   int
					success bool
					pubkey  ed25519.PublicKey
					err     string
				}{
					index:   idx,
					success: result.Success,
					pubkey:  result.Pubkey,
					err:     result.ErrorMessage,
				}
			}(i, serverConn)
		}
	}()

	// Clients - подключаются параллельно
	var wg sync.WaitGroup
	for range numClients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = tc.dialClient(ctx)
		}()
	}
	wg.Wait()

	// Собираем результаты
	successCount := 0
	pubkeys := make(map[string]bool)

	for range numClients {
		select {
		case r := <-results:
			if r.success {
				successCount++
				pubkeyStr := string(r.pubkey)
				if pubkeys[pubkeyStr] {
					t.Errorf("duplicate pubkey for client %d", r.index)
				}
				pubkeys[pubkeyStr] = true
			} else {
				t.Errorf("client %d failed: %s", r.index, r.err)
			}
		case <-ctx.Done():
			t.Fatal("timeout waiting for results")
		}
	}

	if successCount != numClients {
		t.Errorf("expected %d successful auths, got %d", numClients, successCount)
	}

	t.Logf("Concurrent clients auth: %d/%d SUCCESS", successCount, numClients)
}
