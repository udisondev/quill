package signaling

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/quill-im/quill/pkg/protocol"
)

// testSDP содержит валидный SDP с DTLS fingerprint.
const testSDP = `v=0
o=- 1234567890 2 IN IP4 127.0.0.1
s=-
t=0 0
a=group:BUNDLE 0
a=extmap-allow-mixed
a=msid-semantic: WMS
m=application 9 UDP/DTLS/SCTP webrtc-datachannel
c=IN IP4 0.0.0.0
a=ice-ufrag:abcd
a=ice-pwd:abcdefghijklmnopqrstuvwx
a=ice-options:trickle
a=fingerprint:sha-256 AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89
a=setup:actpass
a=mid:0
a=sctp-port:5000
a=max-message-size:262144
`

// expectedFingerprint ожидаемый fingerprint из testSDP.
var expectedFingerprint = mustDecodeHex("ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789")

func mustDecodeHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func TestExtractFingerprint(t *testing.T) {
	tests := []struct {
		name        string
		sdp         string
		wantFP      []byte
		wantErr     bool
		errContains string
	}{
		{
			name:   "valid SDP",
			sdp:    testSDP,
			wantFP: expectedFingerprint,
		},
		{
			name:        "no fingerprint",
			sdp:         "v=0\no=- 123 2 IN IP4 127.0.0.1\n",
			wantErr:     true,
			errContains: "fingerprint not found",
		},
		{
			name:        "non-hex chars filtered by regex",
			sdp:         "a=fingerprint:sha-256 GG:HH:II:JJ:KK:LL:MM:NN:OO:PP:QQ:RR:SS:TT:UU:VV:WW:XX:YY:ZZ:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55\n",
			wantErr:     true,
			errContains: "fingerprint not found",
		},
		{
			name:        "wrong size",
			sdp:         "a=fingerprint:sha-256 AB:CD:EF\n",
			wantErr:     true,
			errContains: "got 3 bytes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fp, err := ExtractFingerprint(tt.sdp)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if tt.errContains != "" && !strings.Contains(err.Error(), tt.errContains) {
					t.Errorf("error %q should contain %q", err.Error(), tt.errContains)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !bytes.Equal(fp, tt.wantFP) {
				t.Errorf("fingerprint mismatch:\ngot:  %x\nwant: %x", fp, tt.wantFP)
			}
		})
	}
}

func TestSignAndVerifyFingerprint(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	pubkey, err := protocol.PubkeyFromEd25519(pub)
	if err != nil {
		t.Fatal(err)
	}

	sig, err := SignFingerprint(expectedFingerprint, priv)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	if len(sig) != SignatureSize {
		t.Errorf("signature size: got %d, want %d", len(sig), SignatureSize)
	}

	if err := VerifyFingerprint(expectedFingerprint, sig, pubkey); err != nil {
		t.Errorf("verify: %v", err)
	}

	// Неправильный pubkey
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	otherPubkey, _ := protocol.PubkeyFromEd25519(otherPub)
	if err := VerifyFingerprint(expectedFingerprint, sig, otherPubkey); err == nil {
		t.Error("expected verification to fail with wrong pubkey")
	}

	// Изменённый fingerprint
	modifiedFP := make([]byte, len(expectedFingerprint))
	copy(modifiedFP, expectedFingerprint)
	modifiedFP[0] ^= 0xff
	if err := VerifyFingerprint(modifiedFP, sig, pubkey); err == nil {
		t.Error("expected verification to fail with modified fingerprint")
	}
}

func TestCreateSignedOffer(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	offer, err := CreateSignedOffer(testSDP, priv)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if offer.SDP() != testSDP {
		t.Error("SDP mismatch")
	}

	if !bytes.Equal(offer.Fingerprint(), expectedFingerprint) {
		t.Error("fingerprint mismatch")
	}

	if len(offer.Sig()) != SignatureSize {
		t.Errorf("signature size: got %d, want %d", len(offer.Sig()), SignatureSize)
	}
}

func TestCreateSignedAnswer(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	answer, err := CreateSignedAnswer(testSDP, priv)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if answer.SDP() != testSDP {
		t.Error("SDP mismatch")
	}

	if !bytes.Equal(answer.Fingerprint(), expectedFingerprint) {
		t.Error("fingerprint mismatch")
	}

	if len(answer.Sig()) != SignatureSize {
		t.Errorf("signature size: got %d, want %d", len(answer.Sig()), SignatureSize)
	}
}

func TestValidateSignedOffer(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	pubkey, _ := protocol.PubkeyFromEd25519(pub)

	offer, _ := CreateSignedOffer(testSDP, priv)

	if err := ValidateSignedOffer(offer, pubkey); err != nil {
		t.Errorf("validate valid offer: %v", err)
	}

	// Неправильный pubkey
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	otherPubkey, _ := protocol.PubkeyFromEd25519(otherPub)
	if err := ValidateSignedOffer(offer, otherPubkey); err == nil {
		t.Error("expected validation to fail with wrong pubkey")
	}

	// nil offer
	if err := ValidateSignedOffer(nil, pubkey); err == nil {
		t.Error("expected validation to fail with nil offer")
	}
}

func TestValidateSignedAnswer(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	pubkey, _ := protocol.PubkeyFromEd25519(pub)

	answer, _ := CreateSignedAnswer(testSDP, priv)

	if err := ValidateSignedAnswer(answer, pubkey); err != nil {
		t.Errorf("validate valid answer: %v", err)
	}

	// Неправильный pubkey
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	otherPubkey, _ := protocol.PubkeyFromEd25519(otherPub)
	if err := ValidateSignedAnswer(answer, otherPubkey); err == nil {
		t.Error("expected validation to fail with wrong pubkey")
	}
}

func TestSDPTooLarge(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)

	largeSDP := string(make([]byte, MaxSDPSize+1))

	_, err := CreateSignedOffer(largeSDP, priv)
	if err != ErrSDPTooLarge {
		t.Errorf("expected ErrSDPTooLarge, got: %v", err)
	}

	_, err = CreateSignedAnswer(largeSDP, priv)
	if err != ErrSDPTooLarge {
		t.Errorf("expected ErrSDPTooLarge, got: %v", err)
	}
}
