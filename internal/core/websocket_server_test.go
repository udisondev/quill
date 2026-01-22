package core

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/quill-im/quill/internal/client"
	"github.com/quill-im/quill/pkg/challenge"
	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

// noopGossipBroadcaster для тестов.
type noopGossipBroadcaster struct{}

func (n *noopGossipBroadcaster) BroadcastConnect(_ Pubkey) error {
	return nil
}

func (n *noopGossipBroadcaster) BroadcastDisconnect(_ Pubkey) error {
	return nil
}

// testWebSocketServer создаёт тестовый HTTP сервер с WebSocket endpoint.
func testWebSocketServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	return httptest.NewServer(handler)
}

// dialTestWebSocket подключается к тестовому WebSocket серверу.
func dialTestWebSocket(t *testing.T, ctx context.Context, url string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	return conn
}

// sendAuthMessageClient отправляет AuthMessage через WebSocket (клиентская сторона).
func sendAuthMessageClient(t *testing.T, ctx context.Context, conn *websocket.Conn, msg *pb.AuthMessage) {
	t.Helper()

	data, err := proto.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal auth message: %v", err)
	}

	packet := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(packet[:4], uint32(len(data)))
	copy(packet[4:], data)

	if err := conn.Write(ctx, websocket.MessageBinary, packet); err != nil {
		t.Fatalf("write auth message: %v", err)
	}
}

// receiveAuthMessageClient получает AuthMessage через WebSocket (клиентская сторона).
func receiveAuthMessageClient(t *testing.T, ctx context.Context, conn *websocket.Conn) *pb.AuthMessage {
	t.Helper()

	msgType, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read auth message: %v", err)
	}

	if msgType != websocket.MessageBinary {
		t.Fatalf("unexpected message type: %v", msgType)
	}

	if len(data) < 4 {
		t.Fatalf("message too short: %d bytes", len(data))
	}

	length := binary.BigEndian.Uint32(data[:4])
	if uint32(len(data)-4) < length {
		t.Fatalf("incomplete message: got %d, expected %d", len(data)-4, length)
	}

	msg := &pb.AuthMessage{}
	if err := proto.Unmarshal(data[4:4+length], msg); err != nil {
		t.Fatalf("unmarshal auth message: %v", err)
	}

	return msg
}

// generateTestKeyPair генерирует ed25519 ключевую пару для тестов.
func generateTestKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	return pub, priv
}

// makeFakeTLSSessionID создаёт фейковый TLS session ID для тестов.
func makeFakeTLSSessionID(t *testing.T) []byte {
	t.Helper()
	id := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(id); err != nil {
		t.Fatalf("generate tls_session_id: %v", err)
	}
	return id
}

func TestWebSocketServer_SendReceiveAuthMessage(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())
	connStore := NewClientConnectionStore(&noopGossipBroadcaster{})

	// Создаём challenge для теста
	tlsSessionID := makeFakeTLSSessionID(t)
	chlng, err := auth.CreateChallenge(tlsSessionID)
	if err != nil {
		t.Fatalf("CreateChallenge: %v", err)
	}

	// Создаём WebSocket сервер
	config := DefaultWebSocketServerConfig()
	wsServer := NewWebSocketServer(config, auth, connStore, nil)

	// Тестовый HTTP handler
	server := testWebSocketServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("websocket.Accept: %v", err)
			return
		}
		defer func() {
			if err := conn.Close(websocket.StatusNormalClosure, "test done"); err != nil {
				t.Logf("close websocket: %v", err)
			}
		}()

		remoteAddr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12345}
		guard := NewWebSocketConnGuard(conn, remoteAddr, nil)
		ctx := context.Background()

		// Отправляем challenge
		if err := wsServer.sendAuthMessage(ctx, guard, &pb.AuthMessage{
			Message: &pb.AuthMessage_Challenge{Challenge: chlng},
		}); err != nil {
			t.Errorf("sendAuthMessage: %v", err)
			return
		}

		// Получаем auth request
		authMsg, err := wsServer.receiveAuthMessage(ctx, guard)
		if err != nil {
			t.Errorf("receiveAuthMessage: %v", err)
			return
		}

		if authMsg.GetAuthRequest() == nil {
			t.Errorf("expected auth_request, got %T", authMsg.GetMessage())
		}
	})
	defer server.Close()

	// Клиентская сторона
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wsURL := "ws" + server.URL[4:] // http:// -> ws://
	conn := dialTestWebSocket(t, ctx, wsURL)
	defer func() {
		if err := conn.Close(websocket.StatusNormalClosure, "test done"); err != nil {
			t.Logf("close websocket: %v", err)
		}
	}()

	// Получаем challenge
	challengeMsg := receiveAuthMessageClient(t, ctx, conn)
	if challengeMsg.GetChallenge() == nil {
		t.Fatalf("expected challenge, got %T", challengeMsg.GetMessage())
	}

	// Отправляем auth request
	_, privkey := generateTestKeyPair(t)
	authReq, err := client.SignChallenge(challengeMsg.GetChallenge(), privkey)
	if err != nil {
		t.Fatalf("SignChallenge: %v", err)
	}

	sendAuthMessageClient(t, ctx, conn, &pb.AuthMessage{
		Message: &pb.AuthMessage_AuthRequest{AuthRequest: authReq},
	})
}

