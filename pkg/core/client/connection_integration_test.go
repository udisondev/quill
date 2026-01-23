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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/quill-im/quill/pkg/challenge"
	pb "github.com/quill-im/quill/pkg/core/proto/v1"
)

// testServerState отслеживает состояние тестового сервера.
type testServerState struct {
	connectionsAccepted atomic.Int32
	connectionsClosed   atomic.Int32
	authSuccessful      atomic.Int32
	closedGracefully    atomic.Bool
	lastCloseStatus     atomic.Int64
}

// integrationTestServer создаёт интеграционный тестовый сервер.
type integrationTestServer struct {
	server *httptest.Server
	state  *testServerState
}

// newIntegrationTestServer создаёт новый тестовый сервер.
func newIntegrationTestServer(t *testing.T, handler func(conn *websocket.Conn, r *http.Request, state *testServerState)) *integrationTestServer {
	t.Helper()

	state := &testServerState{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("websocket accept: %v", err)
			return
		}
		state.connectionsAccepted.Add(1)

		handler(conn, r, state)
	}))

	return &integrationTestServer{
		server: server,
		state:  state,
	}
}

func (s *integrationTestServer) URL() string {
	return "ws" + s.server.URL[4:]
}

func (s *integrationTestServer) Close() {
	s.server.Close()
}

// serverSendAuthMessageIntegration отправляет AuthMessage (серверная сторона).
func serverSendAuthMessageIntegration(ctx context.Context, conn *websocket.Conn, msg *pb.AuthMessage) error {
	data, err := proto.Marshal(msg)
	if err != nil {
		return err
	}

	packet := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(packet[:4], uint32(len(data)))
	copy(packet[4:], data)

	return conn.Write(ctx, websocket.MessageBinary, packet)
}

