package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"google.golang.org/protobuf/proto"

	"github.com/quill-im/quill/pkg/core/auth"
	"github.com/quill-im/quill/pkg/core/cluster"
	"github.com/quill-im/quill/pkg/core/conn"
	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/store"
	"github.com/quill-im/quill/pkg/core/tlsconf"
	"github.com/quill-im/quill/pkg/core/transport"
)

// QUIC buffer sizes
const (
	initialStreamReceiveWindow     = 1 << 20  // 1 MB
	maxStreamReceiveWindow         = 6 << 20  // 6 MB
	initialConnectionReceiveWindow = 2 << 20  // 2 MB
	maxConnectionReceiveWindow     = 15 << 20 // 15 MB
)

// CoreServer — сервер quill-core.
// Интегрирует TLS, cluster, auth и QUIC transport.
type CoreServer struct {
	config *Config

	// Компоненты
	tlsProvider   *tlsconf.NodeProvider
	cluster       *cluster.MemberlistCluster
	authenticator *auth.Authenticator

	// QUIC
	listener *quic.Listener

	// Соединения
	connMap *store.ConnMap

	// Управление lifecycle
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewCoreServer создаёт новый CoreServer.
func NewCoreServer(cfg *Config) (server *CoreServer, err error) {
	ctx, cancel := context.WithCancel(context.Background())

	// Cleanup только при ошибке
	defer func() {
		if err != nil {
			cancel()
		}
	}()

	// Инициализируем TLS provider
	tlsProvider, err := tlsconf.NewNodeProvider(tlsconf.Config{
		CertFile: cfg.TLS.CertFile,
		KeyFile:  cfg.TLS.KeyFile,
		CAFile:   cfg.TLS.CAFile,
		NodeID:   cfg.Cluster.NodeName,
	})
	if err != nil {
		return nil, fmt.Errorf("create TLS provider: %w", err)
	}

	// Генерируем ed25519 ключ для подписи ConnEvent
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate ed25519 key: %w", err)
	}

	// Если NodeName не задан, используем NodeID из сертификата
	nodeID := cfg.Cluster.NodeName
	if nodeID == "" {
		nodeID = tlsProvider.NodeID()
	}

	// Инициализируем cluster
	var encryptionCfg *cluster.MemberlistEncryption
	if cfg.Cluster.EncryptionKey != "" {
		// Декодируем hex ключ
		keyBytes, err := decodeHexKey(cfg.Cluster.EncryptionKey)
		if err != nil {
			return nil, fmt.Errorf("decode encryption key: %w", err)
		}
		key, err := cluster.ParseEncryptionKey(keyBytes)
		if err != nil {
			return nil, fmt.Errorf("parse encryption key: %w", err)
		}
		encryptionCfg, err = cluster.NewMemberlistEncryption(key, tlsProvider)
		if err != nil {
			return nil, fmt.Errorf("create encryption config: %w", err)
		}
	}

	connMap := store.NewConnMap()

	clusterCfg := cluster.MemberlistClusterConfig{
		NodeID:        nodeID,
		BindAddr:      cfg.Cluster.BindAddr,
		BindPort:      cfg.Cluster.BindPort,
		AdvertiseAddr: cfg.Cluster.AdvertiseAddr,
		AdvertisePort: cfg.Cluster.AdvertisePort,
		QUICHost:      cfg.Server.Host,
		QUICPort:      uint16(cfg.Server.Port),
		PrivateKey:    privateKey,
		Encryption:    encryptionCfg,
		ConnMap:       connMap,
	}

	clusterInst, err := cluster.NewMemberlistCluster(clusterCfg)
	if err != nil {
		return nil, fmt.Errorf("create cluster: %w", err)
	}

	// Инициализируем authenticator
	authCfg := auth.Config{
		ChallengeTTL:    cfg.Auth.ChallengeTTL,
		TimestampWindow: cfg.Auth.TimestampWindow,
		CleanupInterval: cfg.Auth.CleanupInterval,
	}
	if authCfg.ChallengeTTL == 0 {
		authCfg = auth.DefaultConfig()
	}
	authenticator := auth.NewAuthenticator(authCfg)

	return &CoreServer{
		config:        cfg,
		tlsProvider:   tlsProvider,
		cluster:       clusterInst,
		authenticator: authenticator,
		connMap:       connMap,
		ctx:           ctx,
		cancel:        cancel,
	}, nil
}

