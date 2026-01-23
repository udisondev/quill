//go:build goexperiment.synctest

package signaling

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"google.golang.org/protobuf/proto"
)

func TestTransport_RateLimitResetAfterWindow_Synctest(t *testing.T) {
	synctest.Run(func() {
		mock := newMockTransport()
		senderPub, _, _ := ed25519.GenerateKey(rand.Reader)
		_, receiverPriv, _ := ed25519.GenerateKey(rand.Reader)

		senderPubkey, _ := PubkeyFromEd25519(senderPub)

		tr := NewTransport(mock, receiverPriv)

		var callCount atomic.Int32

		tr.OnCandidate(func(_ Pubkey, _ *ICECandidate) {
			callCount.Add(1)
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		if err := tr.Start(ctx); err != nil {
			t.Fatalf("Start: %v", err)
		}
		defer func() { _ = tr.Close() }()

		candidate := &pb.ICECandidate{
			Candidate: "candidate:1 1 UDP 2130706431 192.168.1.1 54321 typ host",
		}
		candidateContent, _ := proto.Marshal(candidate)

		// Отправляем точно по лимиту
		for i := range CandidateRateLimit {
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

		synctest.Wait()

		countAfterFirst := callCount.Load()
		if countAfterFirst != int32(CandidateRateLimit) {
			t.Errorf("expected %d calls after first batch, got %d", CandidateRateLimit, countAfterFirst)
		}

		// Ждём сброса окна (1 секунда) — в synctest мгновенно
		time.Sleep(1100 * time.Millisecond)
		synctest.Wait()

		// Отправляем ещё один — должен пройти после сброса окна
		msg := &pb.ClientMessage{
			Type:    pb.ClientMessage_TYPE_WEBRTC_CANDIDATE,
			MsgId:   uint64(CandidateRateLimit + 100),
			Content: candidateContent,
		}
		payload, _ := proto.Marshal(msg)

		mock.inCh <- &pb.Envelope{
			FromPubkey: senderPubkey.Bytes(),
			Payload:    payload,
		}

		synctest.Wait()

		countAfterReset := callCount.Load()
		if countAfterReset != int32(CandidateRateLimit)+1 {
			t.Errorf("expected %d calls after reset, got %d", CandidateRateLimit+1, countAfterReset)
		}
	})
}