// serverReceiveAuthMessageIntegration получает AuthMessage (серверная сторона).
func serverReceiveAuthMessageIntegration(ctx context.Context, conn *websocket.Conn) (*pb.AuthMessage, error) {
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

// createTestChallengeIntegration создаёт challenge для интеграционных тестов.
func createTestChallengeIntegration(t *testing.T) *pb.Challenge {
	t.Helper()

	random := make([]byte, challenge.RandomSize)
	if _, err := rand.Read(random); err != nil {
		t.Fatalf("generate random: %v", err)
	}

	tlsSessionID := make([]byte, challenge.TLSSessionIDSize)
	if _, err := rand.Read(tlsSessionID); err != nil {
		t.Fatalf("generate tls session id: %v", err)
	}

	challengeID := make([]byte, challenge.IDSize)
	if _, err := rand.Read(challengeID); err != nil {
		t.Fatalf("generate challenge id: %v", err)
	}

	return &pb.Challenge{
		Random:       random,
		TlsSessionId: tlsSessionID,
		Timestamp:    time.Now().Unix(),
		ChallengeId:  challengeID,
	}
}

// performServerAuthIntegration выполняет аутентификацию на стороне сервера.
func performServerAuthIntegration(t *testing.T, ctx context.Context, conn *websocket.Conn, pubKey ed25519.PublicKey) error {
	t.Helper()

	// Отправляем challenge
	chlng := createTestChallengeIntegration(t)
	if err := serverSendAuthMessageIntegration(ctx, conn, &pb.AuthMessage{
		Message: &pb.AuthMessage_Challenge{Challenge: chlng},
	}); err != nil {
		return err
	}

	// Получаем auth request
	authMsg, err := serverReceiveAuthMessageIntegration(ctx, conn)
	if err != nil {
		return err
	}

	authReq := authMsg.GetAuthRequest()
	if authReq == nil {
		return errors.New("expected auth request")
	}

	// Верифицируем
	challengeBytes := ChallengeBytes(chlng)
	if !ed25519.Verify(pubKey, challengeBytes, authReq.GetSignature()) {
		// Отправляем отказ
		_ = serverSendAuthMessageIntegration(ctx, conn, &pb.AuthMessage{
			Message: &pb.AuthMessage_AuthResponse{
				AuthResponse: &pb.AuthResponse{
					Success:      false,
					Error:        pb.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
					ErrorMessage: "invalid signature",
				},
			},
		})
		return errors.New("invalid signature")
	}

	// Отправляем успех
	return serverSendAuthMessageIntegration(ctx, conn, &pb.AuthMessage{
		Message: &pb.AuthMessage_AuthResponse{
			AuthResponse: &pb.AuthResponse{Success: true},
		},
	})
}

// ===========================================================================
// Integration Test: Graceful Close (bd-180)
// ===========================================================================

func TestIntegration_Connection_GracefulClose(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	serverDone := make(chan struct{})
	ts := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		defer close(serverDone)

		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			t.Errorf("server auth: %v", err)
			return
		}
		state.authSuccessful.Add(1)

		// Читаем сообщения до закрытия
		for {
			_, _, err := conn.Read(ctx)
			if err != nil {
				// Проверяем что это graceful close
				var closeErr websocket.CloseError
				if errors.As(err, &closeErr) {
					state.lastCloseStatus.Store(int64(closeErr.Code))
					state.closedGracefully.Store(closeErr.Code == websocket.StatusNormalClosure)
				}
				break
			}
		}
		state.connectionsClosed.Add(1)
	})
	defer ts.Close()

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: ts.URL()}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Подключаемся
	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Проверяем что соединение активно
	if !conn.IsConnected() {
		t.Fatal("expected connected")
	}

	// Graceful close
	if err := conn.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Проверяем что соединение закрыто
	if conn.IsConnected() {
		t.Error("expected disconnected after close")
	}

	// Ждём завершения сервера
	select {
	case <-serverDone:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not finish")
	}

	// Проверяем состояние сервера
	if ts.state.authSuccessful.Load() != 1 {
		t.Errorf("expected 1 successful auth, got %d", ts.state.authSuccessful.Load())
	}
	if ts.state.connectionsClosed.Load() != 1 {
		t.Errorf("expected 1 closed connection, got %d", ts.state.connectionsClosed.Load())
	}
}

func TestIntegration_Connection_DoubleClose(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	ts := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)

		// Читаем до закрытия
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				break
			}
		}
	})
	defer ts.Close()

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: ts.URL()}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Первое закрытие
	if err := conn.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}

	// Второе закрытие — не должно возвращать ошибку (idempotent)
	if err := conn.Close(); err != nil {
		t.Errorf("second close should not error, got: %v", err)
	}

	// Третье закрытие тоже
	if err := conn.Close(); err != nil {
		t.Errorf("third close should not error, got: %v", err)
	}
}

func TestIntegration_Connection_CloseBeforeConnect(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey

	conn := NewConnection(config)

	// Close на неподключённом соединении — не должно паниковать
	if err := conn.Close(); err != nil {
		t.Errorf("close before connect should not error, got: %v", err)
	}
}

// ===========================================================================
// Integration Test: Reconnection (bd-1hf)
// ===========================================================================

func TestIntegration_Connection_Reconnect(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	ts := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)

		// Читаем до закрытия
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				break
			}
		}
		state.connectionsClosed.Add(1)
	})
	defer ts.Close()

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: ts.URL()}}
	config.ReconnectInterval = 100 * time.Millisecond // короткий интервал для теста

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Первое подключение
	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("first connect: %v", err)
	}

	if !conn.IsConnected() {
		t.Fatal("expected connected after first connect")
	}

	// Reconnect
	if err := conn.Reconnect(ctx); err != nil {
		t.Fatalf("reconnect: %v", err)
	}

	if !conn.IsConnected() {
		t.Fatal("expected connected after reconnect")
	}

	// Cleanup
	if err := conn.Close(); err != nil {
		t.Logf("close: %v", err)
	}

	// Даём серверу время обработать
	time.Sleep(100 * time.Millisecond)

	// Проверяем что было 2 аутентификации (1 начальная + 1 после reconnect)
	if ts.state.authSuccessful.Load() != 2 {
		t.Errorf("expected 2 successful auths, got %d", ts.state.authSuccessful.Load())
	}
}

