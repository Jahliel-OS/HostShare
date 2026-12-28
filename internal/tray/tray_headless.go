package tray

import (
	"context"
	"sync"
)

type headlessAdapter struct {
	mu     sync.Mutex
	state  State
	cb     Callbacks
	stopCh chan struct{}
	once   sync.Once
}

func newHeadlessAdapter(initial State, cb Callbacks) Adapter {
	return &headlessAdapter{
		state:  initial,
		cb:     cb,
		stopCh: make(chan struct{}),
	}
}

func (h *headlessAdapter) Run(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return nil
	case <-h.stopCh:
		return nil
	}
}

func (h *headlessAdapter) UpdateState(state State) {
	h.mu.Lock()
	h.state = state
	h.mu.Unlock()
}

func (h *headlessAdapter) Close() {
	h.once.Do(func() {
		close(h.stopCh)
	})
}
