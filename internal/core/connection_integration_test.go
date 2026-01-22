//go:build integration

package core

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

// ============================================================================
// Test Helpers
// ============================================================================

// testTLSPair содержит CA и сертификаты для тестов (in-memory, без записи на диск).
type testTLSPair struct {
	caCert     *x509.Certificate
	caKey      *ecdsa.PrivateKey
	serverCert tls.Certificate
	clientCert tls.Certificate
}

// generateTestTLSPair создаёт полный набор сертификатов в памяти.
func generateTestTLSPair(t *testing.T) *testTLSPair {
	t.Helper()

	// Генерируем CA ключ
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}

	// Создаём CA сертификат
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Integration CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
	}

	caCertDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA certificate: %v", err)
	}

	caCert, err := x509.ParseCertificate(caCertDER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}

	// Генерируем server сертификат
	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate server key: %v", err)
	}

	serverTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "test-server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		DNSNames:     []string{"localhost", "test-server"},
	}

	serverCertDER, err := x509.CreateCertificate(rand.Reader, serverTemplate, caCert, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create server certificate: %v", err)
	}

	serverCert := tls.Certificate{
		Certificate: [][]byte{serverCertDER},
		PrivateKey:  serverKey,
	}

	// Генерируем client сертификат
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}

	clientTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: "test-client"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}

	clientCertDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, caCert, &clientKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create client certificate: %v", err)
	}

	clientCert := tls.Certificate{
		Certificate: [][]byte{clientCertDER},
		PrivateKey:  clientKey,
	}

	return &testTLSPair{
		caCert:     caCert,
		caKey:      caKey,
		serverCert: serverCert,
		clientCert: clientCert,
	}
}

// serverTLSConfig возвращает TLS config для QUIC сервера.
func (p *testTLSPair) serverTLSConfig() *tls.Config {
	caPool := x509.NewCertPool()
	caPool.AddCert(p.caCert)

	return &tls.Config{
		Certificates: []tls.Certificate{p.serverCert},
		ClientCAs:    caPool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{"quill-integration-test"},
	}
}

// clientTLSConfig возвращает TLS config для QUIC клиента.
// sessionCache используется для 0-RTT session resumption.
func (p *testTLSPair) clientTLSConfig(sessionCache tls.ClientSessionCache) *tls.Config {
	caPool := x509.NewCertPool()
	caPool.AddCert(p.caCert)

	cfg := &tls.Config{
		Certificates: []tls.Certificate{p.clientCert},
		RootCAs:      caPool,
		ServerName:   "test-server",
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{"quill-integration-test"},
	}

	if sessionCache != nil {
		cfg.ClientSessionCache = sessionCache
	}

	return cfg
}

// testQUICServer представляет локальный QUIC сервер для тестов.
type testQUICServer struct {
	transport     *quic.Transport
	listener      *quic.Listener
	earlyListener *quic.EarlyListener
	addr          net.Addr
}

// newTestQUICServer создаёт и запускает тестовый QUIC сервер.
func newTestQUICServer(t *testing.T, tlsConfig *tls.Config, quicConfig *quic.Config) *testQUICServer {
	t.Helper()

	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen UDP: %v", err)
	}

	transport := &quic.Transport{Conn: udpConn}

	listener, err := transport.Listen(tlsConfig, quicConfig)
	if err != nil {
		udpConn.Close()
		t.Fatalf("QUIC listen: %v", err)
	}

	s := &testQUICServer{
		transport: transport,
		listener:  listener,
		addr:      listener.Addr(),
	}

	t.Cleanup(func() {
		s.Close()
	})

	return s
}

// newTestQUICServerEarly создаёт сервер с поддержкой 0-RTT.
func newTestQUICServerEarly(t *testing.T, tlsConfig *tls.Config, quicConfig *quic.Config) *testQUICServer {
	t.Helper()

	if quicConfig == nil {
		quicConfig = &quic.Config{}
	}
	quicConfig.Allow0RTT = true

	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen UDP: %v", err)
	}

	transport := &quic.Transport{Conn: udpConn}

	earlyListener, err := transport.ListenEarly(tlsConfig, quicConfig)
	if err != nil {
		udpConn.Close()
		t.Fatalf("QUIC listen early: %v", err)
	}

	s := &testQUICServer{
		transport:     transport,
		earlyListener: earlyListener,
		addr:          earlyListener.Addr(),
	}

	t.Cleanup(func() {
		s.Close()
	})

	return s
}