func TestIntegration_Connection_ReconnectAfterServerDisconnect(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	connectionCount := atomic.Int32{}
	disconnectFirst := atomic.Bool{}

	ts := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)
		count := connectionCount.Add(1)

		// Первое соединение — закрываем со стороны сервера
		if count == 1 {
			disconnectFirst.Store(true)
			// Закрываем соединение сервером
			_ = conn.Close(websocket.StatusGoingAway, "server disconnect")
			return
		}

		// Второе соединение — работаем нормально
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				break
			}
		}
	})
	defer ts.Close()

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: ts.URL()}}
	config.ReconnectInterval = 100 * time.Millisecond

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Первое подключение
	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("first connect: %v", err)
	}

	// Ждём пока сервер отключит нас
	time.Sleep(200 * time.Millisecond)

	if !disconnectFirst.Load() {
		t.Fatal("expected server to disconnect first connection")
	}

	// Reconnect после отключения сервером
	if err := conn.Reconnect(ctx); err != nil {
		t.Fatalf("reconnect: %v", err)
	}

	if !conn.IsConnected() {
		t.Fatal("expected connected after reconnect")
	}

	// Cleanup
	_ = conn.Close()

	if connectionCount.Load() != 2 {
		t.Errorf("expected 2 connections, got %d", connectionCount.Load())
	}
}

func TestIntegration_Connection_ReconnectContextCancel(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	ts := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}

		for {
			if _, _, err := conn.Read(ctx); err != nil {
				break
			}
		}
	})
	defer ts.Close()

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: ts.URL()}}
	config.ReconnectInterval = 5 * time.Second // длинный интервал

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Подключаемся
	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Создаём контекст для reconnect и сразу отменяем
	reconnectCtx, reconnectCancel := context.WithCancel(context.Background())
	reconnectCancel() // отменяем сразу

	// Reconnect должен вернуть context.Canceled во время ожидания ReconnectInterval
	err = conn.Reconnect(reconnectCtx)
	if err == nil {
		t.Error("expected error from reconnect with canceled context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got: %v", err)
	}
}

// ===========================================================================
// Integration Test: Multiple nodes fallback (bd-1hf related)
// ===========================================================================

func TestIntegration_Connection_MultipleNodesFallback(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	connectedNode := atomic.Int32{}

	// Первый сервер — закрывает соединение сразу
	ts1 := newIntegrationTestServer(t, func(conn *websocket.Conn, _ *http.Request, _ *testServerState) {
		// Сразу закрываем — эмулируем проблему
		_ = conn.Close(websocket.StatusGoingAway, "not available")
	})
	defer ts1.Close()

	// Второй сервер — работает нормально
	ts2 := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)
		connectedNode.Store(2)

		for {
			if _, _, err := conn.Read(ctx); err != nil {
				break
			}
		}
	})
	defer ts2.Close()

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{
		{WebSocketURL: ts1.URL()}, // первая нода — проблемная
		{WebSocketURL: ts2.URL()}, // вторая нода — рабочая
	}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Должен подключиться ко второй ноде
	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	if !conn.IsConnected() {
		t.Fatal("expected connected")
	}

	// Проверяем что подключились ко второй ноде
	if connectedNode.Load() != 2 {
		t.Errorf("expected to connect to node 2, connected to node %d", connectedNode.Load())
	}

	_ = conn.Close()
}

// ===========================================================================
// Integration Test: Send/Receive after connect (smoke test)
// ===========================================================================

