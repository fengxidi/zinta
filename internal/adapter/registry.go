package adapter

import (
	"fmt"
	"sort"
	"sync"

	"agentregistry/internal/protocol"
)

// Factory builds a Driver from a registration payload.
type Factory func(cfg Config) (Driver, error)

var (
	mu        sync.RWMutex
	factories = map[string]Factory{}
)

// Register makes a driver type available under typeName. It is called from
// init() (like database/sql) and panics on programmer errors such as empty
// names or duplicates, so mistakes surface at startup, not at runtime.
func Register(typeName string, f Factory) {
	if typeName == "" {
		panic("adapter: Register with empty type name")
	}
	if f == nil {
		panic("adapter: Register " + typeName + " with nil factory")
	}
	mu.Lock()
	defer mu.Unlock()
	if _, dup := factories[typeName]; dup {
		panic("adapter: duplicate registration for " + typeName)
	}
	factories[typeName] = f
}

// Open instantiates the driver registered for typeName.
// It returns protocol.ErrUnknownType for unregistered types.
func Open(typeName string, cfg Config) (Driver, error) {
	mu.RLock()
	f, ok := factories[typeName]
	mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %q", protocol.ErrUnknownType, typeName)
	}
	return f(cfg)
}

// Known reports whether typeName has a registered driver.
func Known(typeName string) bool {
	mu.RLock()
	defer mu.RUnlock()
	_, ok := factories[typeName]
	return ok
}

// Names lists registered type names in sorted order.
func Names() []string {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]string, 0, len(factories))
	for name := range factories {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
