package cluster

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/quill-im/quill/pkg/core/auth"
	"github.com/quill-im/quill/pkg/core/conn"
	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/routing"
	"github.com/quill-im/quill/pkg/core/store"
	"github.com/quill-im/quill/pkg/core/transport"
)

// WebSocketServerConfig содержит настройки WebSocket сервера.
type WebSocketServerConfig struct {
	// Addr — адрес для прослушивания (например ":443").
	Addr string

	// TLSConfig — конфигурация TLS. Если nil, сервер работает без TLS.
	TLSConfig *tls.Config

	// ReadTimeout — таймаут чтения HTTP запроса.
	// Для WebSocket более строгий чем для QUIC (30 sec vs 5 min).
	ReadTimeout time.Duration

	// WriteTimeout — таймаут записи HTTP ответа.
	WriteTimeout time.Duration

	// IdleTimeout — таймаут idle соединения.
	IdleTimeout time.Duration

	// MaxMessageSize — максимальный размер сообщения.
	MaxMessageSize int64

	// Path — путь для WebSocket endpoint (по умолчанию "/ws").
	Path string
}

// DefaultWebSocketServerConfig возвращает конфигурацию по умолчанию.
// Более строгие таймауты чем для QUIC согласно ADR-0003.
func DefaultWebSocketServerConfig() WebSocketServerConfig {
	return WebSocketServerConfig{
		Addr:           ":8443",
		ReadTimeout:    30 * time.Second,
		WriteTimeout:   30 * time.Second,
		IdleTimeout:    30 * time.Second, // vs 5 min для QUIC
		MaxMessageSize: 64 * 1024,        // 64 KB
		Path:           "/ws",
	}
}

// WebSocketServer принимает WebSocket соединения от клиентов.
type WebSocketServer struct {
	config        WebSocketServerConfig
	authenticator *auth.Authenticator
	connStore     *conn.Store
	router        *routing.Router

	httpServer *http.Server

	mu      sync.Mutex
	running bool
}

// NewWebSocketServer создаёт новый WebSocket сервер.
// router может быть nil для тестов или если роутинг не требуется.
func NewWebSocketServer(
	config WebSocketServerConfig,
	authenticator *auth.Authenticator,
	connStore *conn.Store,
	router *routing.Router,
) *WebSocketServer {
	s := &WebSocketServer{
		config:        config,
		authenticator: authenticator,
		connStore:     connStore,
		router:        router,
	}

	// Настраиваем путь по умолчанию
	if s.config.Path == "" {
		s.config.Path = "/ws"
	}

	mux := http.NewServeMux()
	mux.HandleFunc(s.config.Path, s.handleWebSocket)

	s.httpServer = &http.Server{
		Addr:         s.config.Addr,
		Handler:      mux,
		TLSConfig:    s.config.TLSConfig,
		ReadTimeout:  s.config.ReadTimeout,
		WriteTimeout: s.config.WriteTimeout,
		IdleTimeout:  s.config.IdleTimeout,
	}

	return s
}

// Start запускает WebSocket сервер.
func (s *WebSocketServer) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return fmt.Errorf("server already running")
	}
	s.running = true
	s.mu.Unlock()

	slog.Info("websocket server starting",
		slog.String("addr", s.config.Addr),
		slog.String("path", s.config.Path),
	)

	// Запускаем в горутине для поддержки graceful shutdown
	errCh := make(chan error, 1)
	go func() {
		var err error
		if s.config.TLSConfig != nil {
			err = s.httpServer.ListenAndServeTLS("", "")
		} else {
			err = s.httpServer.ListenAndServe()
		}
		if err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	// Ждём контекст или ошибку
	select {
	case <-ctx.Done():
		return s.Shutdown(context.Background())
	case err := <-errCh:
		return err
	}
}

// Shutdown выполняет graceful shutdown сервера.
func (s *WebSocketServer) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.running {
		return nil
	}

	s.running = false

	slog.Info("websocket server shutting down")
	return s.httpServer.Shutdown(ctx)
}