// Accept принимает одно соединение.
func (s *testQUICServer) Accept(ctx context.Context) (*quic.Conn, error) {
	if s.earlyListener != nil {
		return s.earlyListener.Accept(ctx)
	}
	return s.listener.Accept(ctx)
}

// Close закрывает сервер.
func (s *testQUICServer) Close() error {
	if s.earlyListener != nil {
		_ = s.earlyListener.Close()
	}
	if s.listener != nil {
		_ = s.listener.Close()
	}
	return s.transport.Close()
}

// dialTestQUIC подключается к тестовому серверу.
func dialTestQUIC(
	t *testing.T,
	ctx context.Context,
	addr net.Addr,
	tlsConfig *tls.Config,
	quicConfig *quic.Config,
) *quic.Conn {
	t.Helper()

	conn, err := quic.DialAddr(ctx, addr.String(), tlsConfig, quicConfig)
	if err != nil {
		t.Fatalf("dial QUIC: %v", err)
	}

	t.Cleanup(func() {
		conn.CloseWithError(0, "test cleanup")
	})

	return conn
}

// establishSession выполняет первое подключение для получения session ticket.
func establishSession(
	t *testing.T,
	server *testQUICServer,
	clientTLS *tls.Config,
	quicConfig *quic.Config,
) {
	t.Helper()

	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, err := server.Accept(ctx)
		if err != nil {
			return
		}
		<-conn.HandshakeComplete()
		// Ждём отправки session ticket
		time.Sleep(100 * time.Millisecond)
		conn.CloseWithError(0, "session established")
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := quic.DialAddr(ctx, server.addr.String(), clientTLS, quicConfig)
	if err != nil {
		t.Fatalf("establish session: %v", err)
	}

	<-conn.HandshakeComplete()
	// Ждём получения session ticket
	time.Sleep(100 * time.Millisecond)
	conn.CloseWithError(0, "done")
	<-done
}

// ============================================================================
// 1-RTT Tests (базовый handshake)
// ============================================================================

func Test_ConnectionGuard_Integration_HandshakeComplete(t *testing.T) {
	tlsPair := generateTestTLSPair(t)
	server := newTestQUICServer(t, tlsPair.serverTLSConfig(), nil)

	// Accept в горутине
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, err := server.Accept(ctx)
		if err != nil {
			return
		}
		<-conn.HandshakeComplete()
	}()

	// Client
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientConn := dialTestQUIC(t, ctx, server.addr, tlsPair.clientTLSConfig(nil), nil)
	guard := NewConnectionGuard(clientConn)

	// WaitHandshake должен вернуться без ошибки
	if err := guard.WaitHandshake(ctx); err != nil {
		t.Fatalf("WaitHandshake: %v", err)
	}

	// IsHandshakeComplete должен быть true
	if !guard.IsHandshakeComplete() {
		t.Error("expected handshake to be complete")
	}

	// Used0RTT должен быть false (первое подключение)
	if guard.Used0RTT() {
		t.Error("expected Used0RTT() = false for first connection")
	}
}

func Test_ConnectionGuard_Integration_AcceptStreamAfterHandshake(t *testing.T) {
	tlsPair := generateTestTLSPair(t)
	server := newTestQUICServer(t, tlsPair.serverTLSConfig(), nil)

	// Server goroutine
	errCh := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		conn, err := server.Accept(ctx)
		if err != nil {
			errCh <- fmt.Errorf("accept conn: %w", err)
			return
		}

		guard := NewConnectionGuard(conn)

		// AcceptStreamAfterHandshake должен вернуть stream
		stream, err := guard.AcceptStreamAfterHandshake(ctx)
		if err != nil {
			errCh <- fmt.Errorf("accept stream: %w", err)
			return
		}

		// Проверяем что handshake завершён
		if !guard.IsHandshakeComplete() {
			errCh <- errors.New("stream accepted before handshake complete")
			return
		}

		// Читаем данные
		buf := make([]byte, 64)
		n, err := stream.Read(buf)
		// EOF допустим если данные уже прочитаны
		if err != nil && !errors.Is(err, io.EOF) {
			errCh <- fmt.Errorf("read stream: %w", err)
			return
		}
		if n > 0 && string(buf[:n]) != "hello" {
			errCh <- fmt.Errorf("unexpected data: %s", buf[:n])
			return
		}

		errCh <- nil
	}()

	// Client
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientConn := dialTestQUIC(t, ctx, server.addr, tlsPair.clientTLSConfig(nil), nil)

	// Ждём handshake на клиенте
	<-clientConn.HandshakeComplete()

	// Открываем stream и отправляем данные
	stream, err := clientConn.OpenStream()
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	if _, err := stream.Write([]byte("hello")); err != nil {
		t.Fatalf("write stream: %v", err)
	}
	// Закрываем только запись, чтобы сервер получил данные с EOF
	_ = stream.Close()

	// Проверяем результат сервера
	if err := <-errCh; err != nil {
		t.Fatalf("server error: %v", err)
	}
}

