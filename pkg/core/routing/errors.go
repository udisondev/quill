package routing

import "errors"

var (
	// ErrRecipientNotFound возвращается когда pubkey получателя
	// не найден в connMap (клиент не подключён к кластеру).
	ErrRecipientNotFound = errors.New("recipient not found")

	// ErrTargetNodeUnavailable возвращается когда целевая нода недоступна.
	// Клиент должен ретраить через другую ноду.
	ErrTargetNodeUnavailable = errors.New("target node unavailable")

	// ErrSenderClosed возвращается когда NodeSender закрыт.
	ErrSenderClosed = errors.New("node sender closed")

	// ErrUnknownNode возвращается когда нода неизвестна (нет адреса).
	ErrUnknownNode = errors.New("unknown node")
)