func TestIntegration_Connection_SendReceive(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	receivedEnvelopes := make(chan *pb.Envelope, 10)

	ts := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)

		// Читаем Envelope сообщения
		for {
			msgType, data, err := conn.Read(ctx)
			if err != nil {
				break
			}

			if msgType != websocket.MessageBinary {
				continue
			}

			if len(data) < 4 {
				continue
			}

			length := binary.BigEndian.Uint32(data[:4])
			if uint32(len(data)-4) < length {
				continue
			}

			env := &pb.Envelope{}
			if err := proto.Unmarshal(data[4:4+length], env); err != nil {
				continue
			}

			receivedEnvelopes <- env

			// Echo back
			_ = conn.Write(ctx, websocket.MessageBinary, data)
		}
	})
	defer ts.Close()

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: ts.URL()}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close() }()

	// Отправляем тестовый Envelope
	testEnv := &pb.Envelope{
		ToPubkey: []byte("test-recipient"),
		Nonce:    12345,
		Payload:  []byte("hello world"),
	}

	if err := conn.Send(ctx, testEnv); err != nil {
		t.Fatalf("send: %v", err)
	}

	// Проверяем что сервер получил
	select {
	case received := <-receivedEnvelopes:
		if string(received.GetToPubkey()) != string(testEnv.GetToPubkey()) {
			t.Errorf("to_pubkey mismatch: got %q, want %q", received.GetToPubkey(), testEnv.GetToPubkey())
		}
		if string(received.GetPayload()) != string(testEnv.GetPayload()) {
			t.Errorf("payload mismatch: got %q, want %q", received.GetPayload(), testEnv.GetPayload())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for envelope")
	}

	// Получаем echo
	echoEnv, err := conn.Receive(ctx)
	if err != nil {
		t.Fatalf("receive: %v", err)
	}

	if string(echoEnv.GetPayload()) != string(testEnv.GetPayload()) {
		t.Errorf("echo payload mismatch: got %q, want %q", echoEnv.GetPayload(), testEnv.GetPayload())
	}
}

// ===========================================================================
// Integration Test: Connection Migration (bd-rgg)
// ===========================================================================

// waitForCondition выполняет polling до выполнения условия или таймаута.
func waitForCondition(t *testing.T, timeout time.Duration, condition func() bool) bool {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func TestIntegration_Connection_MigrationOnNodeFailure(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	var node1ConnectedOnce sync.Once
	node1Connected := make(chan struct{})
	var node2ConnectedOnce sync.Once
	node2Connected := make(chan struct{})
	connectedNode := atomic.Int32{}

	// Первая нода — принимает соединение, потом "падает"
	ts1 := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)
		connectedNode.Store(1)
		node1ConnectedOnce.Do(func() { close(node1Connected) })

		// Читаем до закрытия
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				break
			}
		}
	})

	// Вторая нода — работает стабильно
	ts2 := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)
		connectedNode.Store(2)
		node2ConnectedOnce.Do(func() { close(node2Connected) })

		// Работаем нормально
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				break
			}
		}
	})
	defer ts2.Close()

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{
		{WebSocketURL: ts1.URL()},
		{WebSocketURL: ts2.URL()},
	}
	config.ReconnectInterval = 50 * time.Millisecond

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Подключаемся — должны попасть на первую ноду
	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Ждём подключения к первой ноде
	select {
	case <-node1Connected:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for node1 connection")
	}

	if connectedNode.Load() != 1 {
		t.Fatalf("expected connected to node 1, got %d", connectedNode.Load())
	}

	// Закрываем первый сервер полностью — эмуляция падения ноды
	ts1.Close()

	// Reconnect — должен подключиться ко второй ноде
	if err := conn.Reconnect(ctx); err != nil {
		t.Fatalf("reconnect: %v", err)
	}

	// Ждём подключения ко второй ноде
	select {
	case <-node2Connected:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for node2 connection")
	}

	if !conn.IsConnected() {
		t.Fatal("expected connected after migration")
	}

	// Проверяем, что мы теперь на второй ноде
	if connectedNode.Load() != 2 {
		t.Errorf("expected connected to node 2 after migration, got %d", connectedNode.Load())
	}

	_ = conn.Close()
}

