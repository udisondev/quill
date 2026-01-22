package core

import "crypto/tls"

// TLSProvider предоставляет TLS конфигурации для node-to-node соединений.
// Используется для dependency injection и тестирования.
type TLSProvider interface {
	// ServerTLSConfig возвращает конфигурацию для приёма входящих соединений.
	// Настраивает mutual TLS с RequireAndVerifyClientCert.
	ServerTLSConfig() (*tls.Config, error)

	// ClientTLSConfig возвращает конфигурацию для исходящих соединений.
	// Настраивает mutual TLS с верификацией сервера.
	ClientTLSConfig() (*tls.Config, error)

	// NodeID возвращает идентификатор ноды, извлечённый из CN сертификата.
	NodeID() string

	// Reload перезагружает сертификаты с диска.
	// Используется для ротации сертификатов без перезапуска.
	Reload() error
}
