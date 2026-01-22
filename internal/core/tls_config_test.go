package core

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// testCerts содержит пути к тестовым сертификатам.
type testCerts struct {
	CertFile string
	KeyFile  string
	CAFile   string
}

// generateTestCerts создаёт тестовые сертификаты в указанной директории.
// Возвращает пути к созданным файлам.
func generateTestCerts(t *testing.T, dir, nodeID string) testCerts {
	t.Helper()

	// Генерируем CA ключ
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}

	// Создаём CA сертификат
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Cluster CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
	}

	caCertDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA certificate: %v", err)
	}

	// Сохраняем CA сертификат
	caFile := filepath.Join(dir, "ca.crt")
	if err := writePEMFile(caFile, "CERTIFICATE", caCertDER); err != nil {
		t.Fatalf("write CA cert: %v", err)
	}

	// Генерируем ключ ноды
	nodeKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate node key: %v", err)
	}

	// Создаём сертификат ноды
	nodeTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: nodeID},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}

	caCert, err := x509.ParseCertificate(caCertDER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}

	nodeCertDER, err := x509.CreateCertificate(rand.Reader, nodeTemplate, caCert, &nodeKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create node certificate: %v", err)
	}

	// Сохраняем сертификат ноды
	certFile := filepath.Join(dir, "node.crt")
	if err := writePEMFile(certFile, "CERTIFICATE", nodeCertDER); err != nil {
		t.Fatalf("write node cert: %v", err)
	}

	// Сохраняем ключ ноды
	keyFile := filepath.Join(dir, "node.key")
	nodeKeyDER, err := x509.MarshalECPrivateKey(nodeKey)
	if err != nil {
		t.Fatalf("marshal node key: %v", err)
	}
	if err := writePEMFile(keyFile, "EC PRIVATE KEY", nodeKeyDER); err != nil {
		t.Fatalf("write node key: %v", err)
	}

	return testCerts{
		CertFile: certFile,
		KeyFile:  keyFile,
		CAFile:   caFile,
	}
}

func writePEMFile(path, blockType string, data []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}

	if err := pem.Encode(f, &pem.Block{Type: blockType, Bytes: data}); err != nil {
		_ = f.Close()
		return err
	}

	return f.Close()
}

func TestNewNodeTLSProvider_Success(t *testing.T) {
	dir := t.TempDir()
	certs := generateTestCerts(t, dir, "test-node-1")

	cfg := TLSConfig{
		CertFile: certs.CertFile,
		KeyFile:  certs.KeyFile,
		CAFile:   certs.CAFile,
	}

	provider, err := NewNodeTLSProvider(cfg)
	if err != nil {
		t.Fatalf("NewNodeTLSProvider: %v", err)
	}

	if got := provider.NodeID(); got != "test-node-1" {
		t.Errorf("NodeID() = %q, want %q", got, "test-node-1")
	}
}

func TestNewNodeTLSProvider_WithNodeIDOption(t *testing.T) {
	dir := t.TempDir()
	certs := generateTestCerts(t, dir, "expected-node")

	cfg := TLSConfig{
		CertFile: certs.CertFile,
		KeyFile:  certs.KeyFile,
		CAFile:   certs.CAFile,
	}

	provider, err := NewNodeTLSProvider(cfg, WithNodeID("expected-node"))
	if err != nil {
		t.Fatalf("NewNodeTLSProvider: %v", err)
	}

	if got := provider.NodeID(); got != "expected-node" {
		t.Errorf("NodeID() = %q, want %q", got, "expected-node")
	}
}

func TestNewNodeTLSProvider_NodeIDMismatch(t *testing.T) {
	dir := t.TempDir()
	certs := generateTestCerts(t, dir, "actual-node")

	cfg := TLSConfig{
		CertFile: certs.CertFile,
		KeyFile:  certs.KeyFile,
		CAFile:   certs.CAFile,
		NodeID:   "expected-node", // не совпадает с CN в сертификате
	}

	_, err := NewNodeTLSProvider(cfg)
	if err == nil {
		t.Fatal("expected error for node ID mismatch")
	}
}

func TestNewNodeTLSProvider_MissingCertFile(t *testing.T) {
	dir := t.TempDir()
	certs := generateTestCerts(t, dir, "test-node")

	cfg := TLSConfig{
		CertFile: "/nonexistent/cert.pem",
		KeyFile:  certs.KeyFile,
		CAFile:   certs.CAFile,
	}

	_, err := NewNodeTLSProvider(cfg)
	if err == nil {
		t.Fatal("expected error for missing cert file")
	}
}

func TestNewNodeTLSProvider_MissingKeyFile(t *testing.T) {
	dir := t.TempDir()
	certs := generateTestCerts(t, dir, "test-node")

	cfg := TLSConfig{
		CertFile: certs.CertFile,
		KeyFile:  "/nonexistent/key.pem",
		CAFile:   certs.CAFile,
	}

	_, err := NewNodeTLSProvider(cfg)
	if err == nil {
		t.Fatal("expected error for missing key file")
	}
}