func TestIntegration_Connection_MigrationPreservesChannelMode(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Тестовые envelope'ы для отправки после миграции
	testEnvelopes := []*pb.Envelope{
		{Nonce: 100, Payload: []byte("after-migration-1")},
		{Nonce: 101, Payload: []byte("after-migration-2")},
	}

	connectionCount := atomic.Int32{}
	var node1ReadyOnce sync.Once
	node1Ready := make(chan struct{})
	var node2ReadyOnce sync.Once
	node2Ready := make(chan struct{})

	// Первая нода — работает, затем закрывается
	ts1 := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)
		connectionCount.Add(1)
		node1ReadyOnce.Do(func() { close(node1Ready) })

		// Читаем немного и закрываемся
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				break
			}
		}
	})

	// Вторая нода — отправляет envelope'ы после аутентификации
	ts2 := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)
		connectionCount.Add(1)
		node2ReadyOnce.Do(func() { close(node2Ready) })

		// Отправляем тестовые envelope'ы
		for _, env := range testEnvelopes {
			data, err := proto.Marshal(env)
			if err != nil {
				continue
			}

			packet := make([]byte, 4+len(data))
			binary.BigEndian.PutUint32(packet[:4], uint32(len(data)))
			copy(packet[4:], data)

			if err := conn.Write(ctx, websocket.MessageBinary, packet); err != nil {
				return
			}
		}

		// Читаем до закрытия
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				break
			}
		}
	})
	defer ts2.Close()

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{
		{WebSocketURL: ts1.URL()},
		{WebSocketURL: ts2.URL()},
	}
	config.ReconnectInterval = 50 * time.Millisecond

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Подключаемся
	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Ждём готовности первой ноды
	select {
	case <-node1Ready:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for node1")
	}

	// Активируем channel mode
	incomeCh := conn.IncomeCh()

	// Проверяем, что Receive возвращает ошибку
	_, err = conn.Receive(ctx)
	if err != ErrUseIncomeCh {
		t.Errorf("expected ErrUseIncomeCh before migration, got %v", err)
	}

	// Закрываем первый сервер — эмулируем падение ноды
	ts1.Close()

	// Делаем Reconnect — должен подключиться ко второй ноде и восстановить channel mode
	if err := conn.Reconnect(ctx); err != nil {
		t.Fatalf("reconnect: %v", err)
	}

	// Ждём готовности второй ноды
	select {
	case <-node2Ready:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for node2")
	}

	// Получаем новый канал после reconnect (внутри Reconnect вызывается IncomeCh)
	incomeCh = conn.IncomeCh()

	// Channel mode должен быть восстановлен — читаем сообщения
	receivedCount := 0
	for range len(testEnvelopes) {
		select {
		case env, ok := <-incomeCh:
			if !ok {
				t.Fatal("channel closed unexpectedly")
			}
			receivedCount++
			// Проверяем что это наши тестовые сообщения
			found := false
			for _, expected := range testEnvelopes {
				if env.Nonce == expected.Nonce {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("unexpected envelope with nonce %d", env.Nonce)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timeout waiting for envelope, received %d/%d", receivedCount, len(testEnvelopes))
		}
	}

	if receivedCount != len(testEnvelopes) {
		t.Errorf("expected %d envelopes, got %d", len(testEnvelopes), receivedCount)
	}

	// Проверяем, что было 2 подключения
	if connectionCount.Load() != 2 {
		t.Errorf("expected 2 connections, got %d", connectionCount.Load())
	}

	_ = conn.Close()
}

func TestIntegration_Connection_SequentialMigration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Три ноды для последовательной миграции
	nodesReady := []chan struct{}{
		make(chan struct{}),
		make(chan struct{}),
		make(chan struct{}),
	}
	connectedNode := atomic.Int32{}

	createNodeHandler := func(nodeID int) func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		return func(conn *websocket.Conn, r *http.Request, state *testServerState) {
			ctx := r.Context()

			if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
				return
			}
			state.authSuccessful.Add(1)
			connectedNode.Store(int32(nodeID))

			// Сигнализируем о готовности
			select {
			case <-nodesReady[nodeID-1]:
				// Уже закрыт
			default:
				close(nodesReady[nodeID-1])
			}

			// Читаем до закрытия
			for {
				if _, _, err := conn.Read(ctx); err != nil {
					break
				}
			}
		}
	}

	ts1 := newIntegrationTestServer(t, createNodeHandler(1))
	defer ts1.Close()

	ts2 := newIntegrationTestServer(t, createNodeHandler(2))
	defer ts2.Close()

	ts3 := newIntegrationTestServer(t, createNodeHandler(3))
	defer ts3.Close()

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{
		{WebSocketURL: ts1.URL()},
		{WebSocketURL: ts2.URL()},
		{WebSocketURL: ts3.URL()},
	}
	config.ReconnectInterval = 50 * time.Millisecond

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Подключаемся к первой ноде
	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Ждём готовности первой ноды
	select {
	case <-nodesReady[0]:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for node1")
	}

	if connectedNode.Load() != 1 {
		t.Fatalf("expected node 1, got %d", connectedNode.Load())
	}

	// Закрываем первую ноду
	ts1.Close()

	// Первая миграция: 1 → 2
	if err := conn.Reconnect(ctx); err != nil {
		t.Fatalf("first reconnect: %v", err)
	}

	// Ждём готовности второй ноды
	select {
	case <-nodesReady[1]:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for node2")
	}

	if connectedNode.Load() != 2 {
		t.Errorf("expected node 2 after first migration, got %d", connectedNode.Load())
	}

	// Закрываем вторую ноду
	ts2.Close()

	// Вторая миграция: 2 → 3
	if err := conn.Reconnect(ctx); err != nil {
		t.Fatalf("second reconnect: %v", err)
	}

	// Ждём готовности третьей ноды
	select {
	case <-nodesReady[2]:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for node3")
	}

	if connectedNode.Load() != 3 {
		t.Errorf("expected node 3 after second migration, got %d", connectedNode.Load())
	}

	if !conn.IsConnected() {
		t.Error("expected connected after sequential migrations")
	}

	_ = conn.Close()
}

