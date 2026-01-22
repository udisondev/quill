package core

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	v1 "github.com/quill-im/quill/pkg/proto/core/v1"
)

func TestSignConnEvent_Success(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	clientPubkey := make([]byte, ed25519.PublicKeySize)
	if _, err := rand.Read(clientPubkey); err != nil {
		t.Fatalf("generate client pubkey: %v", err)
	}

	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
		Pubkey:    clientPubkey,
		NodeId:    "node-1",
		Timestamp: time.Now().Unix(),
	}

	if err := SignConnEvent(event, priv); err != nil {
		t.Fatalf("SignConnEvent: %v", err)
	}

	if len(event.Signature) != ed25519.SignatureSize {
		t.Errorf("signature size: got %d, want %d", len(event.Signature), ed25519.SignatureSize)
	}

	// Verify the signature
	if !VerifyConnEvent(event, pub) {
		t.Error("VerifyConnEvent returned false for valid signature")
	}
}

func TestSignConnEvent_InvalidPrivateKey(t *testing.T) {
	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
		Pubkey:    make([]byte, ed25519.PublicKeySize),
		NodeId:    "node-1",
		Timestamp: time.Now().Unix(),
	}

	// Invalid private key size
	invalidKey := make([]byte, 10)
	if err := SignConnEvent(event, invalidKey); err == nil {
		t.Error("SignConnEvent should fail with invalid private key")
	}
}

func TestSignConnEvent_InvalidPubkey(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
		Pubkey:    make([]byte, 10), // Invalid size
		NodeId:    "node-1",
		Timestamp: time.Now().Unix(),
	}

	if err := SignConnEvent(event, priv); err == nil {
		t.Error("SignConnEvent should fail with invalid pubkey size")
	}
}

func TestSignConnEvent_EmptyNodeID(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
		Pubkey:    make([]byte, ed25519.PublicKeySize),
		NodeId:    "", // Empty
		Timestamp: time.Now().Unix(),
	}

	if err := SignConnEvent(event, priv); err == nil {
		t.Error("SignConnEvent should fail with empty node_id")
	}
}

func TestSignConnEvent_UnspecifiedType(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_UNSPECIFIED,
		Pubkey:    make([]byte, ed25519.PublicKeySize),
		NodeId:    "node-1",
		Timestamp: time.Now().Unix(),
	}

	if err := SignConnEvent(event, priv); err == nil {
		t.Error("SignConnEvent should fail with unspecified event type")
	}
}

func TestVerifyConnEvent_ValidSignature(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)

	clientPubkey := make([]byte, ed25519.PublicKeySize)
	if _, err := rand.Read(clientPubkey); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}

	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_DISCONNECT,
		Pubkey:    clientPubkey,
		NodeId:    "node-test-123",
		Timestamp: time.Now().Unix(),
	}

	if err := SignConnEvent(event, priv); err != nil {
		t.Fatalf("SignConnEvent: %v", err)
	}

	if !VerifyConnEvent(event, pub) {
		t.Error("VerifyConnEvent returned false for valid signature")
	}
}

func TestVerifyConnEvent_InvalidSignature(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)

	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
		Pubkey:    make([]byte, ed25519.PublicKeySize),
		NodeId:    "node-1",
		Timestamp: time.Now().Unix(),
		Signature: make([]byte, ed25519.SignatureSize), // Zero signature
	}

	if VerifyConnEvent(event, pub) {
		t.Error("VerifyConnEvent should return false for invalid signature")
	}
}

func TestVerifyConnEvent_WrongPublicKey(t *testing.T) {
	_, priv1, _ := ed25519.GenerateKey(rand.Reader)
	pub2, _, _ := ed25519.GenerateKey(rand.Reader)

	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
		Pubkey:    make([]byte, ed25519.PublicKeySize),
		NodeId:    "node-1",
		Timestamp: time.Now().Unix(),
	}

	if err := SignConnEvent(event, priv1); err != nil {
		t.Fatalf("SignConnEvent: %v", err)
	}

	// Verify with different public key
	if VerifyConnEvent(event, pub2) {
		t.Error("VerifyConnEvent should return false for wrong public key")
	}
}

