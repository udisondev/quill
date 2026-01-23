package cluster

import (
	"log/slog"

	"github.com/hashicorp/memberlist"

	"github.com/quill-im/quill/pkg/core/store"
)

// GossipEventDelegate обрабатывает события членства в кластере.
// Реализует memberlist.EventDelegate.
type GossipEventDelegate struct {
	connMap      *store.ConnMap
	keyStore     *store.NodeKeyStore
	addressStore *store.NodeAddressStore
	loadStore    *store.NodeLoadStore
}

// NewGossipEventDelegate создаёт новый event delegate.
func NewGossipEventDelegate(
	connMap *store.ConnMap,
	keyStore *store.NodeKeyStore,
	addressStore *store.NodeAddressStore,
	loadStore *store.NodeLoadStore,
) *GossipEventDelegate {
	return &GossipEventDelegate{
		connMap:      connMap,
		keyStore:     keyStore,
		addressStore: addressStore,
		loadStore:    loadStore,
	}
}

// NotifyJoin вызывается когда нода присоединяется к кластеру.
func (d *GossipEventDelegate) NotifyJoin(node *memberlist.Node) {
	d.processNodeMeta(node, "joined")
}

// NotifyLeave вызывается когда нода покидает кластер.
// Удаляет все записи этой ноды из connMap, keyStore, addressStore и loadStore.
func (d *GossipEventDelegate) NotifyLeave(node *memberlist.Node) {
	removed := d.connMap.RemoveNode(node.Name)
	d.keyStore.RemoveNode(node.Name)
	d.addressStore.RemoveNode(node.Name)
	if d.loadStore != nil {
		d.loadStore.RemoveNode(node.Name)
	}

	slog.Info("node left cluster",
		slog.String("name", node.Name),
		slog.Int("removed_connections", removed),
	)
}

// NotifyUpdate вызывается когда метаданные ноды обновляются.
func (d *GossipEventDelegate) NotifyUpdate(node *memberlist.Node) {
	d.processNodeMeta(node, "updated")
}

// processNodeMeta извлекает и обрабатывает NodeMeta из memberlist.Node.
// action используется для логирования ("joined" или "updated").
func (d *GossipEventDelegate) processNodeMeta(node *memberlist.Node, action string) {
	if len(node.Meta) == 0 {
		slog.Info("node "+action+" cluster (no meta)",
			slog.String("name", node.Name),
			slog.String("addr", node.Address()),
		)
		return
	}

	meta, err := DecodeNodeMeta(node.Meta)
	if err != nil {
		slog.Warn("decode NodeMeta failed",
			slog.String("name", node.Name),
			slog.String("error", err.Error()),
		)
		return
	}

	// Сохраняем публичный ключ для верификации ConnEvent
	d.keyStore.SetNodePublicKey(node.Name, meta.GetPubkey())

	// Сохраняем адрес для NodeSender
	d.addressStore.SetNodeAddress(node.Name, meta.Address())

	// Сохраняем load для NodeSelector
	if d.loadStore != nil {
		d.loadStore.SetNodeLoad(node.Name, meta.Load())
	}

	slog.Info("node "+action+" cluster",
		slog.String("name", node.Name),
		slog.String("addr", meta.Address()),
		slog.Uint64("connections", uint64(meta.Connections)),
		slog.Uint64("cpu_percent", uint64(meta.CPUPercent)),
	)
}

// Compile-time check
var _ memberlist.EventDelegate = (*GossipEventDelegate)(nil)
