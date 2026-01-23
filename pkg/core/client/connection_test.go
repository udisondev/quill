package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/quill-im/quill/pkg/challenge"
	"github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/transport"
)

// createTestServer создаёт тестовый WebSocket сервер с аутентификацией.
func createTestServer(t *testing.T, authHandler func(conn *websocket.Conn, r *http.Request) bool) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept websocket: %v", err)
			return
		}

		if authHandler(conn, r) {
			// Аутентификация успешна — ждём сообщений
			for {
				_, _, err := conn.Read(r.Context())
				if err != nil {
					break
				}
			}
		}

		if err := conn.Close(websocket.StatusNormalClosure, "done"); err != nil {
			t.Logf("close websocket: %v", err)
		}
	}))
}

// sendAuthMessage отправляет AuthMessage через WebSocket (тестовая версия).
func serverSendAuthMessage(ctx context.Context, conn *websocket.Conn, msg *v1.AuthMessage) error {
	data, err := proto.Marshal(msg)
	if err != nil {
		return err
	}

	packet := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(packet[:4], uint32(len(data)))
	copy(packet[4:], data)

	return conn.Write(ctx, websocket.MessageBinary, packet)
}

// receiveAuthMessage получает AuthMessage через WebSocket (тестовая версия).
func serverReceiveAuthMessage(ctx context.Context, conn *websocket.Conn) (*v1.AuthMessage, error) {
	msgType, data, err := conn.Read(ctx)
	if err != nil {
		return nil, err
	}

	if msgType != websocket.MessageBinary {
		return nil, err
	}

	length := binary.BigEndian.Uint32(data[:4])
	msg := &v1.AuthMessage{}
	if err := proto.Unmarshal(data[4:4+length], msg); err != nil {
		return nil, err
	}

	return msg, nil
}

// createChallenge создаёт тестовый challenge.
func createChallenge(t *testing.T) *v1.Challenge {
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

	return &v1.Challenge{
		Random:       random,
		TlsSessionId: tlsSessionID,
		Timestamp:    time.Now().Unix(),
		ChallengeId:  challengeID,
	}
}

func TestConnection_Connect(t *testing.T) {
	// Генерируем ключи клиента
	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Создаём сервер с успешной аутентификацией
	server := createTestServer(t, func(conn *websocket.Conn, r *http.Request) bool {
		ctx := r.Context()

		// 1. Отправляем challenge
		chlng := createChallenge(t)
		if err := serverSendAuthMessage(ctx, conn, &v1.AuthMessage{
			Message: &v1.AuthMessage_Challenge{Challenge: chlng},
		}); err != nil {
			t.Errorf("send challenge: %v", err)
			return false
		}

		// 2. Получаем auth request
		authMsg, err := serverReceiveAuthMessage(ctx, conn)
		if err != nil {
			t.Errorf("receive auth request: %v", err)
			return false
		}

		authReq := authMsg.GetAuthRequest()
		if authReq == nil {
			t.Errorf("expected auth request")
			return false
		}

		// Проверяем pubkey
		if string(authReq.GetPubkey()) != string(pubKey) {
			t.Errorf("pubkey mismatch")
			return false
		}

		// Верифицируем подпись
		challengeBytes := ChallengeBytes(chlng)
		if !ed25519.Verify(pubKey, challengeBytes, authReq.GetSignature()) {
			t.Errorf("signature verification failed")
			return false
		}

		// 3. Отправляем успешный ответ
		if err := serverSendAuthMessage(ctx, conn, &v1.AuthMessage{
			Message: &v1.AuthMessage_AuthResponse{
				AuthResponse: &v1.AuthResponse{Success: true},
			},
		}); err != nil {
			t.Errorf("send auth response: %v", err)
			return false
		}

		return true
	})
	defer server.Close()

	// Создаём connection
	wsURL := "ws" + server.URL[4:]
	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{
		{WebSocketURL: wsURL},
	}

	conn := NewConnection(config)

	// Подключаемся
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Logf("close connection: %v", err)
		}
	}()

	// Проверяем состояние
	if !conn.IsConnected() {
		t.Error("expected connected")
	}

	if conn.TransportType() != transport.TypeWebSocket {
		t.Errorf("expected websocket transport, got %v", conn.TransportType())
	}

	if conn.RemoteAddr() == nil {
		t.Error("remote addr is nil")
	}
}

