package cluster

import (
	"fmt"
	"time"

	"github.com/hashicorp/memberlist"
)

// MetaUpdater обновляет NodeMeta через gossip.
type MetaUpdater interface {
	// UpdateMeta распространяет обновлённую NodeMeta через gossip.
	UpdateMeta() error
}

// MemberlistMetaUpdater реализует MetaUpdater через memberlist.
// Вызывает UpdateNode для распространения обновлённой NodeMeta через gossip.
type MemberlistMetaUpdater struct {
	ml      *memberlist.Memberlist
	timeout time.Duration
}

// NewMemberlistMetaUpdater создаёт новый MemberlistMetaUpdater.
// timeout — максимальное время ожидания для UpdateNode (рекомендуется 5s).
func NewMemberlistMetaUpdater(ml *memberlist.Memberlist, timeout time.Duration) *MemberlistMetaUpdater {
	return &MemberlistMetaUpdater{
		ml:      ml,
		timeout: timeout,
	}
}

// UpdateMeta распространяет обновлённую NodeMeta через gossip.
// Вызывает memberlist.UpdateNode который триггерит gossip alive message
// с новыми метаданными.
func (u *MemberlistMetaUpdater) UpdateMeta() error {
	if err := u.ml.UpdateNode(u.timeout); err != nil {
		return fmt.Errorf("memberlist update node: %w", err)
	}
	return nil
}

// Compile-time check: MemberlistMetaUpdater реализует MetaUpdater.
var _ MetaUpdater = (*MemberlistMetaUpdater)(nil)

// NopMetaUpdater ничего не делает.
// Используется для тестов или когда gossip отключён.
type NopMetaUpdater struct{}

// NewNopMetaUpdater создаёт NopMetaUpdater.
func NewNopMetaUpdater() *NopMetaUpdater {
	return &NopMetaUpdater{}
}

// UpdateMeta ничего не делает, всегда возвращает nil.
func (u *NopMetaUpdater) UpdateMeta() error {
	return nil
}

// Compile-time check: NopMetaUpdater реализует MetaUpdater.
var _ MetaUpdater = (*NopMetaUpdater)(nil)
