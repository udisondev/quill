package client

import "github.com/quill-im/quill/pkg/protocol"

// Event интерфейс для событий клиента.
// Все события реализуют этот интерфейс через маркерный метод.
type Event interface {
	eventMarker()
}

// EventIncomingRequest входящий запрос на P2P соединение.
type EventIncomingRequest struct {
	RemotePubkey protocol.Pubkey
}

func (EventIncomingRequest) eventMarker() {}

// EventICEProgress прогресс ICE соединения.
type EventICEProgress struct {
	RemotePubkey protocol.Pubkey
	State        string
}

func (EventICEProgress) eventMarker() {}

// EventConnected P2P соединение установлено.
type EventConnected struct {
	RemotePubkey protocol.Pubkey
	Direct       bool // true = P2P, false = relay
}

func (EventConnected) eventMarker() {}

// EventDisconnected P2P соединение разорвано.
type EventDisconnected struct {
	RemotePubkey protocol.Pubkey
	Reason       string
}

func (EventDisconnected) eventMarker() {}

// EventConnectionTypeChanged тип соединения изменился (P2P ↔ relay).
type EventConnectionTypeChanged struct {
	RemotePubkey protocol.Pubkey
	Direct       bool // true = P2P, false = relay
}

func (EventConnectionTypeChanged) eventMarker() {}

// EventError ошибка соединения.
type EventError struct {
	RemotePubkey protocol.Pubkey
	Error        error
}

func (EventError) eventMarker() {}

// EventAccessDenied доступ запрещён access control.
type EventAccessDenied struct {
	RemotePubkey protocol.Pubkey
	Reason       string // "blacklisted", "not_whitelisted", "dnd"
}

func (EventAccessDenied) eventMarker() {}

// EventMessageReceived сообщение получено через P2P.
type EventMessageReceived struct {
	RemotePubkey protocol.Pubkey
	Data         []byte
}

func (EventMessageReceived) eventMarker() {}

// EventCoreConnected подключение к ядру установлено.
type EventCoreConnected struct{}

func (EventCoreConnected) eventMarker() {}

// EventCoreDisconnected подключение к ядру потеряно.
type EventCoreDisconnected struct {
	Reason string
}

func (EventCoreDisconnected) eventMarker() {}
