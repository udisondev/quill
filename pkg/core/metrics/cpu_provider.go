package metrics

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/shirou/gopsutil/v4/process"
)

// GopsutilCPUProvider использует gopsutil для получения CPU%.
// Возвращает процент использования CPU текущим процессом.
type GopsutilCPUProvider struct {
	process *process.Process
}

// NewGopsutilCPUProvider создаёт новый GopsutilCPUProvider.
// Возвращает ошибку если не удалось получить handle процесса.
func NewGopsutilCPUProvider() (*GopsutilCPUProvider, error) {
	p, err := process.NewProcess(int32(os.Getpid()))
	if err != nil {
		return nil, fmt.Errorf("create process handle: %w", err)
	}
	return &GopsutilCPUProvider{process: p}, nil
}

// CPUPercent возвращает процент использования CPU (0-100).
// Возвращает 0 при ошибке (с логированием).
//
// Примечание: gopsutil.CPUPercent() возвращает % с момента последнего вызова.
// При первом вызове или после долгого перерыва значение может быть неточным.
func (p *GopsutilCPUProvider) CPUPercent() uint8 {
	// CPUPercent возвращает процент с момента последнего вызова
	percent, err := p.process.CPUPercent()
	if err != nil {
		slog.Debug("get CPU percent failed", slog.String("error", err.Error()))
		return 0
	}

	// Clamp to 0-100
	if percent > 100 {
		percent = 100
	}
	if percent < 0 {
		percent = 0
	}

	return uint8(percent)
}

// Compile-time check: GopsutilCPUProvider реализует CPUProvider.
var _ CPUProvider = (*GopsutilCPUProvider)(nil)

// NopCPUProvider возвращает нулевой CPU%.
// Используется когда мониторинг CPU не нужен или недоступен.
type NopCPUProvider struct{}

// NewNopCPUProvider создаёт NopCPUProvider.
func NewNopCPUProvider() *NopCPUProvider {
	return &NopCPUProvider{}
}

// CPUPercent всегда возвращает 0.
func (p *NopCPUProvider) CPUPercent() uint8 {
	return 0
}

// Compile-time check: NopCPUProvider реализует CPUProvider.
var _ CPUProvider = (*NopCPUProvider)(nil)
