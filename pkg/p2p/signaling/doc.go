// Package signaling предоставляет SignalingTransport для WebRTC signaling через ядро Quill.
//
// SignalingTransport абстрагирует передачу WebRTC signaling сообщений
// (Offer, Answer, ICE Candidates) через существующее соединение с кластером.
//
// # Безопасность
//
// Все SDP сообщения (Offer/Answer) содержат подпись DTLS fingerprint
// ключом ed25519 отправителя. Это защищает от MITM атак:
//   - Атакующий не может подменить fingerprint без приватного ключа
//   - Ядро заполняет from_pubkey authenticated — подмена невозможна
//   - При DTLS handshake верифицируется соответствие fingerprint
//
// # Использование
//
//	conn := client.NewConnection(config)
//	conn.Connect(ctx)
//
//	st := signaling.NewTransport(conn, privateKey)
//
//	// Отправка offer
//	offer := signaling.NewSignedOffer(sdp, privateKey)
//	st.SendOffer(ctx, remotePubkey, offer)
//
//	// Обработка входящих
//	st.OnOffer(func(from Pubkey, offer *SignedOffer) {
//	    // Верификация и ответ
//	})
//
// # Лимиты
//
// Signaling имеет встроенные лимиты для защиты от flooding:
//   - MaxSDPSize: 64KB — максимальный размер SDP
//   - MaxCandidatesPerPeer: 50 — максимум ICE candidates на соединение
//   - CandidateRateLimit: 10/sec — rate limit candidates от одного peer
//   - SignalingTimeout: 30s — таймаут на signaling процесс
//
// См. ADR-0005 для деталей дизайна.
package signaling
