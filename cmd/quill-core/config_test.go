package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestLoadConfig_YAMLOnly(t *testing.T) {
	yamlContent := `
server:
  host: "0.0.0.0"
  port: 8080
  quic:
    max_idle_timeout: 60s
    max_incoming_streams: 2000
cluster:
  node_name: "test-node"
  bind_addr: "0.0.0.0"
  bind_port: 7946
  advertise_addr: "127.0.0.1"
  advertise_port: 7947
  seeds:
    - "seed1:7946"
    - "seed2:7946"
tls:
  cert_file: "cert.pem"
  key_file: "key.pem"
  ca_file: "ca.pem"
auth:
  challenge_ttl: 20s
  timestamp_window: 3s
log:
  level: "debug"
  format: "json"
`
	tmpfile, err := os.CreateTemp("", "config-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(tmpfile.Name()) }()

	if _, err := tmpfile.Write([]byte(yamlContent)); err != nil {
		t.Fatal(err)
	}
	if err := tmpfile.Close(); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(tmpfile.Name())
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	// Server
	if cfg.Server.Host != "0.0.0.0" {
		t.Errorf("server.host = %q, want %q", cfg.Server.Host, "0.0.0.0")
	}
	if cfg.Server.Port != 8080 {
		t.Errorf("server.port = %d, want %d", cfg.Server.Port, 8080)
	}
	if cfg.Server.QUIC.MaxIdleTimeout != 60*time.Second {
		t.Errorf("server.quic.max_idle_timeout = %v, want %v", cfg.Server.QUIC.MaxIdleTimeout, 60*time.Second)
	}
	if cfg.Server.QUIC.MaxIncomingStreams != 2000 {
		t.Errorf("server.quic.max_incoming_streams = %d, want %d", cfg.Server.QUIC.MaxIncomingStreams, 2000)
	}

	// Cluster
	if cfg.Cluster.NodeName != "test-node" {
		t.Errorf("cluster.node_name = %q, want %q", cfg.Cluster.NodeName, "test-node")
	}
	if cfg.Cluster.BindAddr != "0.0.0.0" {
		t.Errorf("cluster.bind_addr = %q, want %q", cfg.Cluster.BindAddr, "0.0.0.0")
	}
	if cfg.Cluster.BindPort != 7946 {
		t.Errorf("cluster.bind_port = %d, want %d", cfg.Cluster.BindPort, 7946)
	}
	if cfg.Cluster.AdvertiseAddr != "127.0.0.1" {
		t.Errorf("cluster.advertise_addr = %q, want %q", cfg.Cluster.AdvertiseAddr, "127.0.0.1")
	}
	if cfg.Cluster.AdvertisePort != 7947 {
		t.Errorf("cluster.advertise_port = %d, want %d", cfg.Cluster.AdvertisePort, 7947)
	}
	if len(cfg.Cluster.Seeds) != 2 {
		t.Errorf("len(cluster.seeds) = %d, want %d", len(cfg.Cluster.Seeds), 2)
	}

	// TLS
	if cfg.TLS.CertFile != "cert.pem" {
		t.Errorf("tls.cert_file = %q, want %q", cfg.TLS.CertFile, "cert.pem")
	}
	if cfg.TLS.KeyFile != "key.pem" {
		t.Errorf("tls.key_file = %q, want %q", cfg.TLS.KeyFile, "key.pem")
	}
	if cfg.TLS.CAFile != "ca.pem" {
		t.Errorf("tls.ca_file = %q, want %q", cfg.TLS.CAFile, "ca.pem")
	}

	// Auth
	if cfg.Auth.ChallengeTTL != 20*time.Second {
		t.Errorf("auth.challenge_ttl = %v, want %v", cfg.Auth.ChallengeTTL, 20*time.Second)
	}
	if cfg.Auth.TimestampWindow != 3*time.Second {
		t.Errorf("auth.timestamp_window = %v, want %v", cfg.Auth.TimestampWindow, 3*time.Second)
	}

	// Log
	if cfg.Log.Level != "debug" {
		t.Errorf("log.level = %q, want %q", cfg.Log.Level, "debug")
	}
	if cfg.Log.Format != "json" {
		t.Errorf("log.format = %q, want %q", cfg.Log.Format, "json")
	}
}

func TestLoadConfig_EnvOverride(t *testing.T) {
	yamlContent := `
server:
  host: "0.0.0.0"
  port: 8080
cluster:
  bind_addr: "0.0.0.0"
  bind_port: 7946
tls:
  cert_file: "cert.pem"
  key_file: "key.pem"
  ca_file: "ca.pem"
`
	tmpfile, err := os.CreateTemp("", "config-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(tmpfile.Name()) }()

	if _, err := tmpfile.Write([]byte(yamlContent)); err != nil {
		t.Fatal(err)
	}
	if err := tmpfile.Close(); err != nil {
		t.Fatal(err)
	}

	// Устанавливаем env переменные
	if err := os.Setenv("SERVER_HOST", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := os.Setenv("SERVER_PORT", "9090"); err != nil {
		t.Fatal(err)
	}
	if err := os.Setenv("CLUSTER_BIND_PORT", "8946"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Unsetenv("SERVER_HOST")
		_ = os.Unsetenv("SERVER_PORT")
		_ = os.Unsetenv("CLUSTER_BIND_PORT")
	}()

	cfg, err := LoadConfig(tmpfile.Name())
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	// Проверяем что env переопределил YAML
	if cfg.Server.Host != "127.0.0.1" {
		t.Errorf("server.host = %q, want %q (env override)", cfg.Server.Host, "127.0.0.1")
	}
	if cfg.Server.Port != 9090 {
		t.Errorf("server.port = %d, want %d (env override)", cfg.Server.Port, 9090)
	}
	if cfg.Cluster.BindPort != 8946 {
		t.Errorf("cluster.bind_port = %d, want %d (env override)", cfg.Cluster.BindPort, 8946)
	}

	// Проверяем что не переопределённые значения остались из YAML
	if cfg.Cluster.BindAddr != "0.0.0.0" {
		t.Errorf("cluster.bind_addr = %q, want %q (from YAML)", cfg.Cluster.BindAddr, "0.0.0.0")
	}
}

func TestLoadConfig_EnvDoesNotOverrideYAMLWithZeroValues(t *testing.T) {
	yamlContent := `
server:
  host: "0.0.0.0"
  port: 8080
cluster:
  bind_addr: "0.0.0.0"
  bind_port: 7946
tls:
  cert_file: "cert.pem"
  key_file: "key.pem"
  ca_file: "ca.pem"
`
	tmpfile, err := os.CreateTemp("", "config-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(tmpfile.Name()) }()

	if _, err := tmpfile.Write([]byte(yamlContent)); err != nil {
		t.Fatal(err)
	}
	if err := tmpfile.Close(); err != nil {
		t.Fatal(err)
	}

	// Устанавливаем только SERVER_HOST в env, не трогаем SERVER_PORT
	if err := os.Setenv("SERVER_HOST", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Unsetenv("SERVER_HOST") }()

	// Очищаем все другие env переменные
	envVars := []string{
		"SERVER_PORT",
		"QUIC_MAX_IDLE_TIMEOUT",
		"QUIC_MAX_INCOMING_STREAMS",
		"CLUSTER_NODE_NAME",
		"CLUSTER_BIND_ADDR",
		"CLUSTER_BIND_PORT",
		"CLUSTER_ADVERTISE_ADDR",
		"CLUSTER_ADVERTISE_PORT",
		"CLUSTER_SEEDS",
		"CLUSTER_ENCRYPTION_KEY",
		"TLS_CERT_FILE",
		"TLS_KEY_FILE",
		"TLS_CA_FILE",
		"AUTH_CHALLENGE_TTL",
		"AUTH_TIMESTAMP_WINDOW",
		"LOG_LEVEL",
		"LOG_FORMAT",
	}
	for _, envVar := range envVars {
		_ = os.Unsetenv(envVar)
	}

	cfg, err := LoadConfig(tmpfile.Name())
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	// Проверяем что SERVER_PORT НЕ перезаписан zero value из env
	if cfg.Server.Port != 8080 {
		t.Errorf("server.port was overwritten by zero value: got %d, want 8080", cfg.Server.Port)
	}

	// Проверяем что SERVER_HOST применён из env
	if cfg.Server.Host != "127.0.0.1" {
		t.Errorf("server.host not overridden: got %s, want 127.0.0.1", cfg.Server.Host)
	}

	// Проверяем что другие значения остались из YAML
	if cfg.Cluster.BindAddr != "0.0.0.0" {
		t.Errorf("cluster.bind_addr was overwritten: got %s, want 0.0.0.0", cfg.Cluster.BindAddr)
	}
	if cfg.Cluster.BindPort != 7946 {
		t.Errorf("cluster.bind_port was overwritten: got %d, want 7946", cfg.Cluster.BindPort)
	}
}

func TestApplyDefaults(t *testing.T) {
	cfg := &Config{}

	cfg.ApplyDefaults()

	// Server QUIC
	if cfg.Server.QUIC.MaxIdleTimeout != 30*time.Second {
		t.Errorf("default max_idle_timeout = %v, want %v", cfg.Server.QUIC.MaxIdleTimeout, 30*time.Second)
	}
	if cfg.Server.QUIC.MaxIncomingStreams != 1000 {
		t.Errorf("default max_incoming_streams = %d, want %d", cfg.Server.QUIC.MaxIncomingStreams, 1000)
	}

	// Auth
	if cfg.Auth.ChallengeTTL != 30*time.Second {
		t.Errorf("default challenge_ttl = %v, want %v", cfg.Auth.ChallengeTTL, 30*time.Second)
	}
	if cfg.Auth.AuthTimeout != 35*time.Second {
		t.Errorf("default auth_timeout = %v, want %v", cfg.Auth.AuthTimeout, 35*time.Second)
	}
	if cfg.Auth.TimestampWindow != 5*time.Second {
		t.Errorf("default timestamp_window = %v, want %v", cfg.Auth.TimestampWindow, 5*time.Second)
	}

	// Cluster
	if cfg.Cluster.LeaveTimeout != 10*time.Second {
		t.Errorf("default leave_timeout = %v, want %v", cfg.Cluster.LeaveTimeout, 10*time.Second)
	}

	// Log
	if cfg.Log.Level != "info" {
		t.Errorf("default log.level = %q, want %q", cfg.Log.Level, "info")
	}
	if cfg.Log.Format != "text" {
		t.Errorf("default log.format = %q, want %q", cfg.Log.Format, "text")
	}

	// Cluster advertise
	cfg.Cluster.BindAddr = "192.168.1.1"
	cfg.Cluster.BindPort = 7946
	cfg.ApplyDefaults()
	if cfg.Cluster.AdvertiseAddr != "192.168.1.1" {
		t.Errorf("default advertise_addr = %q, want %q", cfg.Cluster.AdvertiseAddr, "192.168.1.1")
	}
	if cfg.Cluster.AdvertisePort != 7946 {
		t.Errorf("default advertise_port = %d, want %d", cfg.Cluster.AdvertisePort, 7946)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantErr bool
		errMsg  string
	}{
		{
			name: "valid config",
			cfg: Config{
				Server: ServerConfig{
					Host: "0.0.0.0",
					Port: 8080,
				},
				Cluster: ClusterConfig{
					BindAddr: "0.0.0.0",
					BindPort: 7946,
				},
				TLS: TLSConfig{
					CertFile: "cert.pem",
					KeyFile:  "key.pem",
					CAFile:   "ca.pem",
				},
				Log: LogConfig{
					Level:  "info",
					Format: "text",
				},
			},
			wantErr: false,
		},
		{
			name: "missing server host",
			cfg: Config{
				Server: ServerConfig{
					Port: 8080,
				},
				Cluster: ClusterConfig{
					BindAddr: "0.0.0.0",
					BindPort: 7946,
				},
				TLS: TLSConfig{
					CertFile: "cert.pem",
					KeyFile:  "key.pem",
					CAFile:   "ca.pem",
				},
			},
			wantErr: true,
			errMsg:  "server.host is required",
		},
		{
			name: "invalid server port - zero",
			cfg: Config{
				Server: ServerConfig{
					Host: "0.0.0.0",
					Port: 0,
				},
				Cluster: ClusterConfig{
					BindAddr: "0.0.0.0",
					BindPort: 7946,
				},
				TLS: TLSConfig{
					CertFile: "cert.pem",
					KeyFile:  "key.pem",
					CAFile:   "ca.pem",
				},
			},
			wantErr: true,
			errMsg:  "invalid server.port",
		},
		{
			name: "invalid server port - too large",
			cfg: Config{
				Server: ServerConfig{
					Host: "0.0.0.0",
					Port: 70000,
				},
				Cluster: ClusterConfig{
					BindAddr: "0.0.0.0",
					BindPort: 7946,
				},
				TLS: TLSConfig{
					CertFile: "cert.pem",
					KeyFile:  "key.pem",
					CAFile:   "ca.pem",
				},
			},
			wantErr: true,
			errMsg:  "invalid server.port",
		},
		{
			name: "missing cluster bind_addr",
			cfg: Config{
				Server: ServerConfig{
					Host: "0.0.0.0",
					Port: 8080,
				},
				Cluster: ClusterConfig{
					BindPort: 7946,
				},
				TLS: TLSConfig{
					CertFile: "cert.pem",
					KeyFile:  "key.pem",
					CAFile:   "ca.pem",
				},
			},
			wantErr: true,
			errMsg:  "cluster.bind_addr is required",
		},
		{
			name: "invalid cluster bind_port",
			cfg: Config{
				Server: ServerConfig{
					Host: "0.0.0.0",
					Port: 8080,
				},
				Cluster: ClusterConfig{
					BindAddr: "0.0.0.0",
					BindPort: -1,
				},
				TLS: TLSConfig{
					CertFile: "cert.pem",
					KeyFile:  "key.pem",
					CAFile:   "ca.pem",
				},
			},
			wantErr: true,
			errMsg:  "invalid cluster.bind_port",
		},
		{
			name: "missing tls cert_file",
			cfg: Config{
				Server: ServerConfig{
					Host: "0.0.0.0",
					Port: 8080,
				},
				Cluster: ClusterConfig{
					BindAddr: "0.0.0.0",
					BindPort: 7946,
				},
				TLS: TLSConfig{
					KeyFile: "key.pem",
					CAFile:  "ca.pem",
				},
			},
			wantErr: true,
			errMsg:  "tls.cert_file is required",
		},
		{
			name: "missing tls key_file",
			cfg: Config{
				Server: ServerConfig{
					Host: "0.0.0.0",
					Port: 8080,
				},
				Cluster: ClusterConfig{
					BindAddr: "0.0.0.0",
					BindPort: 7946,
				},
				TLS: TLSConfig{
					CertFile: "cert.pem",
					CAFile:   "ca.pem",
				},
			},
			wantErr: true,
			errMsg:  "tls.key_file is required",
		},
		{
			name: "missing tls ca_file",
			cfg: Config{
				Server: ServerConfig{
					Host: "0.0.0.0",
					Port: 8080,
				},
				Cluster: ClusterConfig{
					BindAddr: "0.0.0.0",
					BindPort: 7946,
				},
				TLS: TLSConfig{
					CertFile: "cert.pem",
					KeyFile:  "key.pem",
				},
			},
			wantErr: true,
			errMsg:  "tls.ca_file is required",
		},
		{
			name: "invalid log level",
			cfg: Config{
				Server: ServerConfig{
					Host: "0.0.0.0",
					Port: 8080,
				},
				Cluster: ClusterConfig{
					BindAddr: "0.0.0.0",
					BindPort: 7946,
				},
				TLS: TLSConfig{
					CertFile: "cert.pem",
					KeyFile:  "key.pem",
					CAFile:   "ca.pem",
				},
				Log: LogConfig{
					Level: "invalid",
				},
			},
			wantErr: true,
			errMsg:  "invalid log.level",
		},
		{
			name: "invalid log format",
			cfg: Config{
				Server: ServerConfig{
					Host: "0.0.0.0",
					Port: 8080,
				},
				Cluster: ClusterConfig{
					BindAddr: "0.0.0.0",
					BindPort: 7946,
				},
				TLS: TLSConfig{
					CertFile: "cert.pem",
					KeyFile:  "key.pem",
					CAFile:   "ca.pem",
				},
				Log: LogConfig{
					Format: "invalid",
				},
			},
			wantErr: true,
			errMsg:  "invalid log.format",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !contains(err.Error(), tt.errMsg) {
					t.Errorf("Validate() error = %v, want error containing %q", err, tt.errMsg)
				}
			}
		})
	}
}

func contains(s, substr string) bool {
	return strings.Contains(s, substr)
}
