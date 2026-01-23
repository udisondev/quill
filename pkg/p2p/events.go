package p2p

import "github.com/quill-im/quill/pkg/protocol"

// Event интерфейс для событий PeerManager.
// Все события реализуют этот интерфейс через маркерный метод.
type Event interface {
	eventMarker()
}

// EventIncomingRequest входящий запрос на соединение.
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

// EventConnected соединение установлено.
type EventConnected struct {
	RemotePubkey protocol.Pubkey
	Direct       bool // true = P2P, false = relay
}

func (EventConnected) eventMarker() {}

// EventDisconnected соединение разорвано.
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

// EventMessageReceived сообщение получено.
type EventMessageReceived struct {
	RemotePubkey protocol.Pubkey
	Data         []byte
}

func (EventMessageReceived) eventMarker() {}
