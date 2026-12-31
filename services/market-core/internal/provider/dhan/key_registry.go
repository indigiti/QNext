package dhan

import (
	"sort"
	"sync"
)

type KeyRegistry struct {
	mu     sync.RWMutex
	keys   map[string]InstrumentKey
	static map[string]bool
}

func NewKeyRegistry(initial []InstrumentKey) *KeyRegistry {
	registry := &KeyRegistry{keys: make(map[string]InstrumentKey, len(initial)), static: make(map[string]bool)}
	registry.Ensure(initial...)
	for key := range registry.keys {
		registry.static[key] = true
	}
	return registry
}

func (r *KeyRegistry) Ensure(keys ...InstrumentKey) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, key := range keys {
		if key.SecurityID <= 0 || key.ExchangeSegment == "" || key.Instrument == "" {
			continue
		}
		if _, exists := r.keys[key.String()]; !exists && len(r.keys) >= 1000 {
			continue
		}
		r.keys[key.String()] = key
	}
}

// Contains confirms admission without allocating or sorting a polling snapshot.
func (r *KeyRegistry) Contains(key InstrumentKey) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.keys[key.String()]
	return ok
}

// RemoveDynamic cannot remove an explicitly configured startup key.
func (r *KeyRegistry) RemoveDynamic(key InstrumentKey) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.static[key.String()] {
		delete(r.keys, key.String())
	}
}

func (r *KeyRegistry) Snapshot() []InstrumentKey {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	result := make([]InstrumentKey, 0, len(r.keys))
	for _, key := range r.keys {
		result = append(result, key)
	}
	r.mu.RUnlock()
	sort.Slice(result, func(i, j int) bool {
		return result[i].String() < result[j].String()
	})
	return result
}