func TestWebSocketServer_Authenticate_Success(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())
	connStore := NewClientConnectionStore(&noopGossipBroadcaster{})
	ctx := context.Background()

	config := DefaultWebSocketServerConfig()
	wsServer := NewWebSocketServer(config, auth, connStore, nil)

	// Генерируем ключи клиента
	clientPub, clientPriv := generateTestKeyPair(t)

	// Канал для результата аутентификации
	resultCh := make(chan struct {
		pubkey Pubkey
		err    error
	}, 1)

	// Создаём тестовый сервер
	server := testWebSocketServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			resultCh <- struct {
				pubkey Pubkey
				err    error
			}{err: err}
			return
		}

		remoteAddr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12345}
		// Создаём guard с фейковым TLS state (для тестов)
		tlsState := &tls.ConnectionState{
			ServerName:  "test.example.com",
			Version:     tls.VersionTLS13,
			CipherSuite: tls.TLS_AES_256_GCM_SHA384,
		}
		guard := NewWebSocketConnGuard(conn, remoteAddr, tlsState)

		authCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()

		pubkey, err := wsServer.authenticate(authCtx, guard)
		resultCh <- struct {
			pubkey Pubkey
			err    error
		}{pubkey: pubkey, err: err}
	})
	defer server.Close()

	// Клиент
	clientCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	wsURL := "ws" + server.URL[4:]
	conn := dialTestWebSocket(t, clientCtx, wsURL)
	defer func() {
		if err := conn.Close(websocket.StatusNormalClosure, "test done"); err != nil {
			t.Logf("close websocket: %v", err)
		}
	}()

	// 1. Получаем challenge
	challengeMsg := receiveAuthMessageClient(t, clientCtx, conn)
	chlng := challengeMsg.GetChallenge()
	if chlng == nil {
		t.Fatalf("expected challenge, got %T", challengeMsg.GetMessage())
	}

	// 2. Подписываем и отправляем auth request
	authReq, err := client.SignChallenge(chlng, clientPriv)
	if err != nil {
		t.Fatalf("SignChallenge: %v", err)
	}

	sendAuthMessageClient(t, clientCtx, conn, &pb.AuthMessage{
		Message: &pb.AuthMessage_AuthRequest{AuthRequest: authReq},
	})

	// 3. Получаем auth response
	responseMsg := receiveAuthMessageClient(t, clientCtx, conn)
	authResp := responseMsg.GetAuthResponse()
	if authResp == nil {
		t.Fatalf("expected auth_response, got %T", responseMsg.GetMessage())
	}

	if !authResp.GetSuccess() {
		t.Errorf("auth failed: %s (code: %s)", authResp.GetErrorMessage(), authResp.GetError().String())
	}

	// 4. Проверяем результат на сервере
	result := <-resultCh
	if result.err != nil {
		t.Fatalf("server auth error: %v", result.err)
	}

	// Проверяем pubkey
	if string(result.pubkey[:]) != string(clientPub) {
		t.Errorf("pubkey mismatch")
	}
}