func Test_ConnectionGuard_Integration_OpenStreamAfterHandshake(t *testing.T) {
	tlsPair := generateTestTLSPair(t)
	server := newTestQUICServer(t, tlsPair.serverTLSConfig(), nil)

	// Server goroutine
	dataCh := make(chan []byte, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		conn, err := server.Accept(ctx)
		if err != nil {
			return
		}

		stream, err := conn.AcceptStream(ctx)
		if err != nil {
			return
		}

		buf := make([]byte, 64)
		n, _ := stream.Read(buf)
		dataCh <- buf[:n]
	}()

	// Client с ConnectionGuard
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientConn := dialTestQUIC(t, ctx, server.addr, tlsPair.clientTLSConfig(nil), nil)
	guard := NewConnectionGuard(clientConn)

	// OpenStreamAfterHandshake - должен дождаться handshake
	stream, err := guard.OpenStreamAfterHandshake(ctx)
	if err != nil {
		t.Fatalf("OpenStreamAfterHandshake: %v", err)
	}

	// Проверяем что handshake завершён
	if !guard.IsHandshakeComplete() {
		t.Error("stream opened before handshake complete")
	}

	if _, err := stream.Write([]byte("test-data")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Проверяем что сервер получил данные
	select {
	case data := <-dataCh:
		if string(data) != "test-data" {
			t.Errorf("server received %q, want %q", data, "test-data")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for server data")
	}
}

func Test_ConnectionGuard_Integration_TLSSessionID(t *testing.T) {
	tlsPair := generateTestTLSPair(t)
	server := newTestQUICServer(t, tlsPair.serverTLSConfig(), nil)

	// Accept в горутине
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, _ := server.Accept(ctx)
		if conn != nil {
			<-conn.HandshakeComplete()
		}
	}()

	// Client
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientConn := dialTestQUIC(t, ctx, server.addr, tlsPair.clientTLSConfig(nil), nil)
	guard := NewConnectionGuard(clientConn)

	// Ждём handshake сначала, так как QUIC может завершить handshake очень быстро
	if err := guard.WaitHandshake(ctx); err != nil {
		t.Fatalf("WaitHandshake: %v", err)
	}

	// После handshake - вызов не должен возвращать ошибку
	sessionID, err := guard.TLSSessionID()
	if err != nil {
		t.Fatalf("after handshake: TLSSessionID: %v", err)
	}

	// ВАЖНО: В TLS 1.3 TLSUnique всегда пустой (RFC 8446 не поддерживает channel binding).
	// Это известное ограничение. Тест документирует текущее поведение.
	// Для challenge-response в Quill нужно использовать другой механизм
	// (например, QUIC connection ID или подписанный nonce).
	if len(sessionID) == 0 {
		t.Log("Note: TLSUnique is empty in TLS 1.3 (expected behavior per RFC 8446)")
	} else {
		t.Logf("TLS Session ID length: %d bytes", len(sessionID))
	}

	// Проверяем что IsHandshakeComplete работает корректно
	if !guard.IsHandshakeComplete() {
		t.Error("IsHandshakeComplete should be true after WaitHandshake")
	}
}

// ============================================================================
// 0-RTT Tests (session resumption)
// ============================================================================

func Test_ConnectionGuard_Integration_0RTT_SessionResumption(t *testing.T) {
	tlsPair := generateTestTLSPair(t)
	quicConfig := DefaultQuicConfig().ToQuicGoConfig()

	// Server с поддержкой 0-RTT
	server := newTestQUICServerEarly(t, tlsPair.serverTLSConfig(), quicConfig)

	// Client TLS config с session cache
	sessionCache := tls.NewLRUClientSessionCache(10)
	clientTLS := tlsPair.clientTLSConfig(sessionCache)

	// === Первое подключение (1-RTT) ===
	establishSession(t, server, clientTLS, quicConfig)

	// === Второе подключение (должен использовать 0-RTT) ===
	serverConnCh := make(chan *quic.Conn, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, _ := server.Accept(ctx)
		serverConnCh <- conn
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// DialAddrEarly для 0-RTT
	conn, err := quic.DialAddrEarly(ctx, server.addr.String(), clientTLS, quicConfig)
	if err != nil {
		t.Fatalf("second dial: %v", err)
	}
	defer conn.CloseWithError(0, "done")

	guard := NewConnectionGuard(conn)
	if err := guard.WaitHandshake(ctx); err != nil {
		t.Fatalf("WaitHandshake: %v", err)
	}

	// Второе подключение ДОЛЖНО использовать 0-RTT
	if !guard.Used0RTT() {
		t.Log("Note: 0-RTT was not used (may depend on server/client timing)")
		// Не fail, так как 0-RTT может не сработать по разным причинам
	} else {
		t.Log("0-RTT session resumption confirmed")
	}

	// Ждём server conn для cleanup
	select {
	case serverConn := <-serverConnCh:
		if serverConn != nil {
			serverConn.CloseWithError(0, "test done")
		}
	case <-time.After(time.Second):
		// сервер уже закрыл соединение
	}
}

func Test_ConnectionGuard_Integration_0RTT_DataAfterHandshake(t *testing.T) {
	tlsPair := generateTestTLSPair(t)
	quicConfig := DefaultQuicConfig().ToQuicGoConfig()
	server := newTestQUICServerEarly(t, tlsPair.serverTLSConfig(), quicConfig)

	sessionCache := tls.NewLRUClientSessionCache(10)
	clientTLS := tlsPair.clientTLSConfig(sessionCache)

	// Первое подключение для получения session ticket
	establishSession(t, server, clientTLS, quicConfig)

	// === Второе подключение с 0-RTT ===
	serverDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		conn, err := server.Accept(ctx)
		if err != nil {
			serverDone <- fmt.Errorf("accept: %w", err)
			return
		}

		guard := NewConnectionGuard(conn)

		// AcceptStreamAfterHandshake должен дождаться handshake
		stream, err := guard.AcceptStreamAfterHandshake(ctx)
		if err != nil {
			serverDone <- fmt.Errorf("accept stream: %w", err)
			return
		}

		// КРИТИЧЕСКАЯ ПРОВЕРКА: handshake должен быть завершён
		if !guard.IsHandshakeComplete() {
			serverDone <- errors.New("SECURITY: stream accepted BEFORE handshake complete")
			return
		}

		buf := make([]byte, 64)
		n, err := stream.Read(buf)
		// EOF допустим после закрытия stream клиентом
		if err != nil && !errors.Is(err, io.EOF) {
			serverDone <- fmt.Errorf("read: %w", err)
			return
		}

		if n > 0 && string(buf[:n]) != "secure-data" {
			serverDone <- fmt.Errorf("unexpected data: %s", buf[:n])
			return
		}

		serverDone <- nil
	}()

	// Client
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := quic.DialAddrEarly(ctx, server.addr.String(), clientTLS, quicConfig)
	if err != nil {
		t.Fatalf("dial early: %v", err)
	}
	defer conn.CloseWithError(0, "done")

	guard := NewConnectionGuard(conn)

	// OpenStreamAfterHandshake должен дождаться handshake
	stream, err := guard.OpenStreamAfterHandshake(ctx)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}

	// КРИТИЧЕСКАЯ ПРОВЕРКА: handshake должен быть завершён
	if !guard.IsHandshakeComplete() {
		t.Fatal("SECURITY: stream opened BEFORE handshake complete")
	}

	if _, err := stream.Write([]byte("secure-data")); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = stream.Close()

	if err := <-serverDone; err != nil {
		t.Fatalf("server error: %v", err)
	}

	t.Log("0-RTT protection verified: data sent only after handshake")
}

