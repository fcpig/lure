//go:build !arena_memory

package arena

import (
	"fmt"
	"time"
)

// NewProvider selects the memory test provider or the Sealos/Kubernetes
// provider. It returns initialization errors instead of silently falling back
// to memory in production.
func NewProvider(name string, defaultLifetime time.Duration, options KubernetesOptions) (Provider, error) {
	switch name {
	case "memory":
		return NewMemoryProvider(defaultLifetime), nil
	case "kubernetes":
		return NewKubernetesProvider(options)
	default:
		return nil, fmt.Errorf("unsupported arena provider %q", name)
	}
}