func TestConnection_ConnectAuthFailed(t *testing.T) {
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Сервер отклоняет аутентификацию
	server := createTestServer(t, func(conn *websocket.Conn, r *http.Request) bool {
		ctx := r.Context()

		// Отправляем challenge
		chlng := createChallenge(t)
		if err := serverSendAuthMessage(ctx, conn, &v1.AuthMessage{
			Message: &v1.AuthMessage_Challenge{Challenge: chlng},
		}); err != nil {
			return false
		}

		// Получаем auth request (но не проверяем)
		if _, err := serverReceiveAuthMessage(ctx, conn); err != nil {
			return false
		}

		// Отправляем отказ
		if err := serverSendAuthMessage(ctx, conn, &v1.AuthMessage{
			Message: &v1.AuthMessage_AuthResponse{
				AuthResponse: &v1.AuthResponse{
					Success:      false,
					Error:        v1.AuthError_AUTH_ERROR_INVALID_SIGNATURE,
					ErrorMessage: "invalid signature",
				},
			},
		}); err != nil {
			return false
		}

		return false
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]
	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{
		{WebSocketURL: wsURL},
	}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err = conn.Connect(ctx)
	if err == nil {
		t.Fatal("expected error")
	}

	if !conn.IsConnected() {
		// Ожидаемо — не подключены
	} else {
		t.Error("should not be connected after auth failure")
	}
}

func TestConnection_Fallback(t *testing.T) {
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Создаём сервер
	server := createTestServer(t, func(conn *websocket.Conn, r *http.Request) bool {
		ctx := r.Context()

		chlng := createChallenge(t)
		if err := serverSendAuthMessage(ctx, conn, &v1.AuthMessage{
			Message: &v1.AuthMessage_Challenge{Challenge: chlng},
		}); err != nil {
			return false
		}

		if _, err := serverReceiveAuthMessage(ctx, conn); err != nil {
			return false
		}

		if err := serverSendAuthMessage(ctx, conn, &v1.AuthMessage{
			Message: &v1.AuthMessage_AuthResponse{
				AuthResponse: &v1.AuthResponse{Success: true},
			},
		}); err != nil {
			return false
		}

		return true
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]
	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.EnableFallback = true
	config.Nodes = []NodeConfig{
		{
			QUICAddr:     "localhost:9999", // Недоступный QUIC
			WebSocketURL: wsURL,            // Рабочий WebSocket
		},
	}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Должен подключиться через WebSocket fallback
	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect with fallback: %v", err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Logf("close connection: %v", err)
		}
	}()

	if conn.TransportType() != transport.TypeWebSocket {
		t.Errorf("expected websocket transport after fallback, got %v", conn.TransportType())
	}
}

func TestConnection_Close(t *testing.T) {
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	server := createTestServer(t, func(conn *websocket.Conn, r *http.Request) bool {
		ctx := r.Context()

		chlng := createChallenge(t)
		_ = serverSendAuthMessage(ctx, conn, &v1.AuthMessage{
			Message: &v1.AuthMessage_Challenge{Challenge: chlng},
		})
		_, _ = serverReceiveAuthMessage(ctx, conn)
		_ = serverSendAuthMessage(ctx, conn, &v1.AuthMessage{
			Message: &v1.AuthMessage_AuthResponse{
				AuthResponse: &v1.AuthResponse{Success: true},
			},
		})
		return true
	})
	defer server.Close()

	wsURL := "ws" + server.URL[4:]
	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Закрываем
	if err := conn.Close(); err != nil {
		t.Errorf("close: %v", err)
	}

	if conn.IsConnected() {
		t.Error("should not be connected after close")
	}

	// Повторное закрытие не должно возвращать ошибку
	if err := conn.Close(); err != nil {
		t.Errorf("second close: %v", err)
	}
}

func TestConnection_NotConnected(t *testing.T) {
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	config := DefaultConnectionConfig()
	config.PrivateKey = privKey

	conn := NewConnection(config)

	ctx := context.Background()

	// Send на неподключённом соединении
	err = conn.Send(ctx, &v1.Envelope{})
	if err != ErrNotConnected {
		t.Errorf("expected ErrNotConnected, got %v", err)
	}

	// Receive на неподключённом соединении
	_, err = conn.Receive(ctx)
	if err != ErrNotConnected {
		t.Errorf("expected ErrNotConnected, got %v", err)
	}
}

func TestDefaultConnectionConfig(t *testing.T) {
	config := DefaultConnectionConfig()

	if config.DialTimeout != 10*time.Second {
		t.Errorf("expected 10s dial timeout, got %v", config.DialTimeout)
	}

	if config.ReconnectInterval != 5*time.Second {
		t.Errorf("expected 5s reconnect interval, got %v", config.ReconnectInterval)
	}

	if !config.EnableFallback {
		t.Error("expected fallback enabled by default")
	}
}

