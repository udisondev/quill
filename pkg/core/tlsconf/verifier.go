package tlsconf

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
)

var (
	// ErrEmptyCommonName возвращается когда CN сертификата пустой.
	ErrEmptyCommonName = errors.New("certificate has empty Common Name")

	// ErrNoPeerCertificates возвращается когда peer не предоставил сертификат.
	ErrNoPeerCertificates = errors.New("no peer certificates")

	// ErrInvalidPEM возвращается при ошибке парсинга PEM.
	ErrInvalidPEM = errors.New("invalid PEM data")
)

// LoadCAPool загружает CA сертификаты из файла и возвращает пул.
func LoadCAPool(caFile string) (*x509.CertPool, error) {
	caPEM, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("read CA file: %w", err)
	}

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("%w: failed to parse CA certificates", ErrInvalidPEM)
	}

	return pool, nil
}

// ExtractNodeIDFromCert извлекает node-id из CN сертификата.
func ExtractNodeIDFromCert(cert *tls.Certificate) (string, error) {
	if cert == nil || len(cert.Certificate) == 0 {
		return "", ErrNoPeerCertificates
	}

	x509Cert, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return "", fmt.Errorf("parse certificate: %w", err)
	}

	cn := x509Cert.Subject.CommonName
	if cn == "" {
		return "", ErrEmptyCommonName
	}

	return cn, nil
}

// ExtractPeerNodeID извлекает node-id из TLS соединения peer'а.
// Возвращает CN первого сертификата из цепочки.
func ExtractPeerNodeID(state tls.ConnectionState) (string, error) {
	if len(state.PeerCertificates) == 0 {
		return "", ErrNoPeerCertificates
	}

	cn := state.PeerCertificates[0].Subject.CommonName
	if cn == "" {
		return "", ErrEmptyCommonName
	}

	return cn, nil
}

// VerifyPeerCertificate возвращает функцию верификации для tls.Config.
// Проверяет что сертификат подписан доверенным CA и имеет непустой CN.
func VerifyPeerCertificate(caPool *x509.CertPool) func([][]byte, [][]*x509.Certificate) error {
	return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) == 0 {
			return ErrNoPeerCertificates
		}

		// Парсим первый сертификат
		cert, err := x509.ParseCertificate(rawCerts[0])
		if err != nil {
			return fmt.Errorf("parse peer certificate: %w", err)
		}

		// Проверяем CN
		if cert.Subject.CommonName == "" {
			return ErrEmptyCommonName
		}

		// Верифицируем цепочку сертификатов
		opts := x509.VerifyOptions{
			Roots:         caPool,
			Intermediates: x509.NewCertPool(),
			KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		}

		// Добавляем промежуточные сертификаты
		for _, rawCert := range rawCerts[1:] {
			intermediateCert, err := x509.ParseCertificate(rawCert)
			if err != nil {
				return fmt.Errorf("parse intermediate certificate: %w", err)
			}
			opts.Intermediates.AddCert(intermediateCert)
		}

		if _, err := cert.Verify(opts); err != nil {
			return fmt.Errorf("verify certificate chain: %w", err)
		}

		return nil
	}
}
