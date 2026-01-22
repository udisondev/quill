package core

import (
	"context"
	"fmt"
	"log/slog"

	"google.golang.org/protobuf/proto"

	pb "github.com/quill-im/quill/pkg/proto/core/v1"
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

// RouterConfig содержит настройки роутера.
type RouterConfig struct {
	// NodeID — идентификатор текущей ноды.
	NodeID string

	// TraceEnabled включает trace ID в NodeEnvelope.
	TraceEnabled bool
}

// Router роутит сообщения между клиентами через кластер.
// Использует ConnMap для поиска нод где подключён получатель.
type Router struct {
	config    RouterConfig
	connMap   *ConnMap
	sender    NodeSender
	deliverer LocalDeliverer
}

// NewRouter создаёт новый Router.
func NewRouter(config RouterConfig, connMap *ConnMap, sender NodeSender, deliverer LocalDeliverer) *Router {
	return &Router{
		config:    config,
		connMap:   connMap,
		sender:    sender,
		deliverer: deliverer,
	}
}

// RouteResult содержит результат роутинга.
type RouteResult struct {
	// DeliveredLocally — доставлено локальному клиенту.
	DeliveredLocally bool

	// SentToNodes — список нод куда отправлен envelope.
	SentToNodes []string

	// Errors — ошибки при отправке (nodeID -> error).
	Errors map[string]error
}

// Route роутит envelope к получателю.
//
// Алгоритм:
//  1. Получить список нод из ConnMap по to_pubkey
//  2. Если нет нод -> ErrRecipientNotFound
//  3. Для каждой ноды:
//     - Если это текущая нода -> DeliverLocal
//     - Иначе -> SendToNode
//  4. Собрать результаты
func (r *Router) Route(ctx context.Context, env *pb.Envelope) (*RouteResult, error) {
	toPubkey, err := ToPubkey(env.GetToPubkey())
	if err != nil {
		return nil, fmt.Errorf("invalid to_pubkey: %w", err)
	}

	nodes := r.connMap.Get(toPubkey)
	if len(nodes) == 0 {
		slog.Debug("recipient not found in connMap",
			slog.String("to_pubkey", toPubkey.String()),
		)
		return nil, ErrRecipientNotFound
	}

	result := &RouteResult{
		Errors: make(map[string]error),
	}

	for _, nodeID := range nodes {
		if nodeID == r.config.NodeID {
			// Локальная доставка
			delivered, err := r.deliverer.DeliverLocal(ctx, env)
			if err != nil {
				result.Errors[nodeID] = err
				slog.Debug("local delivery failed",
					slog.String("node_id", nodeID),
					slog.String("error", err.Error()),
				)
				continue
			}
			result.DeliveredLocally = delivered
		} else {
			// Отправка на удалённую ноду
			if err := r.sendToRemoteNode(ctx, nodeID, env); err != nil {
				result.Errors[nodeID] = err
				slog.Debug("remote delivery failed",
					slog.String("node_id", nodeID),
					slog.String("error", err.Error()),
				)
				continue
			}
			result.SentToNodes = append(result.SentToNodes, nodeID)
		}
	}

	// Если все попытки провалились
	if !result.DeliveredLocally && len(result.SentToNodes) == 0 && len(result.Errors) > 0 {
		return result, ErrTargetNodeUnavailable
	}

	return result, nil
}

// sendToRemoteNode отправляет envelope на удалённую ноду.
func (r *Router) sendToRemoteNode(ctx context.Context, targetNodeID string, env *pb.Envelope) error {
	envBytes, err := proto.Marshal(env)
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}

	nodeEnv := &pb.NodeEnvelope{
		TargetNodeId: targetNodeID,
		SourceNodeId: r.config.NodeID,
		Envelope:     envBytes,
	}

	// TODO: добавить trace ID когда TraceEnabled

	resp, err := r.sender.SendToNode(ctx, nodeEnv)
	if err != nil {
		return fmt.Errorf("send to node %s: %w", targetNodeID, err)
	}

	if !resp.GetDelivered() {
		return fmt.Errorf("delivery failed: %s (code=%v)",
			resp.GetErrorMessage(), resp.GetError())
	}

	return nil
}

// HandleNodeEnvelope обрабатывает входящий NodeEnvelope от другой ноды.
// Извлекает Envelope и доставляет локально.
func (r *Router) HandleNodeEnvelope(ctx context.Context, nodeEnv *pb.NodeEnvelope) *pb.NodeEnvelopeResponse {
	// Проверяем что envelope адресован этой ноде
	if nodeEnv.GetTargetNodeId() != r.config.NodeID {
		return &pb.NodeEnvelopeResponse{
			Delivered:    false,
			Error:        pb.DeliveryError_DELIVERY_ERROR_RECIPIENT_NOT_FOUND,
			ErrorMessage: fmt.Sprintf("wrong target node: got %s, expected %s", nodeEnv.GetTargetNodeId(), r.config.NodeID),
		}
	}

	// Парсим Envelope
	var env pb.Envelope
	if err := proto.Unmarshal(nodeEnv.GetEnvelope(), &env); err != nil {
		return &pb.NodeEnvelopeResponse{
			Delivered:    false,
			Error:        pb.DeliveryError_DELIVERY_ERROR_UNSPECIFIED,
			ErrorMessage: fmt.Sprintf("unmarshal envelope: %s", err.Error()),
		}
	}

	// Доставляем локально
	delivered, err := r.deliverer.DeliverLocal(ctx, &env)
	if err != nil {
		slog.Debug("local delivery from node envelope failed",
			slog.String("source_node", nodeEnv.GetSourceNodeId()),
			slog.String("error", err.Error()),
		)
		return &pb.NodeEnvelopeResponse{
			Delivered:    false,
			Error:        pb.DeliveryError_DELIVERY_ERROR_RECIPIENT_NOT_FOUND,
			ErrorMessage: err.Error(),
		}
	}

	if !delivered {
		return &pb.NodeEnvelopeResponse{
			Delivered:    false,
			Error:        pb.DeliveryError_DELIVERY_ERROR_RECIPIENT_NOT_FOUND,
			ErrorMessage: "recipient not connected to this node",
		}
	}

	return &pb.NodeEnvelopeResponse{
		Delivered: true,
	}
}