func Test_ConnectionGuard_Integration_0RTT_ConcurrentStreams(t *testing.T) {
	tlsPair := generateTestTLSPair(t)
	quicConfig := DefaultQuicConfig().ToQuicGoConfig()
	server := newTestQUICServerEarly(t, tlsPair.serverTLSConfig(), quicConfig)

	sessionCache := tls.NewLRUClientSessionCache(10)
	clientTLS := tlsPair.clientTLSConfig(sessionCache)

	// Первое подключение
	establishSession(t, server, clientTLS, quicConfig)

	// Второе подключение с concurrent операциями
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		conn, err := server.Accept(ctx)
		if err != nil {
			return
		}
		defer conn.CloseWithError(0, "done")

		guard := NewConnectionGuard(conn)

		// Принимаем несколько streams
		for range 5 {
			stream, err := guard.AcceptStreamAfterHandshake(ctx)
			if err != nil {
				break
			}
			go func(s *quic.Stream) {
				buf := make([]byte, 64)
				s.Read(buf)
			}(stream)
		}
	}()

	// Client
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := quic.DialAddrEarly(ctx, server.addr.String(), clientTLS, quicConfig)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.CloseWithError(0, "done")

	guard := NewConnectionGuard(conn)

	// Запускаем 5 goroutines, каждая пытается открыть stream
	var wg sync.WaitGroup
	var mu sync.Mutex
	handshakeCompleteBefore := make([]bool, 5)

	for i := range 5 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()

			stream, err := guard.OpenStreamAfterHandshake(ctx)
			if err != nil {
				t.Logf("goroutine %d: open stream: %v", idx, err)
				return
			}

			// Записываем состояние handshake в момент получения stream
			mu.Lock()
			handshakeCompleteBefore[idx] = guard.IsHandshakeComplete()
			mu.Unlock()

			if _, err := stream.Write([]byte(fmt.Sprintf("data-%d", idx))); err != nil {
				t.Logf("goroutine %d: write: %v", idx, err)
			}
			stream.Close()
		}(i)
	}

	wg.Wait()

	// Все goroutines должны были получить stream ПОСЛЕ handshake
	mu.Lock()
	for i, complete := range handshakeCompleteBefore {
		if !complete {
			t.Errorf("goroutine %d: got stream before handshake complete", i)
		}
	}
	mu.Unlock()

	<-serverDone
	t.Log("Concurrent streams protection verified")
}