// Start запускает сервер.
func (s *CoreServer) Start() error {
	// Запускаем authenticator
	s.authenticator.Start(s.ctx)

	// Создаём memberlist cluster
	if err := s.cluster.Create(); err != nil {
		return fmt.Errorf("create cluster: %w", err)
	}

	// Join к seeds если заданы
	if len(s.config.Cluster.Seeds) > 0 {
		joinCtx, joinCancel := context.WithTimeout(s.ctx, 30*time.Second)
		defer joinCancel()

		if _, err := s.cluster.Join(joinCtx, s.config.Cluster.Seeds); err != nil {
			slog.Warn("failed to join cluster, running standalone",
				slog.String("error", err.Error()),
			)
		}
	}

	// Запускаем QUIC listener
	if err := s.startQUICListener(); err != nil {
		return fmt.Errorf("start QUIC listener: %w", err)
	}

	slog.Info("quill-core started",
		slog.String("node_id", s.cluster.NodeID()),
		slog.String("quic_addr", fmt.Sprintf("%s:%d", s.config.Server.Host, s.config.Server.Port)),
		slog.String("cluster_addr", fmt.Sprintf("%s:%d", s.config.Cluster.BindAddr, s.config.Cluster.BindPort)),
	)

	return nil
}

// startQUICListener запускает QUIC listener и обрабатывает входящие соединения.
func (s *CoreServer) startQUICListener() error {
	// Получаем TLS конфигурацию для сервера
	tlsConfig, err := s.tlsProvider.ServerTLSConfig()
	if err != nil {
		return fmt.Errorf("get server TLS config: %w", err)
	}

	// Создаём QUIC конфигурацию
	quicConfig := &quic.Config{
		MaxIdleTimeout:         s.config.Server.QUIC.MaxIdleTimeout,
		MaxIncomingStreams:     s.config.Server.QUIC.MaxIncomingStreams,
		MaxIncomingUniStreams:  s.config.Server.QUIC.MaxIncomingStreams,
		KeepAlivePeriod:        0, // отключаем server-side keep-alive
		// Включаем 0-RTT для снижения latency первого запроса.
		// Защита от replay атак реализована через QUICGuard:
		// - Аутентификация происходит после подтверждения handshake
		// - Side effects (добавление в ConnMap, маршрутизация) только после auth
		Allow0RTT:                      true,
		InitialStreamReceiveWindow:     initialStreamReceiveWindow,
		MaxStreamReceiveWindow:         maxStreamReceiveWindow,
		InitialConnectionReceiveWindow: initialConnectionReceiveWindow,
		MaxConnectionReceiveWindow:     maxConnectionReceiveWindow,
	}

	// Слушаем на указанном адресе
	addr := fmt.Sprintf("%s:%d", s.config.Server.Host, s.config.Server.Port)
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{
		IP:   net.ParseIP(s.config.Server.Host),
		Port: s.config.Server.Port,
	})
	if err != nil {
		return fmt.Errorf("listen UDP: %w", err)
	}

	// Гарантируем закрытие при ошибке
	var success bool
	defer func() {
		if !success {
			if closeErr := udpConn.Close(); closeErr != nil {
				slog.Debug("failed to close UDP conn in error path",
					slog.String("error", closeErr.Error()),
				)
			}
		}
	}()

	transport := &quic.Transport{
		Conn: udpConn,
	}

	listener, err := transport.Listen(tlsConfig, quicConfig)
	if err != nil {
		return fmt.Errorf("listen QUIC: %w", err)
	}

	success = true // Успех, defer не закроет
	s.listener = listener

	slog.Info("QUIC listener started",
		slog.String("addr", addr),
	)

	// Запускаем горутину для обработки входящих соединений
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.acceptLoop()
	}()

	return nil
}