func TestWebSocketServer_Authenticate_InvalidSignature(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())
	connStore := NewClientConnectionStore(&noopGossipBroadcaster{})
	ctx := context.Background()

	config := DefaultWebSocketServerConfig()
	wsServer := NewWebSocketServer(config, auth, connStore, nil)

	// Ключи — клиент использует один pubkey, но подписывает другим privkey
	clientPub, _ := generateTestKeyPair(t)
	_, wrongPriv := generateTestKeyPair(t)

	// Канал для результата
	resultCh := make(chan error, 1)

	server := testWebSocketServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			resultCh <- err
			return
		}

		remoteAddr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12345}
		tlsState := &tls.ConnectionState{
			ServerName:  "test.example.com",
			Version:     tls.VersionTLS13,
			CipherSuite: tls.TLS_AES_256_GCM_SHA384,
		}
		guard := NewWebSocketConnGuard(conn, remoteAddr, tlsState)

		authCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()

		_, err = wsServer.authenticate(authCtx, guard)
		resultCh <- err
	})
	defer server.Close()

	// Клиент
	clientCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	wsURL := "ws" + server.URL[4:]
	conn := dialTestWebSocket(t, clientCtx, wsURL)
	defer func() {
		if err := conn.Close(websocket.StatusNormalClosure, "test done"); err != nil {
			t.Logf("close websocket: %v", err)
		}
	}()

	// Получаем challenge
	challengeMsg := receiveAuthMessageClient(t, clientCtx, conn)
	chlng := challengeMsg.GetChallenge()

	// Подписываем неправильным ключом, но отправляем правильный pubkey
	wrongAuthReq, err := client.SignChallenge(chlng, wrongPriv)
	if err != nil {
		t.Fatalf("SignChallenge: %v", err)
	}
	wrongAuthReq.Pubkey = clientPub // подменяем pubkey

	sendAuthMessageClient(t, clientCtx, conn, &pb.AuthMessage{
		Message: &pb.AuthMessage_AuthRequest{AuthRequest: wrongAuthReq},
	})

	// Получаем auth response
	responseMsg := receiveAuthMessageClient(t, clientCtx, conn)
	authResp := responseMsg.GetAuthResponse()
	if authResp == nil {
		t.Fatalf("expected auth_response, got %T", responseMsg.GetMessage())
	}

	// Должен быть отказ с ошибкой INVALID_SIGNATURE
	if authResp.GetSuccess() {
		t.Error("auth should fail for invalid signature")
	}

	if authResp.GetError() != pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE {
		t.Errorf("expected AUTH_ERROR_INVALID_SIGNATURE, got %s", authResp.GetError().String())
	}

	// Проверяем что сервер вернул ошибку
	err = <-resultCh
	if err == nil {
		t.Error("server should return error for invalid signature")
	}
}