// handleWebSocket обрабатывает WebSocket upgrade и аутентификацию.
func (s *WebSocketServer) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	// Получаем remote addr
	remoteAddr := parseRemoteAddr(r)

	slog.Debug("websocket connection attempt",
		slog.String("remote_addr", remoteAddr.String()),
	)

	// WebSocket upgrade
	wsConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Разрешаем сжатие для экономии трафика
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		slog.Warn("websocket accept failed",
			slog.String("remote_addr", remoteAddr.String()),
			slog.String("error", err.Error()),
		)
		return
	}

	// Устанавливаем лимит размера сообщения
	wsConn.SetReadLimit(s.config.MaxMessageSize)

	// Создаём guard
	guard := conn.NewWebSocketGuard(wsConn, remoteAddr, r.TLS)

	// Контекст для аутентификации
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	// Аутентификация
	pubkey, err := s.authenticate(ctx, guard)
	if err != nil {
		slog.Warn("websocket auth failed",
			slog.String("remote_addr", remoteAddr.String()),
			slog.String("error", err.Error()),
		)
		if closeErr := wsConn.Close(websocket.StatusPolicyViolation, "authentication failed"); closeErr != nil {
			slog.Debug("close websocket failed", slog.String("error", closeErr.Error()))
		}
		return
	}

	slog.Debug("websocket client authenticated",
		slog.String("pubkey", pubkey.String()),
		slog.String("remote_addr", remoteAddr.String()),
	)

	// Создаём транспорт и соединение
	wsTransport := transport.NewWebSocketTransport(wsConn, remoteAddr)
	clientConn := conn.NewClientConnectionWithTransport(pubkey, wsTransport)

	// Регистрируем соединение
	if err := s.connStore.Register(clientConn); err != nil {
		slog.Error("register connection failed",
			slog.String("pubkey", pubkey.String()),
			slog.String("error", err.Error()),
		)
		if closeErr := wsConn.Close(websocket.StatusInternalError, "registration failed"); closeErr != nil {
			slog.Debug("close websocket failed", slog.String("error", closeErr.Error()))
		}
		return
	}

	// Обрабатываем сообщения (в этой горутине)
	s.handleMessages(r.Context(), clientConn)

	// Разрегистрируем при отключении
	if err := s.connStore.Unregister(clientConn); err != nil {
		slog.Debug("unregister connection failed",
			slog.String("pubkey", pubkey.String()),
			slog.String("error", err.Error()),
		)
	}
}

// authenticate выполняет challenge-response аутентификацию через WebSocket.
// Протокол:
// 1. Сервер отправляет AuthMessage{challenge=...}
// 2. Клиент отправляет AuthMessage{auth_request=...}
// 3. Сервер отправляет AuthMessage{auth_response=...}
func (s *WebSocketServer) authenticate(ctx context.Context, guard *conn.WebSocketGuard) (store.Pubkey, error) {
	// 1. Получаем TLS session ID
	tlsSessionID, err := guard.TLSSessionID()
	if err != nil {
		return store.Pubkey{}, fmt.Errorf("get TLS session ID: %w", err)
	}

	// 2. Создаём challenge
	challenge, err := s.authenticator.CreateChallenge(tlsSessionID)
	if err != nil {
		return store.Pubkey{}, fmt.Errorf("create challenge: %w", err)
	}

	// 3. Отправляем challenge клиенту
	if err := s.sendAuthMessage(ctx, guard, &pb.AuthMessage{
		Message: &pb.AuthMessage_Challenge{Challenge: challenge},
	}); err != nil {
		return store.Pubkey{}, fmt.Errorf("send challenge: %w", err)
	}

	slog.Debug("challenge sent",
		slog.String("remote_addr", guard.RemoteAddr().String()),
	)

	// 4. Получаем auth request от клиента
	authMsg, err := s.receiveAuthMessage(ctx, guard)
	if err != nil {
		return store.Pubkey{}, fmt.Errorf("receive auth request: %w", err)
	}

	authReq := authMsg.GetAuthRequest()
	if authReq == nil {
		return store.Pubkey{}, fmt.Errorf("expected auth request, got %T", authMsg.GetMessage())
	}

	// 5. Верифицируем
	result := s.authenticator.Verify(challenge, authReq, tlsSessionID)

	// 6. Отправляем response клиенту
	if err := s.sendAuthMessage(ctx, guard, &pb.AuthMessage{
		Message: &pb.AuthMessage_AuthResponse{
			AuthResponse: &pb.AuthResponse{
				Success:      result.Success,
				Error:        result.Error,
				ErrorMessage: result.ErrorMessage,
			},
		},
	}); err != nil {
		return store.Pubkey{}, fmt.Errorf("send auth response: %w", err)
	}

	if !result.Success {
		return store.Pubkey{}, fmt.Errorf("auth failed: %s (code: %s)", result.ErrorMessage, result.Error.String())
	}

	return store.ToPubkey(result.Pubkey)
}