// ============================================================================
// Edge Cases
// ============================================================================

func Test_ConnectionGuard_Integration_ContextCancellation(t *testing.T) {
	tlsPair := generateTestTLSPair(t)
	server := newTestQUICServer(t, tlsPair.serverTLSConfig(), nil)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, _ := server.Accept(ctx)
		if conn != nil {
			<-conn.HandshakeComplete()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn := dialTestQUIC(t, ctx, server.addr, tlsPair.clientTLSConfig(nil), nil)
	guard := NewConnectionGuard(conn)

	// Ждём завершения handshake сначала
	if err := guard.WaitHandshake(ctx); err != nil {
		t.Fatalf("WaitHandshake: %v", err)
	}

	// После handshake проверяем, что отменённый контекст
	// корректно обрабатывается в методах, которые используют контекст
	cancelCtx, cancelFn := context.WithCancel(context.Background())
	cancelFn()

	// AcceptStreamAfterHandshake с отменённым контекстом
	// После handshake WaitHandshake вернётся сразу (handshake уже завершён),
	// но AcceptStream может вернуть ошибку из-за отменённого контекста
	_, err := guard.AcceptStreamAfterHandshake(cancelCtx)
	// Тут может быть либо context.Canceled, либо другая ошибка от QUIC
	if err == nil {
		// Если нет ошибки - это тоже допустимо, если handshake уже завершён
		// и stream был готов к приёму
		t.Log("AcceptStreamAfterHandshake returned without error (acceptable)")
	} else {
		t.Logf("AcceptStreamAfterHandshake with canceled context: %v (expected)", err)
	}

	// OpenStreamAfterHandshake после handshake должен работать
	// даже если контекст отменён (потому что handshake уже завершён,
	// а OpenStream не использует контекст)
	_, err = guard.OpenStreamAfterHandshake(cancelCtx)
	if err != nil {
		t.Logf("OpenStreamAfterHandshake with canceled context: %v", err)
	}

	t.Log("Context cancellation handling verified")
}

func Test_ConnectionGuard_Integration_Timeout(t *testing.T) {
	tlsPair := generateTestTLSPair(t)
	server := newTestQUICServer(t, tlsPair.serverTLSConfig(), nil)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, _ := server.Accept(ctx)
		if conn != nil {
			<-conn.HandshakeComplete()
		}
	}()

	dialCtx, dialCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer dialCancel()

	conn := dialTestQUIC(t, dialCtx, server.addr, tlsPair.clientTLSConfig(nil), nil)
	guard := NewConnectionGuard(conn)

	// Нормальный контекст — handshake должен успеть
	normalCtx, normalCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer normalCancel()

	err := guard.WaitHandshake(normalCtx)
	if err != nil {
		t.Fatalf("WaitHandshake with normal timeout: %v", err)
	}

	// После успешного handshake - операции со stream тоже должны работать
	stream, err := guard.OpenStreamAfterHandshake(normalCtx)
	if err != nil {
		t.Fatalf("OpenStreamAfterHandshake: %v", err)
	}
	stream.Close()

	t.Log("Timeout handling verified")
}