// acceptLoop принимает входящие QUIC соединения.
func (s *CoreServer) acceptLoop() {
	for {
		quicConn, err := s.listener.Accept(s.ctx)
		if err != nil {
			select {
			case <-s.ctx.Done():
				slog.Info("accept loop stopped")
				return
			default:
				slog.Error("accept connection failed",
					slog.String("error", err.Error()),
				)
				continue
			}
		}

		// Обрабатываем соединение в отдельной горутине
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleConnection(quicConn)
		}()
	}
}

// handleConnection обрабатывает одно клиентское соединение.
func (s *CoreServer) handleConnection(quicConn *quic.Conn) {
	remoteAddr := quicConn.RemoteAddr()

	// Создаём guard для защиты от 0-RTT
	guard := conn.NewQUICGuard(quicConn)

	// Аутентифицируем клиента
	pubkey, err := s.authenticateClient(guard)
	if err != nil {
		if closeErr := guard.Close(); closeErr != nil {
			slog.Debug("close guard failed after auth error",
				slog.String("remote_addr", remoteAddr.String()),
				slog.String("error", closeErr.Error()),
			)
		}
		slog.Warn("authentication failed",
			slog.String("remote_addr", remoteAddr.String()),
			slog.String("error", err.Error()),
		)
		return
	}

	// После успешной auth закрываем guard явно
	if err := guard.Close(); err != nil {
		slog.Debug("close guard failed after successful auth",
			slog.String("remote_addr", remoteAddr.String()),
			slog.String("error", err.Error()),
		)
	}

	slog.Info("client authenticated",
		slog.String("pubkey", fmt.Sprintf("%x", pubkey[:8])),
		slog.String("remote_addr", remoteAddr.String()),
	)

	// Добавляем в ConnMap
	nodeID := s.cluster.NodeID()
	s.connMap.Add(store.Pubkey(pubkey), nodeID)
	defer s.connMap.Remove(store.Pubkey(pubkey), nodeID)

	// TODO: Обработка сообщений от клиента
	// Сейчас просто держим соединение открытым
	<-s.ctx.Done()
}

// authenticateClient выполняет challenge-response аутентификацию.
func (s *CoreServer) authenticateClient(guard conn.Guard) (ed25519.PublicKey, error) {
	ctx, cancel := context.WithTimeout(s.ctx, s.config.Auth.AuthTimeout)
	defer cancel()

	// Ждём завершения TLS handshake
	if err := guard.WaitHandshake(ctx); err != nil {
		return nil, fmt.Errorf("wait handshake: %w", err)
	}

	// Получаем TLS session ID
	tlsSessionID, err := guard.TLSSessionID()
	if err != nil {
		return nil, fmt.Errorf("get TLS session ID: %w", err)
	}

	// Принимаем stream для аутентификации
	stream, err := guard.AcceptStream(ctx)
	if err != nil {
		return nil, fmt.Errorf("accept stream: %w", err)
	}
	defer func() {
		if err := stream.Close(); err != nil {
			slog.Warn("auth stream close failed", slog.String("error", err.Error()))
		}
	}()

	// Создаём challenge
	challenge, err := s.authenticator.CreateChallenge(tlsSessionID)
	if err != nil {
		return nil, fmt.Errorf("create challenge: %w", err)
	}

	// Отправляем challenge клиенту
	if err := writeProtoMessage(stream, challenge); err != nil {
		return nil, fmt.Errorf("write challenge: %w", err)
	}

	// Читаем ответ клиента
	authReq := &pb.AuthRequest{}
	if err := readProtoMessage(stream, authReq); err != nil {
		return nil, fmt.Errorf("read auth request: %w", err)
	}

	// Проверяем подпись
	result := s.authenticator.Verify(challenge, authReq, tlsSessionID)
	if !result.Success {
		// Отправляем ошибку клиенту
		authResp := &pb.AuthResponse{
			Success:      false,
			Error:        result.Error,
			ErrorMessage: result.ErrorMessage,
		}
		if writeErr := writeProtoMessage(stream, authResp); writeErr != nil {
			slog.Debug("failed to write auth error",
				slog.String("error", writeErr.Error()),
			)
		}
		return nil, fmt.Errorf("authentication failed: %s", result.ErrorMessage)
	}

	// Отправляем успех
	authResp := &pb.AuthResponse{
		Success: true,
	}
	if err := writeProtoMessage(stream, authResp); err != nil {
		return nil, fmt.Errorf("write auth response: %w", err)
	}

	return result.Pubkey, nil
}

