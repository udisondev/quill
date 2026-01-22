package core

import (
	"bytes"
	"errors"
	"net"
	"testing"
)

func TestNodeMeta_EncodeDecodeRoundTrip(t *testing.T) {
	tests := []struct {
		name        string
		pubkey      [32]byte
		ip          net.IP
		port        uint16
		connections uint32
		msgPerSec   float64
		bytesPerSec uint32
		cpuPercent  uint8
	}{
		{
			name:        "IPv4 with load",
			pubkey:      [32]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32},
			ip:          net.ParseIP("192.168.1.100"),
			port:        8443,
			connections: 150,
			msgPerSec:   1234.56,
			bytesPerSec: 1024000,
			cpuPercent:  45,
		},
		{
			name:        "IPv6",
			pubkey:      [32]byte{0xff, 0xfe, 0xfd, 0xfc},
			ip:          net.ParseIP("2001:db8::1"),
			port:        9000,
			connections: 0,
			msgPerSec:   0,
			bytesPerSec: 0,
			cpuPercent:  0,
		},
		{
			name:        "localhost IPv4",
			pubkey:      [32]byte{},
			ip:          net.ParseIP("127.0.0.1"),
			port:        443,
			connections: 1,
			msgPerSec:   0.01,
			bytesPerSec: 100,
			cpuPercent:  100,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := NewNodeMeta(tt.pubkey, tt.ip, tt.port)
			meta.SetLoad(NodeLoad{
				Connections: tt.connections,
				MsgPerSec:   tt.msgPerSec,
				BytesPerSec: tt.bytesPerSec,
				CPUPercent:  tt.cpuPercent,
			})

			// Encode
			encoded := meta.Encode()

			if len(encoded) != NodeMetaSize {
				t.Errorf("Encode() len = %d, want %d", len(encoded), NodeMetaSize)
			}

			// Decode
			decoded, err := DecodeNodeMeta(encoded)
			if err != nil {
				t.Fatalf("DecodeNodeMeta() error = %v", err)
			}

			// Verify fields
			if decoded.Version != NodeMetaVersion {
				t.Errorf("Version = %d, want %d", decoded.Version, NodeMetaVersion)
			}

			if !bytes.Equal(decoded.Pubkey[:], tt.pubkey[:]) {
				t.Error("Pubkey mismatch")
			}

			if decoded.Port != tt.port {
				t.Errorf("Port = %d, want %d", decoded.Port, tt.port)
			}

			if decoded.Connections != tt.connections {
				t.Errorf("Connections = %d, want %d", decoded.Connections, tt.connections)
			}

			// MsgPerSec stored as uint32 * 100, so precision is limited
			expectedMsgPerSec := uint32(tt.msgPerSec * 100)
			if decoded.MsgPerSec != expectedMsgPerSec {
				t.Errorf("MsgPerSec = %d, want %d", decoded.MsgPerSec, expectedMsgPerSec)
			}

			if decoded.BytesPerSec != tt.bytesPerSec {
				t.Errorf("BytesPerSec = %d, want %d", decoded.BytesPerSec, tt.bytesPerSec)
			}

			if decoded.CPUPercent != tt.cpuPercent {
				t.Errorf("CPUPercent = %d, want %d", decoded.CPUPercent, tt.cpuPercent)
			}
		})
	}
}

func TestNodeMeta_Address(t *testing.T) {
	tests := []struct {
		name     string
		ip       net.IP
		port     uint16
		expected string
	}{
		{
			name:     "IPv4",
			ip:       net.ParseIP("192.168.1.1"),
			port:     8080,
			expected: "192.168.1.1:8080",
		},
		{
			name:     "IPv6",
			ip:       net.ParseIP("::1"),
			port:     443,
			expected: "[::1]:443",
		},
		{
			name:     "IPv6 full",
			ip:       net.ParseIP("2001:db8::1"),
			port:     9000,
			expected: "[2001:db8::1]:9000",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := NewNodeMeta([32]byte{}, tt.ip, tt.port)
			encoded := meta.Encode()

			decoded, err := DecodeNodeMeta(encoded)
			if err != nil {
				t.Fatalf("DecodeNodeMeta() error = %v", err)
			}

			addr := decoded.Address()
			if addr != tt.expected {
				t.Errorf("Address() = %q, want %q", addr, tt.expected)
			}
		})
	}
}