func TestVerifyConnEvent_TamperedData(t *testing.T) {
	tests := []struct {
		name   string
		tamper func(*v1.ConnEvent)
	}{
		{
			name: "tampered type",
			tamper: func(e *v1.ConnEvent) {
				e.Type = v1.ConnEventType_CONN_EVENT_TYPE_DISCONNECT
			},
		},
		{
			name: "tampered pubkey",
			tamper: func(e *v1.ConnEvent) {
				e.Pubkey[0] ^= 0xFF
			},
		},
		{
			name: "tampered node_id",
			tamper: func(e *v1.ConnEvent) {
				e.NodeId = "node-2"
			},
		},
		{
			name: "tampered timestamp",
			tamper: func(e *v1.ConnEvent) {
				e.Timestamp++
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pub, priv, _ := ed25519.GenerateKey(rand.Reader)

			event := &v1.ConnEvent{
				Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
				Pubkey:    make([]byte, ed25519.PublicKeySize),
				NodeId:    "node-1",
				Timestamp: time.Now().Unix(),
			}
			if _, err := rand.Read(event.Pubkey); err != nil {
				t.Fatalf("rand.Read: %v", err)
			}

			if err := SignConnEvent(event, priv); err != nil {
				t.Fatalf("SignConnEvent: %v", err)
			}

			// Tamper with the event
			tt.tamper(event)

			if VerifyConnEvent(event, pub) {
				t.Error("VerifyConnEvent should return false for tampered data")
			}
		})
	}
}

func TestVerifyConnEvent_InvalidInputs(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)

	tests := []struct {
		name  string
		event *v1.ConnEvent
	}{
		{
			name: "invalid signature size",
			event: &v1.ConnEvent{
				Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
				Pubkey:    make([]byte, ed25519.PublicKeySize),
				NodeId:    "node-1",
				Timestamp: time.Now().Unix(),
				Signature: make([]byte, 10),
			},
		},
		{
			name: "invalid pubkey size",
			event: &v1.ConnEvent{
				Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
				Pubkey:    make([]byte, 10),
				NodeId:    "node-1",
				Timestamp: time.Now().Unix(),
				Signature: make([]byte, ed25519.SignatureSize),
			},
		},
		{
			name: "empty node_id",
			event: &v1.ConnEvent{
				Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
				Pubkey:    make([]byte, ed25519.PublicKeySize),
				NodeId:    "",
				Timestamp: time.Now().Unix(),
				Signature: make([]byte, ed25519.SignatureSize),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if VerifyConnEvent(tt.event, pub) {
				t.Error("VerifyConnEvent should return false for invalid input")
			}
		})
	}

	// Test invalid public key size
	t.Run("invalid public key size", func(t *testing.T) {
		event := &v1.ConnEvent{
			Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
			Pubkey:    make([]byte, ed25519.PublicKeySize),
			NodeId:    "node-1",
			Timestamp: time.Now().Unix(),
			Signature: make([]byte, ed25519.SignatureSize),
		}

		invalidPub := make([]byte, 10)
		if VerifyConnEvent(event, invalidPub) {
			t.Error("VerifyConnEvent should return false for invalid public key")
		}
	})
}

func TestValidateConnEventTimestamp_InWindow(t *testing.T) {
	tests := []struct {
		name      string
		offset    time.Duration
		window    time.Duration
		wantValid bool
	}{
		{"current time", 0, 30 * time.Second, true},
		{"5 sec ago", -5 * time.Second, 30 * time.Second, true},
		{"5 sec future", 5 * time.Second, 30 * time.Second, true},
		{"29 sec ago", -29 * time.Second, 30 * time.Second, true},
		{"29 sec future", 29 * time.Second, 30 * time.Second, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			timestamp := time.Now().Add(tt.offset).Unix()
			got := ValidateConnEventTimestamp(timestamp, tt.window)
			if got != tt.wantValid {
				t.Errorf("ValidateConnEventTimestamp(%d, %v) = %v, want %v",
					timestamp, tt.window, got, tt.wantValid)
			}
		})
	}
}

func TestValidateConnEventTimestamp_OutOfWindow(t *testing.T) {
	tests := []struct {
		name   string
		offset time.Duration
		window time.Duration
	}{
		{"31 sec ago", -31 * time.Second, 30 * time.Second},
		{"31 sec future", 31 * time.Second, 30 * time.Second},
		{"1 hour ago", -1 * time.Hour, 30 * time.Second},
		{"1 hour future", 1 * time.Hour, 30 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			timestamp := time.Now().Add(tt.offset).Unix()
			if ValidateConnEventTimestamp(timestamp, tt.window) {
				t.Errorf("ValidateConnEventTimestamp(%d, %v) = true, want false",
					timestamp, tt.window)
			}
		})
	}
}

