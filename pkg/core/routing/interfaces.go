package routing

import (
	"context"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
)

// NodeSender отправляет envelope на указанную ноду.
// Абстракция для node-to-node коммуникации.
type NodeSender interface {
	// SendToNode отправляет envelope на целевую ноду.
	// Возвращает response или ошибку.
	SendToNode(ctx context.Context, nodeEnv *pb.NodeEnvelope) (*pb.NodeEnvelopeResponse, error)
}

// LocalDeliverer доставляет envelope локально подключённым клиентам.
type LocalDeliverer interface {
	// DeliverLocal доставляет envelope клиенту на этой ноде.
	// Возвращает true если клиент найден и envelope доставлен.
	DeliverLocal(ctx context.Context, env *pb.Envelope) (bool, error)
}

// NodeAddressProvider предоставляет адреса нод по их ID.
// Используется для получения endpoint'ов для node-to-node соединений.
type NodeAddressProvider interface {
	// GetNodeAddress возвращает адрес ноды в формате "host:port".
	// Возвращает false если нода неизвестна.
	GetNodeAddress(nodeID string) (addr string, ok bool)
}
