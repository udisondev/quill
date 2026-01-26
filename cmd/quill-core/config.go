package main

import (
	"fmt"
	"os"
	"time"

	"dario.cat/mergo"
	"github.com/caarlos0/env/v11"
	"gopkg.in/yaml.v3"
)

// Defaults для конфигурации
const (
	// Server QUIC
	defaultMaxIdleTimeout     = 30 * time.Second
	defaultMaxIncomingStreams = 1000

	// Auth
	defaultChallengeTTL    = 30 * time.Second
	defaultAuthTimeout     = 35 * time.Second // Больше ChallengeTTL для учёта network latency
	defaultTimestampWindow = 5 * time.Second

	// Cluster
	defaultLeaveTimeout = 10 * time.Second

	// Log
	defaultLogLevel  = "info"
	defaultLogFormat = "text"

	// Port validation
	minPort = 1
	maxPort = 65535
)

// Config содержит конфигурацию quill-core.
type Config struct {
	Server  ServerConfig  `yaml:"server"`
	Cluster ClusterConfig `yaml:"cluster"`
	TLS     TLSConfig     `yaml:"tls"`
	Auth    AuthConfig    `yaml:"auth"`
	Log     LogConfig     `yaml:"log"`
}

// ServerConfig содержит настройки QUIC сервера.
type ServerConfig struct {
	// Host для bind QUIC listener (для клиентских соединений).
	Host string `yaml:"host" env:"SERVER_HOST"`

	// Port для QUIC listener.
	Port int `yaml:"port" env:"SERVER_PORT"`

	// QUIC содержит настройки QUIC транспорта.
	QUIC QUICConfig `yaml:"quic"`
}

// QUICConfig содержит настройки QUIC транспорта.
type QUICConfig struct {
	// MaxIdleTimeout — максимальное время простоя соединения.
	MaxIdleTimeout time.Duration `yaml:"max_idle_timeout" env:"QUIC_MAX_IDLE_TIMEOUT"`

	// MaxIncomingStreams — максимальное количество входящих стримов.
	MaxIncomingStreams int64 `yaml:"max_incoming_streams" env:"QUIC_MAX_INCOMING_STREAMS"`
}

// ClusterConfig содержит настройки memberlist кластера.
type ClusterConfig struct {
	// NodeName — уникальный идентификатор ноды (node-id).
	// Если не задан, используется NodeID из CN сертификата.
	NodeName string `yaml:"node_name" env:"CLUSTER_NODE_NAME"`

	// BindAddr — адрес для bind gossip протокола.
	BindAddr string `yaml:"bind_addr" env:"CLUSTER_BIND_ADDR"`

	// BindPort — порт для gossip (UDP и TCP).
	BindPort int `yaml:"bind_port" env:"CLUSTER_BIND_PORT"`

	// AdvertiseAddr — адрес для анонса другим нодам (может отличаться от BindAddr).
	// Если пустой, используется BindAddr.
	AdvertiseAddr string `yaml:"advertise_addr" env:"CLUSTER_ADVERTISE_ADDR"`

	// AdvertisePort — порт для анонса. Если 0, используется BindPort.
	AdvertisePort int `yaml:"advertise_port" env:"CLUSTER_ADVERTISE_PORT"`

	// Seeds — список seed нод для join (формат: "host:port").
	Seeds []string `yaml:"seeds" env:"CLUSTER_SEEDS" envSeparator:","`

	// EncryptionKey — hex ключ шифрования gossip (32 байта = 64 hex символа).
	// Опционально, если не задан — gossip без шифрования.
	EncryptionKey string `yaml:"encryption_key" env:"CLUSTER_ENCRYPTION_KEY"`

	// LeaveTimeout — таймаут для graceful leave из кластера при shutdown.
	LeaveTimeout time.Duration `yaml:"leave_timeout" env:"CLUSTER_LEAVE_TIMEOUT"`
}

// TLSConfig содержит пути к сертификатам для node-to-node mTLS.
type TLSConfig struct {
	// CertFile — путь к сертификату ноды.
	CertFile string `yaml:"cert_file" env:"TLS_CERT_FILE"`

	// KeyFile — путь к приватному ключу ноды.
	KeyFile string `yaml:"key_file" env:"TLS_KEY_FILE"`

	// CAFile — путь к Cluster CA.
	CAFile string `yaml:"ca_file" env:"TLS_CA_FILE"`
}

// AuthConfig содержит настройки аутентификации.
type AuthConfig struct {
	// ChallengeTTL — время жизни challenge в хранилище.
	ChallengeTTL time.Duration `yaml:"challenge_ttl" env:"AUTH_CHALLENGE_TTL"`

	// AuthTimeout — таймаут для процесса аутентификации (включает network latency).
	// Должен быть больше ChallengeTTL для учёта задержек сети.
	AuthTimeout time.Duration `yaml:"auth_timeout" env:"AUTH_AUTH_TIMEOUT"`

	// TimestampWindow — допустимое окно для timestamp challenge.
	TimestampWindow time.Duration `yaml:"timestamp_window" env:"AUTH_TIMESTAMP_WINDOW"`

	// CleanupInterval — интервал очистки устаревших challenge_id.
	CleanupInterval time.Duration `yaml:"cleanup_interval" env:"AUTH_CLEANUP_INTERVAL"`
}

