package routing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/conn"
	"github.com/quill-im/quill/pkg/core/store"
)

// ClientLocalDeliverer реализует интерфейс LocalDeliverer.
// Доставляет сообщения всем устройствам локально подключённого клиента.
type ClientLocalDeliverer struct {
	store *conn.Store
}

// NewClientLocalDeliverer создаёт новый ClientLocalDeliverer.
func NewClientLocalDeliverer(store *conn.Store) *ClientLocalDeliverer {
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
	toPubkey, err := store.ToPubkey(env.GetToPubkey())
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
	for _, c := range conns {
		var sendErr error

		// Выбираем метод отправки в зависимости от типа транспорта
		if c.Transport() != nil {
			sendErr = c.SendViaTransport(ctx, env)
		} else {
			sendErr = c.Send(ctx, env)
		}

		if sendErr != nil {
			slog.Debug("send to client device failed",
				slog.String("pubkey", toPubkey.String()),
				slog.String("remote_addr", c.RemoteAddr().String()),
				slog.String("error", sendErr.Error()),
			)
			errs = append(errs, sendErr)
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