func TestWebSocketServer_Authenticate_ReplayAttack(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())
	connStore := NewClientConnectionStore(&noopGossipBroadcaster{})

	config := DefaultWebSocketServerConfig()
	wsServer := NewWebSocketServer(config, auth, connStore, nil)

	clientPub, clientPriv := generateTestKeyPair(t)

	// Первое соединение — успешная аутентификация
	var capturedChallenge *pb.Challenge
	var capturedAuthReq *pb.AuthRequest

	// Канал для синхронизации
	firstDone := make(chan struct{})

	server := testWebSocketServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("websocket.Accept: %v", err)
			return
		}

		remoteAddr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12345}
		tlsState := &tls.ConnectionState{
			ServerName:  "test.example.com",
			Version:     tls.VersionTLS13,
			CipherSuite: tls.TLS_AES_256_GCM_SHA384,
		}
		guard := NewWebSocketConnGuard(conn, remoteAddr, tlsState)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		pubkey, err := wsServer.authenticate(ctx, guard)
		if err != nil {
			// Для второго соединения ожидаем ошибку
			return
		}

		if string(pubkey[:]) != string(clientPub) {
			t.Errorf("pubkey mismatch")
		}

		close(firstDone)
	})
	defer server.Close()

	// Первый клиент — успешная аутентификация
	ctx1, cancel1 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel1()

	wsURL := "ws" + server.URL[4:]
	conn1 := dialTestWebSocket(t, ctx1, wsURL)

	// Получаем challenge
	challengeMsg := receiveAuthMessageClient(t, ctx1, conn1)
	capturedChallenge = challengeMsg.GetChallenge()

	// Подписываем
	authReq, err := client.SignChallenge(capturedChallenge, clientPriv)
	if err != nil {
		t.Fatalf("SignChallenge: %v", err)
	}
	capturedAuthReq = authReq

	sendAuthMessageClient(t, ctx1, conn1, &pb.AuthMessage{
		Message: &pb.AuthMessage_AuthRequest{AuthRequest: authReq},
	})

	// Получаем успешный response
	responseMsg := receiveAuthMessageClient(t, ctx1, conn1)
	if !responseMsg.GetAuthResponse().GetSuccess() {
		t.Fatalf("first auth should succeed")
	}

	if err := conn1.Close(websocket.StatusNormalClosure, "done"); err != nil {
		t.Logf("close conn1: %v", err)
	}

	<-firstDone

	// Второй клиент — попытка replay (используем тот же challenge/request)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()

	conn2 := dialTestWebSocket(t, ctx2, wsURL)
	defer func() {
		if err := conn2.Close(websocket.StatusNormalClosure, "done"); err != nil {
			t.Logf("close conn2: %v", err)
		}
	}()

	// Получаем НОВЫЙ challenge от сервера
	challengeMsg2 := receiveAuthMessageClient(t, ctx2, conn2)
	_ = challengeMsg2.GetChallenge() // новый challenge

	// НО отправляем СТАРЫЙ auth request (с challenge_id из первого соединения)
	// Это не совсем replay на challenge_id (потому что challenge новый),
	// но signature была создана для старого challenge
	sendAuthMessageClient(t, ctx2, conn2, &pb.AuthMessage{
		Message: &pb.AuthMessage_AuthRequest{AuthRequest: capturedAuthReq},
	})

	// Должен быть отказ (signature для другого challenge)
	responseMsg2 := receiveAuthMessageClient(t, ctx2, conn2)
	if responseMsg2.GetAuthResponse().GetSuccess() {
		t.Error("replay attack should fail")
	}
}

func TestWebSocketServer_NewWebSocketServer_WithRouter(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())
	connStore := NewClientConnectionStore(&noopGossipBroadcaster{})
	connMap := NewConnMap()

	// Создаём mock sender и deliverer
	mockSender := &mockNodeSender{}
	mockDeliverer := &mockLocalDeliverer{}

	router := NewRouter(RouterConfig{NodeID: "test-node"}, connMap, mockSender, mockDeliverer)

	config := DefaultWebSocketServerConfig()
	wsServer := NewWebSocketServer(config, auth, connStore, router)

	if wsServer.router != router {
		t.Error("router not set correctly")
	}
}

func TestParseRemoteAddr(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		xff        string
		xRealIP    string
		wantIP     string
	}{
		{
			name:       "direct connection",
			remoteAddr: "192.168.1.100:12345",
			wantIP:     "192.168.1.100",
		},
		{
			name:       "X-Forwarded-For",
			remoteAddr: "10.0.0.1:12345",
			xff:        "203.0.113.195",
			wantIP:     "203.0.113.195",
		},
		{
			name:       "X-Real-IP",
			remoteAddr: "10.0.0.1:12345",
			xRealIP:    "198.51.100.178",
			wantIP:     "198.51.100.178",
		},
		{
			name:       "X-Forwarded-For takes precedence over X-Real-IP",
			remoteAddr: "10.0.0.1:12345",
			xff:        "203.0.113.195",
			xRealIP:    "198.51.100.178",
			wantIP:     "203.0.113.195",
		},
		{
			name:       "X-Forwarded-For with multiple IPs",
			remoteAddr: "10.0.0.1:12345",
			xff:        "203.0.113.195, 70.41.3.18, 150.172.238.178",
			wantIP:     "203.0.113.195",
		},
		{
			name:       "X-Forwarded-For with spaces",
			remoteAddr: "10.0.0.1:12345",
			xff:        "  203.0.113.195  ,  70.41.3.18  ",
			wantIP:     "203.0.113.195",
		},
		{
			name:       "X-Forwarded-For invalid IP fallback to RemoteAddr",
			remoteAddr: "192.168.1.100:12345",
			xff:        "invalid-ip",
			wantIP:     "192.168.1.100",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/ws", nil)
			req.RemoteAddr = tt.remoteAddr
			if tt.xff != "" {
				req.Header.Set("X-Forwarded-For", tt.xff)
			}
			if tt.xRealIP != "" {
				req.Header.Set("X-Real-IP", tt.xRealIP)
			}

			addr := parseRemoteAddr(req)
			tcpAddr, ok := addr.(*net.TCPAddr)
			if !ok {
				t.Fatalf("expected *net.TCPAddr, got %T", addr)
			}

			if tcpAddr.IP.String() != tt.wantIP {
				t.Errorf("IP = %s, want %s", tcpAddr.IP.String(), tt.wantIP)
			}
		})
	}
}

