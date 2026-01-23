package tlsconf

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadCAPool_Success(t *testing.T) {
	dir := t.TempDir()
	certs := generateTestCerts(t, dir, "test-node")

	pool, err := LoadCAPool(certs.CAFile)
	if err != nil {
		t.Fatalf("LoadCAPool: %v", err)
	}

	if pool == nil {
		t.Fatal("pool is nil")
	}
}

func TestLoadCAPool_FileNotFound(t *testing.T) {
	_, err := LoadCAPool("/nonexistent/ca.pem")
	if err == nil {
		t.Fatal("expected error for nonexistent file")
	}
}

func TestLoadCAPool_InvalidPEM(t *testing.T) {
	dir := t.TempDir()
	invalidFile := filepath.Join(dir, "invalid.pem")

	if err := os.WriteFile(invalidFile, []byte("not a valid PEM"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	_, err := LoadCAPool(invalidFile)
	if err == nil {
		t.Fatal("expected error for invalid PEM")
	}

	if !errors.Is(err, ErrInvalidPEM) {
		t.Errorf("expected ErrInvalidPEM, got %v", err)
	}
}

func TestExtractPeerNodeID(t *testing.T) {
	tests := []struct {
		name       string
		setupState func(t *testing.T) tls.ConnectionState
		wantNodeID string
		wantErr    error
	}{
		{
			name: "valid certificate",
			setupState: func(t *testing.T) tls.ConnectionState {
				cert := createTestX509Cert(t, "node-123")
				return tls.ConnectionState{
					PeerCertificates: []*x509.Certificate{cert},
				}
			},
			wantNodeID: "node-123",
			wantErr:    nil,
		},
		{
			name: "empty peer certificates",
			setupState: func(_ *testing.T) tls.ConnectionState {
				return tls.ConnectionState{
					PeerCertificates: nil,
				}
			},
			wantNodeID: "",
			wantErr:    ErrNoPeerCertificates,
		},
		{
			name: "empty common name",
			setupState: func(t *testing.T) tls.ConnectionState {
				cert := createTestX509Cert(t, "")
				return tls.ConnectionState{
					PeerCertificates: []*x509.Certificate{cert},
				}
			},
			wantNodeID: "",
			wantErr:    ErrEmptyCommonName,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := tt.setupState(t)

			nodeID, err := ExtractPeerNodeID(state)

			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("ExtractPeerNodeID() error = %v, wantErr %v", err, tt.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatalf("ExtractPeerNodeID() unexpected error: %v", err)
			}

			if nodeID != tt.wantNodeID {
				t.Errorf("ExtractPeerNodeID() = %q, want %q", nodeID, tt.wantNodeID)
			}
		})
	}
}

func TestVerifyPeerCertificate_ValidCert(t *testing.T) {
	dir := t.TempDir()
	certs := generateTestCerts(t, dir, "valid-node")

	caPool, err := LoadCAPool(certs.CAFile)
	if err != nil {
		t.Fatalf("LoadCAPool: %v", err)
	}

	// Загружаем сертификат ноды
	certPEM, err := os.ReadFile(certs.CertFile)
	if err != nil {
		t.Fatalf("read cert file: %v", err)
	}

	cert, err := parsePEMCertificate(certPEM)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}

	verifyFunc := VerifyPeerCertificate(caPool)
	err = verifyFunc([][]byte{cert.Raw}, nil)
	if err != nil {
		t.Errorf("VerifyPeerCertificate() error = %v, want nil", err)
	}
}

func TestVerifyPeerCertificate_EmptyCN(t *testing.T) {
	// Создаём CA и сертификат без CN
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}

	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}

	caCertDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}

	caCert, err := x509.ParseCertificate(caCertDER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}

	caPool := x509.NewCertPool()
	caPool.AddCert(caCert)

	// Создаём сертификат с пустым CN
	nodeKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate node key: %v", err)
	}

	nodeTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: ""}, // пустой CN
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}

	nodeCertDER, err := x509.CreateCertificate(rand.Reader, nodeTemplate, caCert, &nodeKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create node cert: %v", err)
	}

	verifyFunc := VerifyPeerCertificate(caPool)
	err = verifyFunc([][]byte{nodeCertDER}, nil)

	if !errors.Is(err, ErrEmptyCommonName) {
		t.Errorf("VerifyPeerCertificate() error = %v, want ErrEmptyCommonName", err)
	}
}

func TestVerifyPeerCertificate_NoCerts(t *testing.T) {
	caPool := x509.NewCertPool()
	verifyFunc := VerifyPeerCertificate(caPool)

	err := verifyFunc(nil, nil)
	if !errors.Is(err, ErrNoPeerCertificates) {
		t.Errorf("VerifyPeerCertificate() error = %v, want ErrNoPeerCertificates", err)
	}
}

func TestVerifyPeerCertificate_UntrustedCert(t *testing.T) {
	// Создаём один CA
	caKey1, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}

	caTemplate1 := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Trusted CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}

	caCert1DER, err := x509.CreateCertificate(rand.Reader, caTemplate1, caTemplate1, &caKey1.PublicKey, caKey1)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}

	caCert1, err := x509.ParseCertificate(caCert1DER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}

	// Добавляем только первый CA в pool
	caPool := x509.NewCertPool()
	caPool.AddCert(caCert1)

	// Создаём другой CA (недоверенный)
	caKey2, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA2 key: %v", err)
	}

	caTemplate2 := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Untrusted CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}

	caCert2DER, err := x509.CreateCertificate(rand.Reader, caTemplate2, caTemplate2, &caKey2.PublicKey, caKey2)
	if err != nil {
		t.Fatalf("create CA2 cert: %v", err)
	}

	caCert2, err := x509.ParseCertificate(caCert2DER)
	if err != nil {
		t.Fatalf("parse CA2 cert: %v", err)
	}

	// Создаём сертификат подписанный недоверенным CA
	nodeKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate node key: %v", err)
	}

	nodeTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "untrusted-node"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}

	nodeCertDER, err := x509.CreateCertificate(rand.Reader, nodeTemplate, caCert2, &nodeKey.PublicKey, caKey2)
	if err != nil {
		t.Fatalf("create node cert: %v", err)
	}

	verifyFunc := VerifyPeerCertificate(caPool)
	err = verifyFunc([][]byte{nodeCertDER}, nil)

	if err == nil {
		t.Error("VerifyPeerCertificate() should fail for untrusted certificate")
	}
}

// createTestX509Cert создаёт тестовый x509.Certificate для unit-тестов.
func createTestX509Cert(t *testing.T, cn string) *x509.Certificate {
	t.Helper()

	return &x509.Certificate{
		Subject: pkix.Name{
			CommonName: cn,
		},
	}
}

// parsePEMCertificate парсит PEM-encoded сертификат.
func parsePEMCertificate(pemData []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(pemData)
	if block == nil {
		return nil, errors.New("failed to decode PEM block")
	}

	return x509.ParseCertificate(block.Bytes)
}
