package core

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"google.golang.org/protobuf/proto"

	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

// mockSendStream реализует минимальный mock для quic.SendStream.
type mockSendStream struct {
	mu            sync.Mutex
	writtenData   []byte
	writeErr      error
	closed        bool
	closeErr      error
	writeDeadline time.Time
}

func (m *mockSendStream) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writeErr != nil {
		return 0, m.writeErr
	}
	m.writtenData = append(m.writtenData, p...)
	return len(p), nil
}

func (m *mockSendStream) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return m.closeErr
}

func (m *mockSendStream) SetWriteDeadline(t time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writeDeadline = t
	return nil
}

func (m *mockSendStream) CancelWrite(_ quic.StreamErrorCode) {}

func (m *mockSendStream) Context() context.Context {
	return context.Background()
}

func (m *mockSendStream) StreamID() quic.StreamID {
	return 0
}

func (m *mockSendStream) SetReliableBoundary() {}

func (m *mockSendStream) WrittenData() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]byte, len(m.writtenData))
	copy(result, m.writtenData)
	return result
}

func (m *mockSendStream) IsClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

func (m *mockSendStream) WriteDeadline() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.writeDeadline
}

// Тесты для ClientConnection

func TestClientConnection_NewClientConnection(t *testing.T) {
	pk := testPubkey(1)

	// К сожалению, quic.Conn не является интерфейсом, поэтому мы не можем
	// легко мокировать его. Тестируем только базовую логику.
	cc := &ClientConnection{
		pubkey:     pk,
		remoteAddr: &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 12345},
		createdAt:  time.Now(),
		lastActive: time.Now(),
	}

	if cc.Pubkey() != pk {
		t.Errorf("Pubkey() = %v, want %v", cc.Pubkey(), pk)
	}

	if cc.RemoteAddr() == nil {
		t.Error("RemoteAddr() = nil")
	}

	if cc.CreatedAt().IsZero() {
		t.Error("CreatedAt() is zero")
	}

	if cc.LastActive().IsZero() {
		t.Error("LastActive() is zero")
	}

	if cc.IsClosed() {
		t.Error("IsClosed() = true, want false")
	}
}

func TestClientConnection_IsClosed(t *testing.T) {
	cc := &ClientConnection{
		pubkey: testPubkey(1),
	}

	if cc.IsClosed() {
		t.Error("IsClosed() = true before close, want false")
	}

	cc.mu.Lock()
	cc.closed = true
	cc.mu.Unlock()

	if !cc.IsClosed() {
		t.Error("IsClosed() = false after close, want true")
	}
}

func TestClientConnection_Send_Closed(t *testing.T) {
	cc := &ClientConnection{
		pubkey: testPubkey(1),
		closed: true,
	}

	toPk := testPubkey(2)
	fromPk := testPubkey(1)
	env := &pb.Envelope{
		ToPubkey:   toPk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
	}

	err := cc.Send(context.Background(), env)
	if !errors.Is(err, ErrConnectionClosed) {
		t.Errorf("Send() error = %v, want ErrConnectionClosed", err)
	}
}

func TestClientConnection_Close_AlreadyClosed(t *testing.T) {
	cc := &ClientConnection{
		pubkey: testPubkey(1),
		closed: true,
	}

	err := cc.Close()
	if err != nil {
		t.Errorf("Close() on already closed = %v, want nil", err)
	}
}

// TestClientConnection_Concurrent проверяет thread-safety.
func TestClientConnection_Concurrent(t *testing.T) {
	cc := &ClientConnection{
		pubkey:     testPubkey(1),
		lastActive: time.Now(),
	}

	var wg sync.WaitGroup
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = cc.IsClosed()
			_ = cc.LastActive()
			_ = cc.Pubkey()
		}()
	}
	wg.Wait()
}

// sendStreamInterface определяет интерфейс для тестирования.
type sendStreamInterface interface {
	Write(p []byte) (int, error)
	Close() error
	SetWriteDeadline(t time.Time) error
}

// testableClientConnection — версия ClientConnection для тестов.
// Использует интерфейс вместо конкретного типа.
type testableClientConnection struct {
	pubkey Pubkey

	mu         sync.Mutex
	pushStream sendStreamInterface
	lastActive time.Time
	closed     bool
}

