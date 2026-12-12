//go:build arena_memory

package arena

import (
	"fmt"
	"time"
)

// NewProvider keeps the same wiring contract while excluding Kubernetes from
// the lightweight E2E server build.

func NewProvider(name string, defaultLifetime time.Duration, _ KubernetesOptions) (Provider, error) {
	if name != "memory" {
		return nil, fmt.Errorf("arena_memory build only supports ARENA_PROVIDER=memory, got %q", name)
	}
	return NewMemoryProvider(defaultLifetime), nil
}
