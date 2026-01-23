package client

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/transport"
)

func TestWebSocketTransport_SendReceive(t *testing.T) {
	// Создаём тестовый сервер
	received := make(chan *pb.Envelope, 1)
	response := &pb.Envelope{
		ToPubkey: []byte("test-to-pubkey-32-bytes-long----"),
		Nonce:    123,
		Payload:  []byte("response payload"),
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept websocket: %v", err)
			return
		}
		defer func() {
			if err := conn.Close(websocket.StatusNormalClosure, "test done"); err != nil {
				t.Logf("close websocket: %v", err)
			}
		}()

		// Читаем сообщение от клиента
		msgType, data, err := conn.Read(r.Context())
		if err != nil {
			t.Errorf("read message: %v", err)
			return
		}

		if msgType != websocket.MessageBinary {
			t.Errorf("expected binary message, got %v", msgType)
			return
		}

		// Декодируем length-prefixed framing
		if len(data) < 4 {
			t.Errorf("message too short: %d", len(data))
			return
		}

		length := binary.BigEndian.Uint32(data[:4])
		env := &pb.Envelope{}
		if err := proto.Unmarshal(data[4:4+length], env); err != nil {
			t.Errorf("unmarshal envelope: %v", err)
			return
		}

		received <- env

		// Отправляем ответ
		respData, _ := proto.Marshal(response)
		packet := make([]byte, 4+len(respData))
		binary.BigEndian.PutUint32(packet[:4], uint32(len(respData)))
		copy(packet[4:], respData)

		if err := conn.Write(r.Context(), websocket.MessageBinary, packet); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	defer server.Close()

	// Подключаемся к серверу
	wsURL := "ws" + server.URL[4:] // http -> ws
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr, err := DialWebSocket(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer func() {
		if err := tr.Close(); err != nil {
			t.Logf("close transport: %v", err)
		}
	}()

	// Проверяем тип транспорта
	if tr.Type() != transport.TypeWebSocket {
		t.Errorf("expected TypeWebSocket, got %v", tr.Type())
	}

	// Проверяем remote addr
	if tr.RemoteAddr() == nil {
		t.Error("RemoteAddr is nil")
	}

	// Отправляем сообщение
	sendEnv := &pb.Envelope{
		ToPubkey: []byte("dest-pubkey-32-bytes-long-------"),
		Nonce:    456,
		Payload:  []byte("test payload"),
	}

	if err := tr.Send(ctx, sendEnv); err != nil {
		t.Fatalf("send: %v", err)
	}

	// Проверяем что сервер получил сообщение
	select {
	case env := <-received:
		if string(env.GetPayload()) != "test payload" {
			t.Errorf("expected 'test payload', got %q", env.GetPayload())
		}
		if env.GetNonce() != 456 {
			t.Errorf("expected nonce 456, got %d", env.GetNonce())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for message")
	}

	// Получаем ответ
	respEnv, err := tr.Receive(ctx)
	if err != nil {
		t.Fatalf("receive: %v", err)
	}

	if string(respEnv.GetPayload()) != "response payload" {
		t.Errorf("expected 'response payload', got %q", respEnv.GetPayload())
	}
	if respEnv.GetNonce() != 123 {
		t.Errorf("expected nonce 123, got %d", respEnv.GetNonce())
	}
}

func TestWebSocketTransport_Close(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}

		// Ждём закрытия от клиента
		_, _, _ = conn.Read(r.Context())
	}))
	defer server.Close()

	wsURL := "ws" + server.URL[4:]
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr, err := DialWebSocket(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}

	// Закрываем
	if err := tr.Close(); err != nil {
		t.Errorf("close: %v", err)
	}

	// Повторное закрытие не должно возвращать ошибку
	if err := tr.Close(); err != nil {
		t.Errorf("second close: %v", err)
	}

	// Send на закрытом соединении должен возвращать ошибку
	err = tr.Send(ctx, &pb.Envelope{})
	if err != ErrConnectionClosed {
		t.Errorf("expected ErrConnectionClosed, got %v", err)
	}

	// Receive на закрытом соединении должен возвращать ошибку
	_, err = tr.Receive(ctx)
	if err != ErrConnectionClosed {
		t.Errorf("expected ErrConnectionClosed, got %v", err)
	}
}

func TestWebSocketTransport_MessageTooLarge(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() {
			if err := conn.Close(websocket.StatusNormalClosure, "done"); err != nil {
				t.Logf("close websocket: %v", err)
			}
		}()

		// Отправляем слишком большое сообщение (>64KB)
		largePayload := make([]byte, transport.MaxMessageSize+1000)
		env := &pb.Envelope{Payload: largePayload}
		data, err := proto.Marshal(env)
		if err != nil {
			t.Logf("marshal envelope: %v", err)
			return
		}

		packet := make([]byte, 4+len(data))
		binary.BigEndian.PutUint32(packet[:4], uint32(len(data)))
		copy(packet[4:], data)

		_ = conn.Write(r.Context(), websocket.MessageBinary, packet)
	}))
	defer server.Close()

	wsURL := "ws" + server.URL[4:]
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr, err := DialWebSocket(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer func() {
		if err := tr.Close(); err != nil {
			t.Logf("close transport: %v", err)
		}
	}()

	// Receive должен вернуть ошибку из-за большого размера
	_, err = tr.Receive(ctx)
	if err == nil {
		t.Error("expected error for too large message")
	}
}

func TestParseRemoteAddr(t *testing.T) {
	tests := []struct {
		url      string
		expected string
	}{
		{"ws://localhost:8080/ws", "localhost:8080"},
		{"wss://example.com:443/path", "example.com:443"},
		{"ws://127.0.0.1:9000", "127.0.0.1:9000"},
		{"wss://host", "host"},
	}

	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			addr := parseRemoteAddr(tt.url)
			if addr.String() != tt.expected {
				t.Errorf("parseRemoteAddr(%q) = %q, want %q", tt.url, addr.String(), tt.expected)
			}
		})
	}
}