func TestIntegration_Connection_MigrationAllNodesFail(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	node1Ready := make(chan struct{})

	// Единственная нода — сначала работает, потом падает
	ts := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)

		select {
		case <-node1Ready:
		default:
			close(node1Ready)
		}

		// Читаем до закрытия
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				break
			}
		}
	})

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{
		{WebSocketURL: ts.URL()},
	}
	config.ReconnectInterval = 50 * time.Millisecond

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Подключаемся
	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Ждём готовности ноды
	select {
	case <-node1Ready:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for node")
	}

	// Закрываем единственную ноду
	ts.Close()

	// Reconnect должен вернуть ошибку — все ноды недоступны
	err = conn.Reconnect(ctx)
	if err == nil {
		t.Error("expected error when all nodes fail")
		_ = conn.Close()
		return
	}

	// Соединение должно быть не активно
	if conn.IsConnected() {
		t.Error("should not be connected when all nodes fail")
	}
}

func TestIntegration_Connection_MigrationMidOperation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	messageReceived := make(chan *pb.Envelope, 10)
	var node1MessageReceivedOnce sync.Once
	node1MessageReceived := make(chan struct{})
	var node2ReadyOnce sync.Once
	node2Ready := make(chan struct{})
	connectedNode := atomic.Int32{}

	// Канал для сигнализации о закрытии ts1
	closeTs1 := make(chan struct{})

	// Первая нода — получает сообщение и сигнализирует о необходимости закрытия
	ts1 := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)
		connectedNode.Store(1)

		// Читаем одно сообщение
		msgType, data, err := conn.Read(ctx)
		if err != nil {
			return
		}

		if msgType == websocket.MessageBinary && len(data) >= 4 {
			length := binary.BigEndian.Uint32(data[:4])
			if uint32(len(data)-4) >= length {
				env := &pb.Envelope{}
				if err := proto.Unmarshal(data[4:4+length], env); err == nil {
					messageReceived <- env
				}
			}
		}

		node1MessageReceivedOnce.Do(func() { close(node1MessageReceived) })

		// Сигнализируем о необходимости закрыть сервер
		select {
		case <-closeTs1:
		default:
			close(closeTs1)
		}

		// Закрываем соединение
		_ = conn.Close(websocket.StatusGoingAway, "node going away")
	})

	// Вторая нода — работает стабильно и получает сообщения
	ts2 := newIntegrationTestServer(t, func(conn *websocket.Conn, r *http.Request, state *testServerState) {
		ctx := r.Context()

		if err := performServerAuthIntegration(t, ctx, conn, pubKey); err != nil {
			return
		}
		state.authSuccessful.Add(1)
		connectedNode.Store(2)
		node2ReadyOnce.Do(func() { close(node2Ready) })

		// Читаем сообщения
		for {
			msgType, data, err := conn.Read(ctx)
			if err != nil {
				break
			}

			if msgType == websocket.MessageBinary && len(data) >= 4 {
				length := binary.BigEndian.Uint32(data[:4])
				if uint32(len(data)-4) >= length {
					env := &pb.Envelope{}
					if err := proto.Unmarshal(data[4:4+length], env); err == nil {
						messageReceived <- env
					}
				}
			}
		}
	})
	defer ts2.Close()

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{
		{WebSocketURL: ts1.URL()},
		{WebSocketURL: ts2.URL()},
	}
	config.ReconnectInterval = 50 * time.Millisecond

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Подключаемся
	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Отправляем первое сообщение на первую ноду
	env1 := &pb.Envelope{
		Nonce:   1,
		Payload: []byte("message-to-node-1"),
	}
	if err := conn.Send(ctx, env1); err != nil {
		t.Fatalf("send to node 1: %v", err)
	}

	// Ждём получения сообщения первой нодой
	select {
	case <-node1MessageReceived:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for node1 to receive message")
	}

	// Первое сообщение должно быть получено
	select {
	case received := <-messageReceived:
		if received.Nonce != 1 {
			t.Errorf("expected nonce 1, got %d", received.Nonce)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for first message")
	}

	// Ждём сигнал о закрытии ts1 и закрываем сервер
	select {
	case <-closeTs1:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for closeTs1 signal")
	}
	ts1.Close()

	// Миграция после падения первой ноды
	if err := conn.Reconnect(ctx); err != nil {
		t.Fatalf("reconnect: %v", err)
	}

	// Ждём готовности второй ноды
	select {
	case <-node2Ready:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for node2")
	}

	// Отправляем второе сообщение на вторую ноду
	env2 := &pb.Envelope{
		Nonce:   2,
		Payload: []byte("message-to-node-2"),
	}
	if err := conn.Send(ctx, env2); err != nil {
		t.Fatalf("send to node 2: %v", err)
	}

	// Второе сообщение должно быть получено
	select {
	case received := <-messageReceived:
		if received.Nonce != 2 {
			t.Errorf("expected nonce 2, got %d", received.Nonce)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for second message")
	}

	// Проверяем что мы на второй ноде
	if connectedNode.Load() != 2 {
		t.Errorf("expected connected to node 2, got %d", connectedNode.Load())
	}

	_ = conn.Close()
}
