package signaling

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/protocol"
	"google.golang.org/protobuf/proto"
)

// mockTransport реализует MessageTransport для тестов.
type mockTransport struct {
	mu      sync.Mutex
	sent    []*pb.Envelope
	inCh    chan *pb.Envelope
	sendErr error
	closed  bool
}

func newMockTransport() *mockTransport {
	return &mockTransport{
		inCh: make(chan *pb.Envelope, 100),
	}
}

func (m *mockTransport) Send(_ context.Context, env *pb.Envelope) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sendErr != nil {
		return m.sendErr
	}
	m.sent = append(m.sent, env)
	return nil
}

func (m *mockTransport) IncomeCh() <-chan *pb.Envelope {
	return m.inCh
}

func (m *mockTransport) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		close(m.inCh)
		m.closed = true
	}
}

func (m *mockTransport) SentMessages() []*pb.Envelope {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*pb.Envelope{}, m.sent...)
}

func TestTransport_SendOffer(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	toPub, _, _ := ed25519.GenerateKey(rand.Reader)
	toPubkey, _ := protocol.PubkeyFromEd25519(toPub)

	offer, _ := CreateSignedOffer(testSDP, priv)

	ctx := context.Background()
	if err := tr.SendOffer(ctx, toPubkey, offer); err != nil {
		t.Fatalf("SendOffer: %v", err)
	}

	sent := mock.SentMessages()
	if len(sent) != 1 {
		t.Fatalf("expected 1 sent message, got %d", len(sent))
	}

	env := sent[0]
	if !bytes.Equal(env.ToPubkey, toPubkey.Bytes()) {
		t.Error("ToPubkey mismatch")
	}

	var msg pb.ClientMessage
	if err := proto.Unmarshal(env.Payload, &msg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if msg.Type != pb.ClientMessage_TYPE_WEBRTC_OFFER {
		t.Errorf("type: got %v, want TYPE_WEBRTC_OFFER", msg.Type)
	}
}

func TestTransport_SendAnswer(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	toPub, _, _ := ed25519.GenerateKey(rand.Reader)
	toPubkey, _ := protocol.PubkeyFromEd25519(toPub)

	answer, _ := CreateSignedAnswer(testSDP, priv)

	ctx := context.Background()
	if err := tr.SendAnswer(ctx, toPubkey, answer); err != nil {
		t.Fatalf("SendAnswer: %v", err)
	}

	sent := mock.SentMessages()
	if len(sent) != 1 {
		t.Fatalf("expected 1 sent message, got %d", len(sent))
	}

	var msg pb.ClientMessage
	if err := proto.Unmarshal(sent[0].Payload, &msg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if msg.Type != pb.ClientMessage_TYPE_WEBRTC_ANSWER {
		t.Errorf("type: got %v, want TYPE_WEBRTC_ANSWER", msg.Type)
	}
}

func TestTransport_SendCandidate(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	toPub, _, _ := ed25519.GenerateKey(rand.Reader)
	toPubkey, _ := protocol.PubkeyFromEd25519(toPub)

	candidate := NewICECandidate(&pb.ICECandidate{
		Candidate:     "candidate:1 1 UDP 2130706431 192.168.1.1 54321 typ host",
		SdpMid:        "0",
		SdpMlineIndex: 0,
	})

	ctx := context.Background()
	if err := tr.SendCandidate(ctx, toPubkey, candidate); err != nil {
		t.Fatalf("SendCandidate: %v", err)
	}

	sent := mock.SentMessages()
	if len(sent) != 1 {
		t.Fatalf("expected 1 sent message, got %d", len(sent))
	}

	var msg pb.ClientMessage
	if err := proto.Unmarshal(sent[0].Payload, &msg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if msg.Type != pb.ClientMessage_TYPE_WEBRTC_CANDIDATE {
		t.Errorf("type: got %v, want TYPE_WEBRTC_CANDIDATE", msg.Type)
	}
}

func TestTransport_OnOffer(t *testing.T) {
	mock := newMockTransport()
	senderPub, senderPriv, _ := ed25519.GenerateKey(rand.Reader)
	_, receiverPriv, _ := ed25519.GenerateKey(rand.Reader)

	senderPubkey, _ := protocol.PubkeyFromEd25519(senderPub)

	tr := NewTransport(mock, receiverPriv)

	var received atomic.Value
	var wg sync.WaitGroup
	wg.Add(1)

	tr.OnOffer(func(from protocol.Pubkey, offer *SignedOffer) {
		received.Store(struct {
			from  protocol.Pubkey
			offer *SignedOffer
		}{from, offer})
		wg.Done()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := tr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = tr.Close() }()

	offer, _ := CreateSignedOffer(testSDP, senderPriv)
	offerContent, _ := proto.Marshal(offer.Proto())

	msg := &pb.ClientMessage{
		Type:    pb.ClientMessage_TYPE_WEBRTC_OFFER,
		Content: offerContent,
	}
	payload, _ := proto.Marshal(msg)

	mock.inCh <- &pb.Envelope{
		FromPubkey: senderPubkey.Bytes(),
		Payload:    payload,
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for OnOffer callback")
	}

	r := received.Load().(struct {
		from  protocol.Pubkey
		offer *SignedOffer
	})

	if r.from != senderPubkey {
		t.Error("from pubkey mismatch")
	}

	if r.offer.SDP() != testSDP {
		t.Error("offer SDP mismatch")
	}
}

func TestTransport_OnAnswer(t *testing.T) {
	mock := newMockTransport()
	senderPub, senderPriv, _ := ed25519.GenerateKey(rand.Reader)
	_, receiverPriv, _ := ed25519.GenerateKey(rand.Reader)

	senderPubkey, _ := protocol.PubkeyFromEd25519(senderPub)

	tr := NewTransport(mock, receiverPriv)

	var received atomic.Value
	var wg sync.WaitGroup
	wg.Add(1)

	tr.OnAnswer(func(from protocol.Pubkey, answer *SignedAnswer) {
		received.Store(struct {
			from   protocol.Pubkey
			answer *SignedAnswer
		}{from, answer})
		wg.Done()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := tr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = tr.Close() }()

	answer, _ := CreateSignedAnswer(testSDP, senderPriv)
	answerContent, _ := proto.Marshal(answer.Proto())

	msg := &pb.ClientMessage{
		Type:    pb.ClientMessage_TYPE_WEBRTC_ANSWER,
		Content: answerContent,
	}
	payload, _ := proto.Marshal(msg)

	mock.inCh <- &pb.Envelope{
		FromPubkey: senderPubkey.Bytes(),
		Payload:    payload,
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for OnAnswer callback")
	}

	r := received.Load().(struct {
		from   protocol.Pubkey
		answer *SignedAnswer
	})

	if r.from != senderPubkey {
		t.Error("from pubkey mismatch")
	}
}

func TestTransport_CandidateRateLimit(t *testing.T) {
	mock := newMockTransport()
	senderPub, _, _ := ed25519.GenerateKey(rand.Reader)
	_, receiverPriv, _ := ed25519.GenerateKey(rand.Reader)

	senderPubkey, _ := protocol.PubkeyFromEd25519(senderPub)

	tr := NewTransport(mock, receiverPriv)

	var callCount atomic.Int32

	tr.OnCandidate(func(_ protocol.Pubkey, _ *ICECandidate) {
		callCount.Add(1)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := tr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	candidate := &pb.ICECandidate{
		Candidate: "candidate:1 1 UDP 2130706431 192.168.1.1 54321 typ host",
	}
	candidateContent, _ := proto.Marshal(candidate)

	for i := range CandidateRateLimit + 5 {
		msg := &pb.ClientMessage{
			Type:    pb.ClientMessage_TYPE_WEBRTC_CANDIDATE,
			MsgId:   uint64(i),
			Content: candidateContent,
		}
		payload, _ := proto.Marshal(msg)

		mock.inCh <- &pb.Envelope{
			FromPubkey: senderPubkey.Bytes(),
			Payload:    payload,
		}
	}

	// Закрываем канал и ждём завершения — гарантирует обработку всех сообщений
	mock.Close()
	_ = tr.Close()

	count := callCount.Load()
	if count > int32(CandidateRateLimit) {
		t.Errorf("rate limit not enforced: got %d calls, limit is %d", count, CandidateRateLimit)
	}
}

func TestTransport_InvalidSignature(t *testing.T) {
	mock := newMockTransport()
	senderPub, _, _ := ed25519.GenerateKey(rand.Reader)
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	_, receiverPriv, _ := ed25519.GenerateKey(rand.Reader)

	senderPubkey, _ := protocol.PubkeyFromEd25519(senderPub)

	tr := NewTransport(mock, receiverPriv)

	var called atomic.Bool

	tr.OnOffer(func(_ protocol.Pubkey, _ *SignedOffer) {
		called.Store(true)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := tr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Offer подписан otherPriv, но from_pubkey = senderPubkey
	offer, _ := CreateSignedOffer(testSDP, otherPriv)
	offerContent, _ := proto.Marshal(offer.Proto())

	msg := &pb.ClientMessage{
		Type:    pb.ClientMessage_TYPE_WEBRTC_OFFER,
		Content: offerContent,
	}
	payload, _ := proto.Marshal(msg)

	mock.inCh <- &pb.Envelope{
		FromPubkey: senderPubkey.Bytes(),
		Payload:    payload,
	}

	// Закрываем канал и ждём завершения — гарантирует обработку сообщения
	mock.Close()
	_ = tr.Close()

	if called.Load() {
		t.Error("callback should not be called for invalid signature")
	}
}

func TestTransport_NoPubkey(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	offer, _ := CreateSignedOffer(testSDP, priv)

	ctx := context.Background()
	err := tr.SendOffer(ctx, protocol.Pubkey{}, offer)
	if err != ErrNoPubkey {
		t.Errorf("expected ErrNoPubkey, got: %v", err)
	}
}

func TestPubkey(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)

	pk, err := protocol.PubkeyFromEd25519(pub)
	if err != nil {
		t.Fatalf("protocol.PubkeyFromEd25519: %v", err)
	}

	if pk.IsZero() {
		t.Error("pubkey should not be zero")
	}

	if !bytes.Equal(pk.Bytes(), pub) {
		t.Error("bytes mismatch")
	}

	if !bytes.Equal(pk.Ed25519(), pub) {
		t.Error("ed25519 mismatch")
	}

	_, err = protocol.PubkeyFromBytes([]byte{1, 2, 3})
	if err == nil {
		t.Error("expected error for invalid size")
	}
}

func TestTransport_DoubleClose(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := tr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// First close
	if err := tr.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}

	// Second close should not panic
	if err := tr.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestTransport_UniqueMsgIds(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	toPub, _, _ := ed25519.GenerateKey(rand.Reader)
	toPubkey, _ := protocol.PubkeyFromEd25519(toPub)

	ctx := context.Background()

	// Быстро отправляем несколько offer
	for range 10 {
		offer, _ := CreateSignedOffer(testSDP, priv)
		if err := tr.SendOffer(ctx, toPubkey, offer); err != nil {
			t.Fatalf("SendOffer: %v", err)
		}
	}

	sent := mock.SentMessages()
	if len(sent) != 10 {
		t.Fatalf("expected 10 messages, got %d", len(sent))
	}

	// Проверяем уникальность MsgId
	seen := make(map[uint64]bool)
	for _, env := range sent {
		var msg pb.ClientMessage
		if err := proto.Unmarshal(env.Payload, &msg); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if seen[msg.MsgId] {
			t.Errorf("duplicate MsgId: %d", msg.MsgId)
		}
		seen[msg.MsgId] = true
	}
}

func TestTransport_UniqueNonces(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	toPub, _, _ := ed25519.GenerateKey(rand.Reader)
	toPubkey, _ := protocol.PubkeyFromEd25519(toPub)

	ctx := context.Background()

	// Быстро отправляем несколько offer
	for range 10 {
		offer, _ := CreateSignedOffer(testSDP, priv)
		if err := tr.SendOffer(ctx, toPubkey, offer); err != nil {
			t.Fatalf("SendOffer: %v", err)
		}
	}

	sent := mock.SentMessages()
	if len(sent) != 10 {
		t.Fatalf("expected 10 messages, got %d", len(sent))
	}

	// Проверяем уникальность Nonce
	seen := make(map[uint64]bool)
	for _, env := range sent {
		if seen[env.Nonce] {
			t.Errorf("duplicate Nonce: %d", env.Nonce)
		}
		seen[env.Nonce] = true
	}
}

func TestTransport_ConcurrentSend(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	toPub, _, _ := ed25519.GenerateKey(rand.Reader)
	toPubkey, _ := protocol.PubkeyFromEd25519(toPub)

	ctx := context.Background()

	const goroutines = 10
	const messagesPerGoroutine = 10

	var wg sync.WaitGroup
	wg.Add(goroutines)

	for range goroutines {
		go func() {
			defer wg.Done()
			for range messagesPerGoroutine {
				offer, _ := CreateSignedOffer(testSDP, priv)
				if err := tr.SendOffer(ctx, toPubkey, offer); err != nil {
					t.Errorf("SendOffer: %v", err)
				}
			}
		}()
	}

	wg.Wait()

	sent := mock.SentMessages()
	expected := goroutines * messagesPerGoroutine
	if len(sent) != expected {
		t.Fatalf("expected %d messages, got %d", expected, len(sent))
	}

	// Проверяем уникальность MsgId и Nonce
	seenMsgId := make(map[uint64]bool)
	seenNonce := make(map[uint64]bool)
	for _, env := range sent {
		var msg pb.ClientMessage
		if err := proto.Unmarshal(env.Payload, &msg); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if seenMsgId[msg.MsgId] {
			t.Errorf("duplicate MsgId: %d", msg.MsgId)
		}
		seenMsgId[msg.MsgId] = true

		if seenNonce[env.Nonce] {
			t.Errorf("duplicate Nonce: %d", env.Nonce)
		}
		seenNonce[env.Nonce] = true
	}
}

func TestTransport_DoubleStart(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// First start
	if err := tr.Start(ctx); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	defer func() { _ = tr.Close() }()

	// Second start should fail
	err := tr.Start(ctx)
	if err == nil {
		t.Error("expected error on double start")
	}
}

func TestTransport_ContextCancel(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	ctx, cancel := context.WithCancel(context.Background())

	if err := tr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Cancel context
	cancel()

	// Close should not hang - use channel with timeout
	done := make(chan struct{})
	go func() {
		_ = tr.Close()
		close(done)
	}()

	select {
	case <-done:
		// OK
	case <-time.After(time.Second):
		t.Fatal("Close should not hang after context cancel")
	}
}

func TestTransport_OnCandidate(t *testing.T) {
	mock := newMockTransport()
	senderPub, _, _ := ed25519.GenerateKey(rand.Reader)
	_, receiverPriv, _ := ed25519.GenerateKey(rand.Reader)

	senderPubkey, _ := protocol.PubkeyFromEd25519(senderPub)

	tr := NewTransport(mock, receiverPriv)

	var received atomic.Value
	var wg sync.WaitGroup
	wg.Add(1)

	tr.OnCandidate(func(from protocol.Pubkey, candidate *ICECandidate) {
		received.Store(struct {
			from      protocol.Pubkey
			candidate *ICECandidate
		}{from, candidate})
		wg.Done()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := tr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = tr.Close() }()

	candidate := &pb.ICECandidate{
		Candidate:     "candidate:1 1 UDP 2130706431 192.168.1.1 54321 typ host",
		SdpMid:        "0",
		SdpMlineIndex: 0,
	}
	candidateContent, _ := proto.Marshal(candidate)

	msg := &pb.ClientMessage{
		Type:    pb.ClientMessage_TYPE_WEBRTC_CANDIDATE,
		Content: candidateContent,
	}
	payload, _ := proto.Marshal(msg)

	mock.inCh <- &pb.Envelope{
		FromPubkey: senderPubkey.Bytes(),
		Payload:    payload,
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for OnCandidate callback")
	}

	r := received.Load().(struct {
		from      protocol.Pubkey
		candidate *ICECandidate
	})

	if r.from != senderPubkey {
		t.Error("from pubkey mismatch")
	}

	if r.candidate.Candidate != candidate.Candidate {
		t.Error("candidate mismatch")
	}
}

func TestTransport_NoCallbackRegistered(t *testing.T) {
	mock := newMockTransport()
	senderPub, senderPriv, _ := ed25519.GenerateKey(rand.Reader)
	_, receiverPriv, _ := ed25519.GenerateKey(rand.Reader)

	senderPubkey, _ := protocol.PubkeyFromEd25519(senderPub)

	tr := NewTransport(mock, receiverPriv)

	// Не регистрируем callbacks

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := tr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Отправляем offer — должен обработаться без паники
	offer, _ := CreateSignedOffer(testSDP, senderPriv)
	offerContent, _ := proto.Marshal(offer.Proto())

	msg := &pb.ClientMessage{
		Type:    pb.ClientMessage_TYPE_WEBRTC_OFFER,
		Content: offerContent,
	}
	payload, _ := proto.Marshal(msg)

	mock.inCh <- &pb.Envelope{
		FromPubkey: senderPubkey.Bytes(),
		Payload:    payload,
	}

	// Закрываем канал и ждём завершения — гарантирует обработку сообщения
	mock.Close()
	_ = tr.Close()

	// Если не упали — тест пройден
}

func TestTransport_InvalidEnvelope(t *testing.T) {
	mock := newMockTransport()
	_, receiverPriv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, receiverPriv)

	var called atomic.Bool
	tr.OnOffer(func(_ protocol.Pubkey, _ *SignedOffer) {
		called.Store(true)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := tr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Nil envelope
	mock.inCh <- nil

	// Empty payload
	mock.inCh <- &pb.Envelope{FromPubkey: make([]byte, 32)}

	// Invalid from_pubkey size
	mock.inCh <- &pb.Envelope{
		FromPubkey: []byte{1, 2, 3},
		Payload:    []byte("invalid"),
	}

	// Invalid payload
	mock.inCh <- &pb.Envelope{
		FromPubkey: make([]byte, 32),
		Payload:    []byte("invalid protobuf"),
	}

	// Закрываем канал и ждём завершения — гарантирует обработку всех сообщений
	mock.Close()
	_ = tr.Close()

	if called.Load() {
		t.Error("callback should not be called for invalid envelopes")
	}
}

func TestTransport_ChannelClosed(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	ctx := context.Background()

	if err := tr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Close mock's channel
	mock.Close()

	// Close should not hang - readLoop exits when channel closes
	done := make(chan struct{})
	go func() {
		_ = tr.Close()
		close(done)
	}()

	select {
	case <-done:
		// OK
	case <-time.After(time.Second):
		t.Fatal("Close should not hang after channel closed")
	}
}

func TestTransport_SendNilOffer(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	toPub, _, _ := ed25519.GenerateKey(rand.Reader)
	toPubkey, _ := protocol.PubkeyFromEd25519(toPub)

	ctx := context.Background()

	err := tr.SendOffer(ctx, toPubkey, nil)
	if err == nil {
		t.Error("expected error for nil offer")
	}

	err = tr.SendOffer(ctx, toPubkey, &SignedOffer{})
	if err == nil {
		t.Error("expected error for empty SignedOffer")
	}
}

func TestTransport_SendNilAnswer(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	toPub, _, _ := ed25519.GenerateKey(rand.Reader)
	toPubkey, _ := protocol.PubkeyFromEd25519(toPub)

	ctx := context.Background()

	err := tr.SendAnswer(ctx, toPubkey, nil)
	if err == nil {
		t.Error("expected error for nil answer")
	}

	err = tr.SendAnswer(ctx, toPubkey, &SignedAnswer{})
	if err == nil {
		t.Error("expected error for empty SignedAnswer")
	}
}

func TestTransport_SendNilCandidate(t *testing.T) {
	mock := newMockTransport()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	tr := NewTransport(mock, priv)

	toPub, _, _ := ed25519.GenerateKey(rand.Reader)
	toPubkey, _ := protocol.PubkeyFromEd25519(toPub)

	ctx := context.Background()

	err := tr.SendCandidate(ctx, toPubkey, nil)
	if err == nil {
		t.Error("expected error for nil candidate")
	}

	err = tr.SendCandidate(ctx, toPubkey, &ICECandidate{})
	if err == nil {
		t.Error("expected error for empty ICECandidate")
	}
}

