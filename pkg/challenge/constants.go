// Package challenge содержит общие константы для работы с challenge
// в протоколе аутентификации. Используется как core, так и client пакетами.
package challenge

import "time"

const (
	// RandomSize — размер случайных данных в challenge.
	RandomSize = 32

	// TLSSessionIDSize — размер TLS session ID.
	TLSSessionIDSize = 32

	// TimestampSize — размер timestamp.
	TimestampSize = 8

	// IDSize — размер одноразового идентификатора challenge.
	IDSize = 8

	// TotalSize — общий размер challenge в байтах для подписи.
	// random(32) + tls_session_id(32) + timestamp(8) + challenge_id(8) = 80
	TotalSize = RandomSize + TLSSessionIDSize + TimestampSize + IDSize

	// DefaultTimestampWindow — допустимое окно для timestamp (±5 сек).
	DefaultTimestampWindow = 5 * time.Second
)
