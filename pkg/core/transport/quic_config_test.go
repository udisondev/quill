package transport

import (
	"testing"
	"time"
)

func TestDefaultQuicConfig(t *testing.T) {
	cfg := DefaultQuicConfig()

	tests := []struct {
		name string
		got  any
		want any
	}{
		{"MaxIncomingStreams", cfg.MaxIncomingStreams, 256},
		{"MaxIncomingUniStreams", cfg.MaxIncomingUniStreams, 256},
		{"InitialStreamReceiveWindow", cfg.InitialStreamReceiveWindow, uint64(1 << 20)},
		{"MaxStreamReceiveWindow", cfg.MaxStreamReceiveWindow, uint64(6 << 20)},
		{"InitialConnectionReceiveWindow", cfg.InitialConnectionReceiveWindow, uint64(2 << 20)},
		{"MaxConnectionReceiveWindow", cfg.MaxConnectionReceiveWindow, uint64(15 << 20)},
		{"MaxIdleTimeout", cfg.MaxIdleTimeout, 5 * time.Minute},
		{"HandshakeIdleTimeout", cfg.HandshakeIdleTimeout, 10 * time.Second},
		{"KeepAlivePeriod", cfg.KeepAlivePeriod, 30 * time.Second},
		{"Allow0RTT", cfg.Allow0RTT, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("%s = %v, want %v", tt.name, tt.got, tt.want)
			}
		})
	}
}

func TestNewQuicConfig(t *testing.T) {
	tests := []struct {
		name  string
		opts  []QuicConfigOption
		check func(*QuicConfig) bool
	}{
		{
			name: "default values",
			opts: nil,
			check: func(c *QuicConfig) bool {
				return c.MaxIncomingStreams == 256 && c.Allow0RTT
			},
		},
		{
			name: "WithMaxIncomingStreams",
			opts: []QuicConfigOption{WithMaxIncomingStreams(512)},
			check: func(c *QuicConfig) bool {
				return c.MaxIncomingStreams == 512
			},
		},
		{
			name: "WithMaxIncomingUniStreams",
			opts: []QuicConfigOption{WithMaxIncomingUniStreams(128)},
			check: func(c *QuicConfig) bool {
				return c.MaxIncomingUniStreams == 128
			},
		},
		{
			name: "With0RTT disabled",
			opts: []QuicConfigOption{With0RTT(false)},
			check: func(c *QuicConfig) bool {
				return !c.Allow0RTT
			},
		},
		{
			name: "WithMaxIdleTimeout",
			opts: []QuicConfigOption{WithMaxIdleTimeout(10 * time.Minute)},
			check: func(c *QuicConfig) bool {
				return c.MaxIdleTimeout == 10*time.Minute
			},
		},
		{
			name: "WithHandshakeIdleTimeout",
			opts: []QuicConfigOption{WithHandshakeIdleTimeout(20 * time.Second)},
			check: func(c *QuicConfig) bool {
				return c.HandshakeIdleTimeout == 20*time.Second
			},
		},
		{
			name: "WithKeepAlivePeriod",
			opts: []QuicConfigOption{WithKeepAlivePeriod(1 * time.Minute)},
			check: func(c *QuicConfig) bool {
				return c.KeepAlivePeriod == 1*time.Minute
			},
		},
		{
			name: "WithStreamReceiveWindow",
			opts: []QuicConfigOption{WithStreamReceiveWindow(2<<20, 10<<20)},
			check: func(c *QuicConfig) bool {
				return c.InitialStreamReceiveWindow == 2<<20 &&
					c.MaxStreamReceiveWindow == 10<<20
			},
		},
		{
			name: "WithConnectionReceiveWindow",
			opts: []QuicConfigOption{WithConnectionReceiveWindow(4<<20, 20<<20)},
			check: func(c *QuicConfig) bool {
				return c.InitialConnectionReceiveWindow == 4<<20 &&
					c.MaxConnectionReceiveWindow == 20<<20
			},
		},
		{
			name: "multiple options",
			opts: []QuicConfigOption{
				WithMaxIncomingStreams(100),
				With0RTT(false),
				WithMaxIdleTimeout(3 * time.Minute),
			},
			check: func(c *QuicConfig) bool {
				return c.MaxIncomingStreams == 100 &&
					!c.Allow0RTT &&
					c.MaxIdleTimeout == 3*time.Minute
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := NewQuicConfig(tt.opts...)
			if !tt.check(&cfg) {
				t.Errorf("option did not apply correctly: %+v", cfg)
			}
		})
	}
}

func TestQuicConfig_ToQuicGoConfig(t *testing.T) {
	cfg := DefaultQuicConfig()
	qcfg := cfg.ToQuicGoConfig()

	if qcfg == nil {
		t.Fatal("ToQuicGoConfig() returned nil")
	}

	tests := []struct {
		name string
		got  any
		want any
	}{
		{"MaxIncomingStreams", qcfg.MaxIncomingStreams, int64(cfg.MaxIncomingStreams)},
		{"MaxIncomingUniStreams", qcfg.MaxIncomingUniStreams, int64(cfg.MaxIncomingUniStreams)},
		{"InitialStreamReceiveWindow", qcfg.InitialStreamReceiveWindow, cfg.InitialStreamReceiveWindow},
		{"MaxStreamReceiveWindow", qcfg.MaxStreamReceiveWindow, cfg.MaxStreamReceiveWindow},
		{"InitialConnectionReceiveWindow", qcfg.InitialConnectionReceiveWindow, cfg.InitialConnectionReceiveWindow},
		{"MaxConnectionReceiveWindow", qcfg.MaxConnectionReceiveWindow, cfg.MaxConnectionReceiveWindow},
		{"MaxIdleTimeout", qcfg.MaxIdleTimeout, cfg.MaxIdleTimeout},
		{"HandshakeIdleTimeout", qcfg.HandshakeIdleTimeout, cfg.HandshakeIdleTimeout},
		{"KeepAlivePeriod", qcfg.KeepAlivePeriod, cfg.KeepAlivePeriod},
		{"Allow0RTT", qcfg.Allow0RTT, cfg.Allow0RTT},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("%s = %v, want %v", tt.name, tt.got, tt.want)
			}
		})
	}
}

func TestQuicConfig_ToQuicGoConfig_CustomValues(t *testing.T) {
	cfg := NewQuicConfig(
		WithMaxIncomingStreams(100),
		With0RTT(false),
		WithMaxIdleTimeout(2*time.Minute),
	)

	qcfg := cfg.ToQuicGoConfig()

	if qcfg.MaxIncomingStreams != 100 {
		t.Errorf("MaxIncomingStreams = %d, want 100", qcfg.MaxIncomingStreams)
	}

	if qcfg.Allow0RTT {
		t.Error("Allow0RTT should be false")
	}

	if qcfg.MaxIdleTimeout != 2*time.Minute {
		t.Errorf("MaxIdleTimeout = %v, want %v", qcfg.MaxIdleTimeout, 2*time.Minute)
	}
}