// createTestServerWithEnvelopes создаёт сервер, который после аутентификации отправляет Envelope'ы.
func createTestServerWithEnvelopes(t *testing.T, envelopes []*v1.Envelope) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept websocket: %v", err)
			return
		}
		defer func() {
			_ = conn.Close(websocket.StatusNormalClosure, "done")
		}()

		ctx := r.Context()

		// Аутентификация
		chlng := createChallenge(t)
		if err := serverSendAuthMessage(ctx, conn, &v1.AuthMessage{
			Message: &v1.AuthMessage_Challenge{Challenge: chlng},
		}); err != nil {
			return
		}

		if _, err := serverReceiveAuthMessage(ctx, conn); err != nil {
			return
		}

		if err := serverSendAuthMessage(ctx, conn, &v1.AuthMessage{
			Message: &v1.AuthMessage_AuthResponse{
				AuthResponse: &v1.AuthResponse{Success: true},
			},
		}); err != nil {
			return
		}

		// Отправляем Envelope'ы
		for _, env := range envelopes {
			data, err := proto.Marshal(env)
			if err != nil {
				t.Errorf("marshal envelope: %v", err)
				return
			}

			packet := make([]byte, 4+len(data))
			binary.BigEndian.PutUint32(packet[:4], uint32(len(data)))
			copy(packet[4:], data)

			if err := conn.Write(ctx, websocket.MessageBinary, packet); err != nil {
				return
			}
		}

		// Ждём пока клиент закроет соединение
		for {
			_, _, err := conn.Read(ctx)
			if err != nil {
				break
			}
		}
	}))
}

func TestConnection_IncomeCh_ReceivesMessages(t *testing.T) {
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Создаём тестовые Envelope'ы
	testEnvelopes := []*v1.Envelope{
		{Nonce: 1, Payload: []byte("payload1")},
		{Nonce: 2, Payload: []byte("payload2")},
		{Nonce: 3, Payload: []byte("payload3")},
	}

	server := createTestServerWithEnvelopes(t, testEnvelopes)
	defer server.Close()

	wsURL := "ws" + server.URL[4:]
	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Logf("close: %v", err)
		}
	}()

	// Получаем канал
	incomeCh := conn.IncomeCh()

	// Читаем сообщения
	received := make([]*v1.Envelope, 0, len(testEnvelopes))
	for range len(testEnvelopes) {
		select {
		case env, ok := <-incomeCh:
			if !ok {
				t.Fatal("channel closed unexpectedly")
			}
			received = append(received, env)
		case <-ctx.Done():
			t.Fatal("timeout waiting for message")
		}
	}

	// Проверяем что получили все сообщения
	if len(received) != len(testEnvelopes) {
		t.Errorf("expected %d messages, got %d", len(testEnvelopes), len(received))
	}

	for i, env := range received {
		if env.Nonce != testEnvelopes[i].Nonce {
			t.Errorf("message %d: expected nonce %d, got %d",
				i, testEnvelopes[i].Nonce, env.Nonce)
		}
	}
}

func TestConnection_IncomeCh_ExclusiveMode(t *testing.T) {
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	server := createTestServerWithEnvelopes(t, nil)
	defer server.Close()

	wsURL := "ws" + server.URL[4:]
	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Logf("close: %v", err)
		}
	}()

	// Активируем channel mode
	_ = conn.IncomeCh()

	// Receive должен вернуть ErrUseIncomeCh
	_, err = conn.Receive(ctx)
	if err != ErrUseIncomeCh {
		t.Errorf("expected ErrUseIncomeCh, got %v", err)
	}
}

func TestConnection_IncomeCh_CloseClosesChannel(t *testing.T) {
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	server := createTestServerWithEnvelopes(t, nil)
	defer server.Close()

	wsURL := "ws" + server.URL[4:]
	config := DefaultConnectionConfig()
	config.PrivateKey = privKey
	config.Nodes = []NodeConfig{{WebSocketURL: wsURL}}

	conn := NewConnection(config)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := conn.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Получаем канал
	incomeCh := conn.IncomeCh()

	// Закрываем соединение
	if err := conn.Close(); err != nil {
		t.Errorf("close: %v", err)
	}

	// Канал должен закрыться
	select {
	case <-incomeCh:
		// Получили сообщение или канал закрыт — ок
	case <-time.After(time.Second):
		t.Error("channel not closed after connection close")
	}
}