func TestValidateConnEvent_Success(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)

	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
		Pubkey:    make([]byte, ed25519.PublicKeySize),
		NodeId:    "node-1",
		Timestamp: time.Now().Unix(),
	}
	if _, err := rand.Read(event.Pubkey); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}

	if err := SignConnEvent(event, priv); err != nil {
		t.Fatalf("SignConnEvent: %v", err)
	}

	if err := ValidateConnEvent(event, pub, ConnEventTimestampWindow); err != nil {
		t.Errorf("ValidateConnEvent: %v", err)
	}
}

func TestValidateConnEvent_InvalidSignature(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)

	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
		Pubkey:    make([]byte, ed25519.PublicKeySize),
		NodeId:    "node-1",
		Timestamp: time.Now().Unix(),
		Signature: make([]byte, ed25519.SignatureSize),
	}

	err := ValidateConnEvent(event, pub, ConnEventTimestampWindow)
	if err == nil {
		t.Error("ValidateConnEvent should fail with invalid signature")
	}
}

func TestValidateConnEvent_ExpiredTimestamp(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)

	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
		Pubkey:    make([]byte, ed25519.PublicKeySize),
		NodeId:    "node-1",
		Timestamp: time.Now().Add(-1 * time.Hour).Unix(), // Expired
	}
	if _, err := rand.Read(event.Pubkey); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}

	if err := SignConnEvent(event, priv); err != nil {
		t.Fatalf("SignConnEvent: %v", err)
	}

	err := ValidateConnEvent(event, pub, ConnEventTimestampWindow)
	if err == nil {
		t.Error("ValidateConnEvent should fail with expired timestamp")
	}
}

func TestNewConnEvent(t *testing.T) {
	pubkey := make([]byte, ed25519.PublicKeySize)
	if _, err := rand.Read(pubkey); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}

	event := NewConnEvent(v1.ConnEventType_CONN_EVENT_TYPE_CONNECT, pubkey, "node-1")

	if event.Type != v1.ConnEventType_CONN_EVENT_TYPE_CONNECT {
		t.Errorf("Type: got %v, want CONNECT", event.Type)
	}
	if string(event.Pubkey) != string(pubkey) {
		t.Error("Pubkey mismatch")
	}
	if event.NodeId != "node-1" {
		t.Errorf("NodeId: got %s, want node-1", event.NodeId)
	}
	if event.Timestamp == 0 {
		t.Error("Timestamp should be set")
	}
	if event.Signature != nil {
		t.Error("Signature should be nil (not signed yet)")
	}
}

func TestBuildSignatureData(t *testing.T) {
	pubkey := make([]byte, ed25519.PublicKeySize)
	for i := range pubkey {
		pubkey[i] = byte(i)
	}

	event := &v1.ConnEvent{
		Type:      v1.ConnEventType_CONN_EVENT_TYPE_CONNECT,
		Pubkey:    pubkey,
		NodeId:    "abc",
		Timestamp: 0x0102030405060708,
	}

	data := buildSignatureData(event)

	// Expected: 1 byte type + 32 bytes pubkey + 3 bytes "abc" + 8 bytes timestamp = 44 bytes
	if len(data) != 44 {
		t.Errorf("data length: got %d, want 44", len(data))
	}

	// Check type
	if data[0] != byte(v1.ConnEventType_CONN_EVENT_TYPE_CONNECT) {
		t.Errorf("type byte: got %d, want %d", data[0], v1.ConnEventType_CONN_EVENT_TYPE_CONNECT)
	}

	// Check pubkey
	for i := range 32 {
		if data[1+i] != byte(i) {
			t.Errorf("pubkey[%d]: got %d, want %d", i, data[1+i], i)
		}
	}

	// Check node_id
	if string(data[33:36]) != "abc" {
		t.Errorf("node_id: got %s, want abc", string(data[33:36]))
	}

	// Check timestamp (big-endian)
	expectedTS := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}
	for i := range 8 {
		if data[36+i] != expectedTS[i] {
			t.Errorf("timestamp[%d]: got %02x, want %02x", i, data[36+i], expectedTS[i])
		}
	}
}