func TestNodeMeta_GetIP(t *testing.T) {
	tests := []struct {
		name string
		ip   net.IP
	}{
		{"IPv4", net.ParseIP("10.0.0.1")},
		{"IPv6", net.ParseIP("fe80::1")},
		{"IPv4 loopback", net.ParseIP("127.0.0.1")},
		{"IPv6 loopback", net.ParseIP("::1")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := NewNodeMeta([32]byte{}, tt.ip, 8080)
			encoded := meta.Encode()

			decoded, err := DecodeNodeMeta(encoded)
			if err != nil {
				t.Fatalf("DecodeNodeMeta() error = %v", err)
			}

			gotIP := decoded.GetIP()

			// Compare IPs
			if !tt.ip.Equal(gotIP) {
				t.Errorf("GetIP() = %v, want %v", gotIP, tt.ip)
			}
		})
	}
}

func TestNodeMeta_Load(t *testing.T) {
	meta := NewNodeMeta([32]byte{}, net.ParseIP("127.0.0.1"), 8080)
	meta.SetLoad(NodeLoad{
		Connections: 100,
		MsgPerSec:   50.5,
		BytesPerSec: 2048,
		CPUPercent:  75,
	})

	load := meta.Load()

	if load.Connections != 100 {
		t.Errorf("Load().Connections = %d, want 100", load.Connections)
	}

	// MsgPerSec is stored as uint32*100, so precision is 0.01
	if load.MsgPerSec < 50.49 || load.MsgPerSec > 50.51 {
		t.Errorf("Load().MsgPerSec = %f, want ~50.5", load.MsgPerSec)
	}

	if load.BytesPerSec != 2048 {
		t.Errorf("Load().BytesPerSec = %d, want 2048", load.BytesPerSec)
	}

	if load.CPUPercent != 75 {
		t.Errorf("Load().CPUPercent = %d, want 75", load.CPUPercent)
	}
}

func TestDecodeNodeMeta_Errors(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		wantErr error
	}{
		{
			name:    "too short",
			data:    make([]byte, 10),
			wantErr: ErrNodeMetaTooShort,
		},
		{
			name:    "empty",
			data:    nil,
			wantErr: ErrNodeMetaTooShort,
		},
		{
			name: "invalid version",
			data: func() []byte {
				d := make([]byte, NodeMetaSize)
				d[0] = 0xFF // wrong version
				d[35] = 4   // valid IP version
				return d
			}(),
			wantErr: ErrNodeMetaInvalidVersion,
		},
		{
			name: "invalid IP version",
			data: func() []byte {
				d := make([]byte, NodeMetaSize)
				d[0] = NodeMetaVersion
				d[35] = 5 // invalid IP version (not 4 or 6)
				return d
			}(),
			wantErr: ErrNodeMetaInvalidIP,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecodeNodeMeta(tt.data)
			if err == nil {
				t.Fatal("DecodeNodeMeta() expected error, got nil")
			}

			// Check that error wraps expected sentinel error
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Errorf("error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestNodeMeta_Size(t *testing.T) {
	// Verify the constant matches actual encoded size
	meta := NewNodeMeta([32]byte{}, net.ParseIP("127.0.0.1"), 8080)
	encoded := meta.Encode()

	if len(encoded) != NodeMetaSize {
		t.Errorf("Encoded size = %d, want constant NodeMetaSize = %d", len(encoded), NodeMetaSize)
	}

	if NodeMetaSize != 65 {
		t.Errorf("NodeMetaSize = %d, want 65 (as per ADR-0004)", NodeMetaSize)
	}
}

func TestNodeMeta_GetPubkey(t *testing.T) {
	pubkey := [32]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	meta := NewNodeMeta(pubkey, net.ParseIP("127.0.0.1"), 8080)

	got := meta.GetPubkey()
	if !bytes.Equal(got, pubkey[:]) {
		t.Error("GetPubkey() mismatch")
	}
}