// sendAuthMessage отправляет AuthMessage через WebSocket.
// Использует length-prefixed framing (4 bytes BE + protobuf) для совместимости с QUIC.
func (s *WebSocketServer) sendAuthMessage(ctx context.Context, guard *conn.WebSocketGuard, msg *pb.AuthMessage) error {
	// Сериализуем
	data, err := proto.Marshal(msg)
	if err != nil {
		return fmt.Errorf("marshal auth message: %w", err)
	}

	// Length-prefixed framing: 4 bytes big-endian + data
	packet := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(packet[:4], uint32(len(data)))
	copy(packet[4:], data)

	// Отправляем через WebSocket как binary message
	if err := guard.WriteMessage(ctx, packet); err != nil {
		return fmt.Errorf("write message: %w", err)
	}

	return nil
}

// receiveAuthMessage получает AuthMessage через WebSocket.
// Ожидает length-prefixed framing (4 bytes BE + protobuf).
func (s *WebSocketServer) receiveAuthMessage(ctx context.Context, guard *conn.WebSocketGuard) (*pb.AuthMessage, error) {
	// Читаем WebSocket message
	data, err := guard.ReadMessage(ctx)
	if err != nil {
		return nil, fmt.Errorf("read message: %w", err)
	}

	// Проверяем минимальную длину (4 bytes length prefix)
	if len(data) < 4 {
		return nil, fmt.Errorf("message too short: %d bytes", len(data))
	}

	// Читаем length prefix
	length := binary.BigEndian.Uint32(data[:4])

	// Защита от слишком больших сообщений
	const maxAuthMessageSize = 4 * 1024 // 4 KB достаточно для auth
	if length > maxAuthMessageSize {
		return nil, fmt.Errorf("auth message too large: %d > %d", length, maxAuthMessageSize)
	}

	// Проверяем что данных достаточно
	if uint32(len(data)-4) < length {
		return nil, fmt.Errorf("incomplete message: got %d bytes, expected %d", len(data)-4, length)
	}

	// Десериализуем AuthMessage
	msg := &pb.AuthMessage{}
	if err := proto.Unmarshal(data[4:4+length], msg); err != nil {
		return nil, fmt.Errorf("unmarshal auth message: %w", err)
	}

	return msg, nil
}

// handleMessages обрабатывает входящие сообщения от клиента.
// Заполняет from_pubkey (identity guarantee) и роутит сообщения через Router.
func (s *WebSocketServer) handleMessages(ctx context.Context, clientConn *conn.ClientConnection) {
	t := clientConn.Transport()
	if t == nil {
		return
	}

	pubkey := clientConn.Pubkey()

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		// Читаем сообщение
		env, err := t.Receive(ctx)
		if err != nil {
			slog.Debug("receive message failed",
				slog.String("pubkey", pubkey.String()),
				slog.String("error", err.Error()),
			)
			return
		}

		// Identity guarantee: заполняем from_pubkey на основе аутентификации.
		// Клиент НЕ может подделать это поле.
		env.FromPubkey = pubkey[:]

		// Роутим сообщение
		if s.router != nil {
			if _, err := s.router.Route(ctx, env); err != nil {
				slog.Debug("route message failed",
					slog.String("pubkey", pubkey.String()),
					slog.String("to_pubkey", fmt.Sprintf("%x", env.GetToPubkey()[:8])),
					slog.String("error", err.Error()),
				)
				// Продолжаем обработку следующих сообщений
			}
		}
	}
}

// parseRemoteAddr извлекает remote address из HTTP запроса.
// WARNING: X-Forwarded-For и X-Real-IP не валидируются — используйте
// только за trusted прокси. Клиенты могут подделать эти заголовки
// для IP spoofing если сервер доступен напрямую.
func parseRemoteAddr(r *http.Request) net.Addr {
	// Пробуем X-Forwarded-For (если за прокси)
	// Формат: "client, proxy1, proxy2" — берём первый IP
	// SECURITY: Header доверяется только если запрос от trusted proxy.
	// TODO: добавить конфигурацию trusted proxy addresses.
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		// Берём первый IP (оригинальный клиент)
		firstIP := xff
		if idx := strings.Index(xff, ","); idx != -1 {
			firstIP = strings.TrimSpace(xff[:idx])
		}
		if ip := net.ParseIP(firstIP); ip != nil {
			return &net.TCPAddr{IP: ip}
		}
		// Если не удалось распарсить — fallback на RemoteAddr
	}

	// X-Real-IP
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return &net.TCPAddr{IP: net.ParseIP(xri)}
	}

	// Fallback на RemoteAddr
	host, port, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return &net.TCPAddr{IP: net.ParseIP(r.RemoteAddr)}
	}

	ip := net.ParseIP(host)
	p, err := strconv.Atoi(port)
	if err != nil {
		slog.Debug("parse port failed",
			slog.String("port", port),
			slog.String("error", err.Error()),
		)
		p = 0
	}

	return &net.TCPAddr{IP: ip, Port: p}
}
