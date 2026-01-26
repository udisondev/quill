// Package events provides event types and dispatcher for Go → Frontend communication.
package events

// Event names for frontend subscription.
const (
	// Contact events.
	EventContactOnline  = "contact:online"
	EventContactOffline = "contact:offline"
	EventContactRequest = "contact:request"

	// Message events.
	EventMessageReceived = "message:received"

	// File transfer events.
	EventFileProgress = "file:progress"

	// Connection events.
	EventConnectionStatus = "connection:status"
)

// ContactOnlinePayload is sent when a contact comes online.
type ContactOnlinePayload struct {
	Pubkey string `json:"pubkey"`
	Direct bool   `json:"direct"` // true if direct P2P, false if relay
}

// ContactOfflinePayload is sent when a contact goes offline.
type ContactOfflinePayload struct {
	Pubkey   string `json:"pubkey"`
	LastSeen int64  `json:"lastSeen"` // Unix timestamp microseconds
}

// ContactRequestPayload is sent for contact request events.
type ContactRequestPayload struct {
	Pubkey    string `json:"pubkey"`
	Direction string `json:"direction"` // "incoming" or "outgoing"
	Status    string `json:"status"`    // "pending", "accepted", "rejected"
}

// MessageReceivedPayload is sent when a new message is received.
type MessageReceivedPayload struct {
	ID        string `json:"id"`
	ChatID    string `json:"chatId"`    // hex-encoded pubkey
	Content   string `json:"content"`
	Type      string `json:"type"`      // "text", "file", "image"
	Timestamp int64  `json:"timestamp"` // Unix timestamp microseconds
}

// FileProgressPayload is sent for file transfer progress updates.
type FileProgressPayload struct {
	TransferID string  `json:"transferId"`
	FileName   string  `json:"fileName"`
	Progress   float64 `json:"progress"` // 0.0 to 1.0
	Status     string  `json:"status"`   // "pending", "transferring", "completed", "failed"
	Error      string  `json:"error,omitempty"`
}

// ConnectionStatusPayload is sent when connection status changes.
type ConnectionStatusPayload struct {
	Connected bool   `json:"connected"`
	Transport string `json:"transport"` // "quic", "websocket", "none"
}
