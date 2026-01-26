package metrics

import (
	"crypto/tls"
	"crypto/x509"
	"sync"
	"time"
)

// CertInfo содержит информацию о сертификате.
type CertInfo struct {
	// Subject — CN или Subject сертификата.
	Subject string

	// NotAfter — время истечения сертификата.
	NotAfter time.Time

	// NotBefore — время начала действия сертификата.
	NotBefore time.Time

	// SerialNumber — серийный номер сертификата (hex string).
	SerialNumber string

	// IsCA — является ли сертификат CA.
	IsCA bool
}

// DaysUntilExpiry возвращает количество дней до истечения сертификата.
// Отрицательное значение означает что сертификат уже истёк.
func (c CertInfo) DaysUntilExpiry() int {
	return int(time.Until(c.NotAfter).Hours() / 24)
}

// IsExpired возвращает true если сертификат истёк.
func (c CertInfo) IsExpired() bool {
	return time.Now().After(c.NotAfter)
}

// IsExpiringSoon возвращает true если сертификат истекает в течение указанного периода.
func (c CertInfo) IsExpiringSoon(threshold time.Duration) bool {
	return time.Until(c.NotAfter) < threshold
}

// ExpiryStatus представляет статус сертификата.
type ExpiryStatus int

const (
	// StatusOK — сертификат действителен и не скоро истекает.
	StatusOK ExpiryStatus = iota

	// StatusExpiringSoon — сертификат скоро истечёт (требуется обновление).
	StatusExpiringSoon

	// StatusExpired — сертификат истёк.
	StatusExpired
)

// String возвращает строковое представление статуса.
func (s ExpiryStatus) String() string {
	switch s {
	case StatusOK:
		return "ok"
	case StatusExpiringSoon:
		return "expiring_soon"
	case StatusExpired:
		return "expired"
	default:
		return "unknown"
	}
}

// CertExpiryCollector отслеживает сроки истечения сертификатов.
//
// Использование:
//
//	collector := NewCertExpiryCollector(WithWarningThreshold(30 * 24 * time.Hour))
//	collector.Update("node-cert", cert)
//	snapshot := collector.Snapshot()
type CertExpiryCollector struct {
	mu               sync.RWMutex
	certs            map[string]CertInfo
	warningThreshold time.Duration
}

// CertExpiryOption настраивает CertExpiryCollector.
type CertExpiryOption func(*CertExpiryCollector)

// WithWarningThreshold устанавливает порог для предупреждения об истечении.
// По умолчанию 30 дней.
func WithWarningThreshold(d time.Duration) CertExpiryOption {
	return func(c *CertExpiryCollector) {
		c.warningThreshold = d
	}
}

// NewCertExpiryCollector создаёт новый коллектор.
func NewCertExpiryCollector(opts ...CertExpiryOption) *CertExpiryCollector {
	c := &CertExpiryCollector{
		certs:            make(map[string]CertInfo),
		warningThreshold: 30 * 24 * time.Hour, // 30 дней по умолчанию
	}

	for _, opt := range opts {
		opt(c)
	}

	return c
}

// Update обновляет информацию о сертификате.
func (c *CertExpiryCollector) Update(name string, cert *x509.Certificate) {
	if cert == nil {
		return
	}

	info := CertInfo{
		Subject:      cert.Subject.CommonName,
		NotAfter:     cert.NotAfter,
		NotBefore:    cert.NotBefore,
		SerialNumber: cert.SerialNumber.Text(16),
		IsCA:         cert.IsCA,
	}

	c.mu.Lock()
	c.certs[name] = info
	c.mu.Unlock()
}

// UpdateFromTLS обновляет информацию из tls.Certificate.
func (c *CertExpiryCollector) UpdateFromTLS(name string, cert *tls.Certificate) {
	if cert == nil || len(cert.Certificate) == 0 {
		return
	}

	x509Cert, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return
	}

	c.Update(name, x509Cert)
}

// Remove удаляет сертификат из отслеживания.
func (c *CertExpiryCollector) Remove(name string) {
	c.mu.Lock()
	delete(c.certs, name)
	c.mu.Unlock()
}

// Get возвращает информацию о конкретном сертификате.
func (c *CertExpiryCollector) Get(name string) (CertInfo, bool) {
	c.mu.RLock()
	info, ok := c.certs[name]
	c.mu.RUnlock()
	return info, ok
}

// Status возвращает статус конкретного сертификата.
func (c *CertExpiryCollector) Status(name string) ExpiryStatus {
	info, ok := c.Get(name)
	if !ok {
		return StatusOK // нет данных = ok
	}

	if info.IsExpired() {
		return StatusExpired
	}

	c.mu.RLock()
	threshold := c.warningThreshold
	c.mu.RUnlock()

	if info.IsExpiringSoon(threshold) {
		return StatusExpiringSoon
	}

	return StatusOK
}

// CertExpirySnapshot содержит снимок всех отслеживаемых сертификатов.
type CertExpirySnapshot struct {
	Certs            map[string]CertInfo
	ExpiringSoon     []string
	Expired          []string
	MinDaysUntil     int
	WarningThreshold time.Duration
}

// HasWarnings возвращает true если есть сертификаты требующие внимания.
func (s CertExpirySnapshot) HasWarnings() bool {
	return len(s.ExpiringSoon) > 0 || len(s.Expired) > 0
}

// Snapshot возвращает снимок всех отслеживаемых сертификатов.
func (c *CertExpiryCollector) Snapshot() CertExpirySnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()

	snap := CertExpirySnapshot{
		Certs:            make(map[string]CertInfo, len(c.certs)),
		MinDaysUntil:     -1,
		WarningThreshold: c.warningThreshold,
	}

	for name, info := range c.certs {
		snap.Certs[name] = info

		days := info.DaysUntilExpiry()
		if snap.MinDaysUntil == -1 || days < snap.MinDaysUntil {
			snap.MinDaysUntil = days
		}

		if info.IsExpired() {
			snap.Expired = append(snap.Expired, name)
		} else if info.IsExpiringSoon(c.warningThreshold) {
			snap.ExpiringSoon = append(snap.ExpiringSoon, name)
		}
	}

	return snap
}

// Count возвращает количество отслеживаемых сертификатов.
func (c *CertExpiryCollector) Count() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.certs)
}

// MinDaysUntilExpiry возвращает минимальное количество дней до истечения
// среди всех отслеживаемых сертификатов.
// Возвращает -1 если нет отслеживаемых сертификатов.
func (c *CertExpiryCollector) MinDaysUntilExpiry() int {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if len(c.certs) == 0 {
		return -1
	}

	minDays := -1
	for _, info := range c.certs {
		days := info.DaysUntilExpiry()
		if minDays == -1 || days < minDays {
			minDays = days
		}
	}

	return minDays
}

// CertExpiryChecker интерфейс для проверки сроков истечения.
type CertExpiryChecker interface {
	MinDaysUntilExpiry() int
	Status(name string) ExpiryStatus
}

// Compile-time check.
var _ CertExpiryChecker = (*CertExpiryCollector)(nil)