// Shutdown gracefully останавливает сервер.
func (s *CoreServer) Shutdown(ctx context.Context) error {
	slog.Info("shutting down quill-core")

	// Останавливаем accept loop
	s.cancel()

	// Закрываем QUIC listener
	if s.listener != nil {
		if err := s.listener.Close(); err != nil {
			slog.Error("close QUIC listener failed",
				slog.String("error", err.Error()),
			)
		}
	}

	// Очищаем connMap (соединения уже закрыты через listener.Close)
	s.connMap.Clear()

	// Leave из кластера
	if s.cluster != nil && s.cluster.IsRunning() {
		if err := s.cluster.Leave(s.config.Cluster.LeaveTimeout); err != nil {
			slog.Error("cluster leave failed",
				slog.String("error", err.Error()),
			)
		}

		if err := s.cluster.Shutdown(); err != nil {
			slog.Error("cluster shutdown failed",
				slog.String("error", err.Error()),
			)
		}
	}

	// Ждём завершения всех горутин с таймаутом
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		slog.Info("quill-core stopped")
		return nil
	case <-ctx.Done():
		slog.Warn("shutdown timeout exceeded")
		return ctx.Err()
	}
}

// writeProtoMessage записывает protobuf сообщение в stream с length prefix.
func writeProtoMessage(w io.Writer, msg proto.Message) error {
	data, err := proto.Marshal(msg)
	if err != nil {
		return fmt.Errorf("marshal proto: %w", err)
	}

	// Записываем length prefix (4 bytes big-endian)
	lenBuf := make([]byte, transport.LengthPrefixSize)
	binary.BigEndian.PutUint32(lenBuf, uint32(len(data)))

	if _, err := w.Write(lenBuf); err != nil {
		return fmt.Errorf("write length: %w", err)
	}

	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("write data: %w", err)
	}

	return nil
}

// readProtoMessage читает protobuf сообщение из stream с length prefix.
func readProtoMessage(r io.Reader, msg proto.Message) error {
	// Читаем length prefix
	lenBuf := make([]byte, transport.LengthPrefixSize)
	if _, err := io.ReadFull(r, lenBuf); err != nil {
		return fmt.Errorf("read length: %w", err)
	}

	length := binary.BigEndian.Uint32(lenBuf)

	// Защита от слишком больших сообщений
	if length > transport.MaxMessageSize {
		return fmt.Errorf("message too large: %d > %d", length, transport.MaxMessageSize)
	}

	// Читаем данные
	data := make([]byte, length)
	if _, err := io.ReadFull(r, data); err != nil {
		return fmt.Errorf("read data: %w", err)
	}

	if err := proto.Unmarshal(data, msg); err != nil {
		return fmt.Errorf("unmarshal proto: %w", err)
	}

	return nil
}

// decodeHexKey декодирует hex строку в байты.
func decodeHexKey(hexKey string) ([]byte, error) {
	data, err := hex.DecodeString(hexKey)
	if err != nil {
		return nil, fmt.Errorf("decode hex: %w", err)
	}
	if len(data) != cluster.EncryptionKeySize {
		return nil, fmt.Errorf("invalid key size: got %d, want %d", len(data), cluster.EncryptionKeySize)
	}
	return data, nil
}