func TestNewNodeTLSProvider_MissingCAFile(t *testing.T) {
	dir := t.TempDir()
	certs := generateTestCerts(t, dir, "test-node")

	cfg := TLSConfig{
		CertFile: certs.CertFile,
		KeyFile:  certs.KeyFile,
		CAFile:   "/nonexistent/ca.pem",
	}

	_, err := NewNodeTLSProvider(cfg)
	if err == nil {
		t.Fatal("expected error for missing CA file")
	}
}

func TestServerTLSConfig_Settings(t *testing.T) {
	dir := t.TempDir()
	certs := generateTestCerts(t, dir, "server-node")

	cfg := TLSConfig{
		CertFile: certs.CertFile,
		KeyFile:  certs.KeyFile,
		CAFile:   certs.CAFile,
	}

	provider, err := NewNodeTLSProvider(cfg)
	if err != nil {
		t.Fatalf("NewNodeTLSProvider: %v", err)
	}

	tlsCfg, err := provider.ServerTLSConfig()
	if err != nil {
		t.Fatalf("ServerTLSConfig: %v", err)
	}

	// Проверяем MinVersion
	if tlsCfg.MinVersion != tls.VersionTLS13 {
		t.Errorf("MinVersion = %d, want %d (TLS 1.3)", tlsCfg.MinVersion, tls.VersionTLS13)
	}

	// Проверяем ClientAuth
	if tlsCfg.ClientAuth != tls.RequireAndVerifyClientCert {
		t.Errorf("ClientAuth = %v, want RequireAndVerifyClientCert", tlsCfg.ClientAuth)
	}

	// Проверяем наличие сертификата
	if len(tlsCfg.Certificates) != 1 {
		t.Errorf("Certificates count = %d, want 1", len(tlsCfg.Certificates))
	}

	// Проверяем ClientCAs
	if tlsCfg.ClientCAs == nil {
		t.Error("ClientCAs is nil")
	}

	// Проверяем VerifyPeerCertificate
	if tlsCfg.VerifyPeerCertificate == nil {
		t.Error("VerifyPeerCertificate is nil")
	}
}

func TestClientTLSConfig_Settings(t *testing.T) {
	dir := t.TempDir()
	certs := generateTestCerts(t, dir, "client-node")

	cfg := TLSConfig{
		CertFile: certs.CertFile,
		KeyFile:  certs.KeyFile,
		CAFile:   certs.CAFile,
	}

	provider, err := NewNodeTLSProvider(cfg)
	if err != nil {
		t.Fatalf("NewNodeTLSProvider: %v", err)
	}

	tlsCfg, err := provider.ClientTLSConfig()
	if err != nil {
		t.Fatalf("ClientTLSConfig: %v", err)
	}

	// Проверяем MinVersion
	if tlsCfg.MinVersion != tls.VersionTLS13 {
		t.Errorf("MinVersion = %d, want %d (TLS 1.3)", tlsCfg.MinVersion, tls.VersionTLS13)
	}

	// Проверяем наличие сертификата
	if len(tlsCfg.Certificates) != 1 {
		t.Errorf("Certificates count = %d, want 1", len(tlsCfg.Certificates))
	}

	// Проверяем RootCAs
	if tlsCfg.RootCAs == nil {
		t.Error("RootCAs is nil")
	}

	// Проверяем VerifyPeerCertificate
	if tlsCfg.VerifyPeerCertificate == nil {
		t.Error("VerifyPeerCertificate is nil")
	}
}

func TestReload(t *testing.T) {
	dir := t.TempDir()
	certs := generateTestCerts(t, dir, "node-v1")

	cfg := TLSConfig{
		CertFile: certs.CertFile,
		KeyFile:  certs.KeyFile,
		CAFile:   certs.CAFile,
	}

	provider, err := NewNodeTLSProvider(cfg)
	if err != nil {
		t.Fatalf("NewNodeTLSProvider: %v", err)
	}

	if got := provider.NodeID(); got != "node-v1" {
		t.Errorf("NodeID() = %q, want %q", got, "node-v1")
	}

	// Генерируем новые сертификаты с другим node-id
	dir2 := t.TempDir()
	certs2 := generateTestCerts(t, dir2, "node-v2")

	// Обновляем конфиг провайдера
	provider.config.CertFile = certs2.CertFile
	provider.config.KeyFile = certs2.KeyFile
	provider.config.CAFile = certs2.CAFile

	// Перезагружаем
	if err := provider.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	if got := provider.NodeID(); got != "node-v2" {
		t.Errorf("after Reload, NodeID() = %q, want %q", got, "node-v2")
	}
}