// LogConfig содержит настройки логирования.
type LogConfig struct {
	// Level — уровень логирования (debug, info, warn, error).
	Level string `yaml:"level" env:"LOG_LEVEL"`

	// Format — формат вывода (json, text).
	Format string `yaml:"format" env:"LOG_FORMAT"`
}

// LoadConfig загружает конфигурацию из YAML файла.
// Применяет override через environment переменные (env переопределяет YAML).
func LoadConfig(path string) (*Config, error) {
	// 1. Загружаем из YAML
	yamlCfg, err := loadYAML(path)
	if err != nil {
		return nil, fmt.Errorf("load YAML: %w", err)
	}

	// 2. Загружаем из environment
	envCfg := &Config{}
	if err := env.Parse(envCfg); err != nil {
		return nil, fmt.Errorf("parse env: %w", err)
	}

	// 3. Мержим: envCfg мержится в yamlCfg с переопределением непустых полей
	if err := mergo.Merge(yamlCfg, envCfg, mergo.WithOverride); err != nil {
		return nil, fmt.Errorf("merge configs: %w", err)
	}

	// 4. Применяем defaults
	yamlCfg.ApplyDefaults()

	// 5. Валидируем
	if err := yamlCfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}

	return yamlCfg, nil
}

// loadYAML загружает конфигурацию из YAML файла.
func loadYAML(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read file: %w", err)
	}

	cfg := &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("unmarshal YAML: %w", err)
	}

	return cfg, nil
}

// validatePort проверяет что порт находится в допустимом диапазоне.
func validatePort(port int, fieldName string) error {
	if port < minPort || port > maxPort {
		return fmt.Errorf("invalid %s: %d (expected: %d-%d)",
			fieldName, port, minPort, maxPort)
	}
	return nil
}

// Validate проверяет корректность конфигурации.
func (c *Config) Validate() error {
	// Server
	if c.Server.Host == "" {
		return fmt.Errorf("server.host is required")
	}
	if err := validatePort(c.Server.Port, "server.port"); err != nil {
		return err
	}

	// Cluster
	if c.Cluster.BindAddr == "" {
		return fmt.Errorf("cluster.bind_addr is required")
	}
	if err := validatePort(c.Cluster.BindPort, "cluster.bind_port"); err != nil {
		return err
	}

	// TLS
	if c.TLS.CertFile == "" {
		return fmt.Errorf("tls.cert_file is required")
	}
	if c.TLS.KeyFile == "" {
		return fmt.Errorf("tls.key_file is required")
	}
	if c.TLS.CAFile == "" {
		return fmt.Errorf("tls.ca_file is required")
	}

	// Auth timeouts
	if c.Auth.AuthTimeout > 0 && c.Auth.ChallengeTTL > 0 {
		if c.Auth.AuthTimeout <= c.Auth.ChallengeTTL {
			return fmt.Errorf("auth.auth_timeout (%v) must be greater than auth.challenge_ttl (%v)",
				c.Auth.AuthTimeout, c.Auth.ChallengeTTL)
		}
	}

	// Log level
	if c.Log.Level != "" {
		switch c.Log.Level {
		case "debug", "info", "warn", "error":
			// valid
		default:
			return fmt.Errorf("invalid log.level: %q (expected: debug, info, warn, error)", c.Log.Level)
		}
	}

	// Log format
	if c.Log.Format != "" {
		switch c.Log.Format {
		case "json", "text":
			// valid
		default:
			return fmt.Errorf("invalid log.format: %q (expected: json, text)", c.Log.Format)
		}
	}

	return nil
}

// ApplyDefaults устанавливает значения по умолчанию для опциональных полей.
func (c *Config) ApplyDefaults() {
	// Server QUIC
	if c.Server.QUIC.MaxIdleTimeout == 0 {
		c.Server.QUIC.MaxIdleTimeout = defaultMaxIdleTimeout
	}
	if c.Server.QUIC.MaxIncomingStreams == 0 {
		c.Server.QUIC.MaxIncomingStreams = defaultMaxIncomingStreams
	}

	// Cluster advertise
	if c.Cluster.AdvertiseAddr == "" {
		c.Cluster.AdvertiseAddr = c.Cluster.BindAddr
	}
	if c.Cluster.AdvertisePort == 0 {
		c.Cluster.AdvertisePort = c.Cluster.BindPort
	}

	// Auth
	if c.Auth.ChallengeTTL == 0 {
		c.Auth.ChallengeTTL = defaultChallengeTTL
	}
	if c.Auth.AuthTimeout == 0 {
		c.Auth.AuthTimeout = defaultAuthTimeout
	}
	if c.Auth.TimestampWindow == 0 {
		c.Auth.TimestampWindow = defaultTimestampWindow
	}

	// Cluster
	if c.Cluster.LeaveTimeout == 0 {
		c.Cluster.LeaveTimeout = defaultLeaveTimeout
	}

	// Log
	if c.Log.Level == "" {
		c.Log.Level = defaultLogLevel
	}
	if c.Log.Format == "" {
		c.Log.Format = defaultLogFormat
	}
}