func TestDefaultWebSocketServerConfig(t *testing.T) {
	cfg := DefaultWebSocketServerConfig()

	if cfg.Addr != ":8443" {
		t.Errorf("Addr = %q, want %q", cfg.Addr, ":8443")
	}
	if cfg.ReadTimeout != 30*time.Second {
		t.Errorf("ReadTimeout = %v, want 30s", cfg.ReadTimeout)
	}
	if cfg.WriteTimeout != 30*time.Second {
		t.Errorf("WriteTimeout = %v, want 30s", cfg.WriteTimeout)
	}
	if cfg.IdleTimeout != 30*time.Second {
		t.Errorf("IdleTimeout = %v, want 30s", cfg.IdleTimeout)
	}
	if cfg.MaxMessageSize != 64*1024 {
		t.Errorf("MaxMessageSize = %d, want %d", cfg.MaxMessageSize, 64*1024)
	}
	if cfg.Path != "/ws" {
		t.Errorf("Path = %q, want %q", cfg.Path, "/ws")
	}
}

func TestNewWebSocketServer_DefaultPath(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())
	connStore := NewClientConnectionStore(&noopGossipBroadcaster{})

	// Конфиг с пустым Path
	config := WebSocketServerConfig{
		Addr: ":8443",
		Path: "", // пустой
	}

	wsServer := NewWebSocketServer(config, auth, connStore, nil)

	// Path должен быть установлен в "/ws"
	if wsServer.config.Path != "/ws" {
		t.Errorf("Path = %q, want %q", wsServer.config.Path, "/ws")
	}
}

func TestWebSocketServer_Start_AlreadyRunning(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())
	connStore := NewClientConnectionStore(&noopGossipBroadcaster{})

	config := DefaultWebSocketServerConfig()
	config.Addr = "127.0.0.1:0" // random port

	wsServer := NewWebSocketServer(config, auth, connStore, nil)

	// Симулируем running состояние
	wsServer.mu.Lock()
	wsServer.running = true
	wsServer.mu.Unlock()

	// Start должен вернуть ошибку
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	err := wsServer.Start(ctx)
	if err == nil {
		t.Error("Start() should return error when already running")
	}

	if err.Error() != "server already running" {
		t.Errorf("Start() error = %q, want %q", err.Error(), "server already running")
	}
}

func TestWebSocketServer_Shutdown_NotRunning(t *testing.T) {
	auth := NewAuthenticator(DefaultAuthenticatorConfig())
	connStore := NewClientConnectionStore(&noopGossipBroadcaster{})

	config := DefaultWebSocketServerConfig()
	wsServer := NewWebSocketServer(config, auth, connStore, nil)

	// Shutdown когда не running должен вернуть nil
	err := wsServer.Shutdown(context.Background())
	if err != nil {
		t.Errorf("Shutdown() when not running = %v, want nil", err)
	}

	// Повторный Shutdown тоже должен вернуть nil (idempotent)
	err = wsServer.Shutdown(context.Background())
	if err != nil {
		t.Errorf("second Shutdown() = %v, want nil", err)
	}
}
