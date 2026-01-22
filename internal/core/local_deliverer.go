package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

// ClientLocalDeliverer реализует интерфейс LocalDeliverer.
// Доставляет сообщения всем устройствам локально подключённого клиента.
type ClientLocalDeliverer struct {
	store *ClientConnectionStore
}

// NewClientLocalDeliverer создаёт новый ClientLocalDeliverer.
func NewClientLocalDeliverer(store *ClientConnectionStore) *ClientLocalDeliverer {
	return &ClientLocalDeliverer{
		store: store,
	}
}

// Compile-time check
var _ LocalDeliverer = (*ClientLocalDeliverer)(nil)

// DeliverLocal доставляет envelope ВСЕМ устройствам клиента.
//
// Возвращает:
//   - (true, nil) — хотя бы одно устройство получило сообщение
//   - (false, nil) — клиент не подключён к этой ноде
//   - (false, error) — все устройства недоступны (ошибки объединены)
//
// Сценарии:
//   - Клиент подключён на 1 устройстве → доставить, (true, nil)
//   - Клиент подключён на 3 устройствах → доставить на все 3, (true, nil)
//   - Клиент не подключён → (false, nil)
//   - 1 из 3 устройств offline → доставить на 2, логировать ошибку, (true, nil)
//   - Все устройства offline → (false, errors.Join(...))
func (d *ClientLocalDeliverer) DeliverLocal(ctx context.Context, env *pb.Envelope) (bool, error) {
	toPubkey, err := ToPubkey(env.GetToPubkey())
	if err != nil {
		return false, fmt.Errorf("invalid to_pubkey: %w", err)
	}

	conns := d.store.Get(toPubkey)
	if len(conns) == 0 {
		return false, nil // клиент не подключён к этой ноде
	}

	var errs []error
	delivered := false

	// Доставляем на ВСЕ устройства
	for _, conn := range conns {
		if err := conn.Send(ctx, env); err != nil {
			slog.Debug("send to client device failed",
				slog.String("pubkey", toPubkey.String()),
				slog.String("remote_addr", conn.RemoteAddr().String()),
				slog.String("error", err.Error()),
			)
			errs = append(errs, err)
			continue
		}
		delivered = true
	}

	// Если все попытки провалились
	if !delivered && len(errs) > 0 {
		return false, errors.Join(errs...)
	}

	return delivered, nil
}
