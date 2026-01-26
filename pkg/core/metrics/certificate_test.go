package metrics

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"
)

func generateTestCert(t *testing.T, cn string, notAfter time.Time) *x509.Certificate {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName: cn,
		},
		NotBefore: time.Now().Add(-time.Hour),
		NotAfter:  notAfter,
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}

	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}

	return cert
}

func TestCertInfo_DaysUntilExpiry(t *testing.T) {
	// Используем фиксированное время + полные сутки для избежания граничных условий
	tests := []struct {
		name     string
		notAfter time.Time
		wantMin  int
		wantMax  int
	}{
		{
			name:     "expires in 30 days",
			notAfter: time.Now().Add(30*24*time.Hour + time.Hour),
			wantMin:  30,
			wantMax:  30,
		},
		{
			name:     "expires in 1 day",
			notAfter: time.Now().Add(24*time.Hour + time.Hour),
			wantMin:  1,
			wantMax:  1,
		},
		{
			name:     "expired 1 day ago",
			notAfter: time.Now().Add(-24*time.Hour - time.Hour),
			wantMin:  -2,
			wantMax:  -1,
		},
		{
			name:     "expires today",
			notAfter: time.Now().Add(12 * time.Hour),
			wantMin:  0,
			wantMax:  0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := CertInfo{NotAfter: tt.notAfter}
			got := info.DaysUntilExpiry()
			if got < tt.wantMin || got > tt.wantMax {
				t.Errorf("DaysUntilExpiry() = %d, want [%d, %d]", got, tt.wantMin, tt.wantMax)
			}
		})
	}
}