func (c *testableClientConnection) Send(ctx context.Context, env *pb.Envelope) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrConnectionClosed
	}

	// Тест: stream уже инициализирован
	if c.pushStream == nil {
		return errors.New("push stream not initialized")
	}

	data, err := proto.Marshal(env)
	if err != nil {
		return err
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = c.pushStream.SetWriteDeadline(deadline)
	}

	// Атомарная запись: length (4 bytes) + data в один буфер
	packet := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(packet[:4], uint32(len(data)))
	copy(packet[4:], data)

	if _, err := c.pushStream.Write(packet); err != nil {
		return err
	}

	c.lastActive = time.Now()
	return nil
}

func TestTestableClientConnection_Send(t *testing.T) {
	stream := &mockSendStream{}
	cc := &testableClientConnection{
		pubkey:     testPubkey(1),
		pushStream: stream,
		lastActive: time.Now(),
	}

	toPk := testPubkey(2)
	fromPk := testPubkey(1)
	env := &pb.Envelope{
		ToPubkey:   toPk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
		Payload:    []byte("test"),
	}

	err := cc.Send(context.Background(), env)
	if err != nil {
		t.Errorf("Send() error = %v", err)
	}

	written := stream.WrittenData()
	if len(written) == 0 {
		t.Error("no data written to stream")
	}

	// Проверяем length prefix (first 4 bytes)
	if len(written) < 4 {
		t.Fatal("written data too short for length prefix")
	}

	length := binary.BigEndian.Uint32(written[:4])
	if int(length) != len(written)-4 {
		t.Errorf("length prefix = %d, want %d", length, len(written)-4)
	}

	// Проверяем что данные десериализуются
	var decoded pb.Envelope
	if err := proto.Unmarshal(written[4:], &decoded); err != nil {
		t.Errorf("unmarshal written data: %v", err)
	}

	if decoded.GetNonce() != 123 {
		t.Errorf("decoded nonce = %d, want 123", decoded.GetNonce())
	}
}

func TestTestableClientConnection_Send_WriteError(t *testing.T) {
	writeErr := errors.New("write failed")
	stream := &mockSendStream{writeErr: writeErr}
	cc := &testableClientConnection{
		pubkey:     testPubkey(1),
		pushStream: stream,
		lastActive: time.Now(),
	}

	toPk := testPubkey(2)
	fromPk := testPubkey(1)
	env := &pb.Envelope{
		ToPubkey:   toPk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
	}

	err := cc.Send(context.Background(), env)
	if err == nil {
		t.Error("Send() error = nil, want error")
	}
}

func TestTestableClientConnection_Send_Closed(t *testing.T) {
	stream := &mockSendStream{}
	cc := &testableClientConnection{
		pubkey:     testPubkey(1),
		pushStream: stream,
		closed:     true,
	}

	toPk := testPubkey(2)
	fromPk := testPubkey(1)
	env := &pb.Envelope{
		ToPubkey:   toPk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
	}

	err := cc.Send(context.Background(), env)
	if !errors.Is(err, ErrConnectionClosed) {
		t.Errorf("Send() error = %v, want ErrConnectionClosed", err)
	}
}

func TestTestableClientConnection_Send_WithDeadline(t *testing.T) {
	stream := &mockSendStream{}
	cc := &testableClientConnection{
		pubkey:     testPubkey(1),
		pushStream: stream,
		lastActive: time.Now(),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	toPk := testPubkey(2)
	fromPk := testPubkey(1)
	env := &pb.Envelope{
		ToPubkey:   toPk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
	}

	err := cc.Send(ctx, env)
	if err != nil {
		t.Errorf("Send() error = %v", err)
	}

	// Проверяем что deadline был установлен
	deadline := stream.WriteDeadline()
	if deadline.IsZero() {
		t.Error("write deadline was not set")
	}
}

func TestTestableClientConnection_Send_NoStream(t *testing.T) {
	cc := &testableClientConnection{
		pubkey:     testPubkey(1),
		pushStream: nil, // не инициализирован
		lastActive: time.Now(),
	}

	toPk := testPubkey(2)
	fromPk := testPubkey(1)
	env := &pb.Envelope{
		ToPubkey:   toPk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
	}

	err := cc.Send(context.Background(), env)
	if err == nil {
		t.Error("Send() error = nil, want error for nil stream")
	}
}

// Проверяем что интерфейс io.Writer поддерживается mockSendStream
var _ io.Writer = (*mockSendStream)(nil)