func TestCertInfo_IsExpired(t *testing.T) {
	tests := []struct {
		name     string
		notAfter time.Time
		want     bool
	}{
		{
			name:     "not expired",
			notAfter: time.Now().Add(24 * time.Hour),
			want:     false,
		},
		{
			name:     "expired",
			notAfter: time.Now().Add(-24 * time.Hour),
			want:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := CertInfo{NotAfter: tt.notAfter}
			if got := info.IsExpired(); got != tt.want {
				t.Errorf("IsExpired() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCertInfo_IsExpiringSoon(t *testing.T) {
	tests := []struct {
		name      string
		notAfter  time.Time
		threshold time.Duration
		want      bool
	}{
		{
			name:      "expiring soon",
			notAfter:  time.Now().Add(7 * 24 * time.Hour),
			threshold: 30 * 24 * time.Hour,
			want:      true,
		},
		{
			name:      "not expiring soon",
			notAfter:  time.Now().Add(60 * 24 * time.Hour),
			threshold: 30 * 24 * time.Hour,
			want:      false,
		},
		{
			name:      "already expired",
			notAfter:  time.Now().Add(-24 * time.Hour),
			threshold: 30 * 24 * time.Hour,
			want:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := CertInfo{NotAfter: tt.notAfter}
			if got := info.IsExpiringSoon(tt.threshold); got != tt.want {
				t.Errorf("IsExpiringSoon() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestExpiryStatus_String(t *testing.T) {
	tests := []struct {
		status ExpiryStatus
		want   string
	}{
		{StatusOK, "ok"},
		{StatusExpiringSoon, "expiring_soon"},
		{StatusExpired, "expired"},
		{ExpiryStatus(99), "unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := tt.status.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCertExpiryCollector_Update(t *testing.T) {
	c := NewCertExpiryCollector()

	cert := generateTestCert(t, "test-node", time.Now().Add(90*24*time.Hour))
	c.Update("node-cert", cert)

	info, ok := c.Get("node-cert")
	if !ok {
		t.Fatal("cert not found")
	}

	if info.Subject != "test-node" {
		t.Errorf("Subject = %q, want %q", info.Subject, "test-node")
	}

	if c.Count() != 1 {
		t.Errorf("Count() = %d, want 1", c.Count())
	}
}

func TestCertExpiryCollector_Update_Nil(t *testing.T) {
	c := NewCertExpiryCollector()
	c.Update("nil-cert", nil)

	if c.Count() != 0 {
		t.Errorf("Count() = %d, want 0", c.Count())
	}
}

func TestCertExpiryCollector_Remove(t *testing.T) {
	c := NewCertExpiryCollector()

	cert := generateTestCert(t, "test", time.Now().Add(90*24*time.Hour))
	c.Update("cert", cert)
	c.Remove("cert")

	if c.Count() != 0 {
		t.Errorf("Count() = %d, want 0", c.Count())
	}

	_, ok := c.Get("cert")
	if ok {
		t.Error("cert should not be found after remove")
	}
}

func TestCertExpiryCollector_Status(t *testing.T) {
	c := NewCertExpiryCollector(WithWarningThreshold(30 * 24 * time.Hour))

	// OK cert
	okCert := generateTestCert(t, "ok", time.Now().Add(90*24*time.Hour))
	c.Update("ok-cert", okCert)

	// Expiring soon cert
	soonCert := generateTestCert(t, "soon", time.Now().Add(7*24*time.Hour))
	c.Update("soon-cert", soonCert)

	// Expired cert
	expiredCert := generateTestCert(t, "expired", time.Now().Add(-24*time.Hour))
	c.Update("expired-cert", expiredCert)

	tests := []struct {
		name   string
		status ExpiryStatus
	}{
		{"ok-cert", StatusOK},
		{"soon-cert", StatusExpiringSoon},
		{"expired-cert", StatusExpired},
		{"unknown-cert", StatusOK}, // unknown = ok
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := c.Status(tt.name); got != tt.status {
				t.Errorf("Status(%q) = %v, want %v", tt.name, got, tt.status)
			}
		})
	}
}

func TestCertExpiryCollector_Snapshot(t *testing.T) {
	c := NewCertExpiryCollector(WithWarningThreshold(30 * 24 * time.Hour))

	// Add certs
	okCert := generateTestCert(t, "ok", time.Now().Add(90*24*time.Hour))
	c.Update("ok-cert", okCert)

	soonCert := generateTestCert(t, "soon", time.Now().Add(7*24*time.Hour))
	c.Update("soon-cert", soonCert)

	expiredCert := generateTestCert(t, "expired", time.Now().Add(-24*time.Hour))
	c.Update("expired-cert", expiredCert)

	snap := c.Snapshot()

	if len(snap.Certs) != 3 {
		t.Errorf("len(Certs) = %d, want 3", len(snap.Certs))
	}

	if len(snap.ExpiringSoon) != 1 {
		t.Errorf("len(ExpiringSoon) = %d, want 1", len(snap.ExpiringSoon))
	}

	if len(snap.Expired) != 1 {
		t.Errorf("len(Expired) = %d, want 1", len(snap.Expired))
	}

	if !snap.HasWarnings() {
		t.Error("HasWarnings() = false, want true")
	}

	// MinDaysUntil should be negative (expired cert)
	if snap.MinDaysUntil >= 0 {
		t.Errorf("MinDaysUntil = %d, want < 0", snap.MinDaysUntil)
	}
}

func TestCertExpiryCollector_MinDaysUntilExpiry(t *testing.T) {
	c := NewCertExpiryCollector()

	// Empty collector
	if got := c.MinDaysUntilExpiry(); got != -1 {
		t.Errorf("empty MinDaysUntilExpiry() = %d, want -1", got)
	}

	// Add certs with different expiry (добавляем час для стабильности)
	cert90 := generateTestCert(t, "90days", time.Now().Add(90*24*time.Hour+time.Hour))
	c.Update("cert90", cert90)

	cert30 := generateTestCert(t, "30days", time.Now().Add(30*24*time.Hour+time.Hour))
	c.Update("cert30", cert30)

	cert7 := generateTestCert(t, "7days", time.Now().Add(7*24*time.Hour+time.Hour))
	c.Update("cert7", cert7)

	got := c.MinDaysUntilExpiry()
	if got < 7 || got > 8 {
		t.Errorf("MinDaysUntilExpiry() = %d, want ~7", got)
	}
}

func TestCertExpiryCollector_WithWarningThreshold(t *testing.T) {
	c := NewCertExpiryCollector(WithWarningThreshold(7 * 24 * time.Hour))

	// Cert expiring in 10 days should be OK with 7 day threshold
	cert := generateTestCert(t, "test", time.Now().Add(10*24*time.Hour))
	c.Update("cert", cert)

	if got := c.Status("cert"); got != StatusOK {
		t.Errorf("Status() = %v, want StatusOK", got)
	}

	// Cert expiring in 5 days should be expiring soon
	cert2 := generateTestCert(t, "test2", time.Now().Add(5*24*time.Hour))
	c.Update("cert2", cert2)

	if got := c.Status("cert2"); got != StatusExpiringSoon {
		t.Errorf("Status() = %v, want StatusExpiringSoon", got)
	}
}

func TestCertExpirySnapshot_HasWarnings(t *testing.T) {
	tests := []struct {
		name         string
		expiringSoon []string
		expired      []string
		want         bool
	}{
		{"no warnings", nil, nil, false},
		{"expiring soon", []string{"cert1"}, nil, true},
		{"expired", nil, []string{"cert1"}, true},
		{"both", []string{"cert1"}, []string{"cert2"}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snap := CertExpirySnapshot{
				ExpiringSoon: tt.expiringSoon,
				Expired:      tt.expired,
			}
			if got := snap.HasWarnings(); got != tt.want {
				t.Errorf("HasWarnings() = %v, want %v", got, tt.want)
			}
		})
	}
}
