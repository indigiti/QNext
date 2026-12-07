package runtime

import (
	"sync"
	"sync/atomic"
)

// SyntheticRouteSource exposes exact input membership. The callback is
// synchronous: dynamic sources publish new membership before subscribing
// to new provider keys. always preserves any global activation trigger.
type SyntheticRouteSource interface {
	SetRouteObserver(func(instrumentIDs []string, always bool))
}

type syntheticRouteSlot struct {
	assembler SyntheticAssembler
	ids       map[string]bool
	always    bool
}

type syntheticRouteTable struct {
	byID     map[string][]SyntheticAssembler
	fallback []SyntheticAssembler
}

// SyntheticRouter builds immutable dispatch snapshots on basket changes,
// never on the tick path. Delivery retains assembler registration order.
type SyntheticRouter struct {
	mu    sync.Mutex
	slots []syntheticRouteSlot
	table atomic.Pointer[syntheticRouteTable]
}

func NewSyntheticRouter(assemblers []SyntheticAssembler) *SyntheticRouter {
	router := &SyntheticRouter{slots: make([]syntheticRouteSlot, len(assemblers))}
	for i, assembler := range assemblers {
		router.slots[i] = syntheticRouteSlot{assembler: assembler, always: true}
	}
	router.rebuildLocked()
	for i, assembler := range assemblers {
		if source, ok := assembler.(SyntheticRouteSource); ok {
			index := i
			source.SetRouteObserver(func(ids []string, always bool) {
				router.update(index, ids, always)
			})
		}
	}
	return router
}

func (r *SyntheticRouter) update(index int, ids []string, always bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	membership := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			membership[id] = true
		}
	}
	r.slots[index].ids = membership
	r.slots[index].always = always
	r.rebuildLocked()
}

func (r *SyntheticRouter) rebuildLocked() {
	table := &syntheticRouteTable{byID: make(map[string][]SyntheticAssembler)}
	for _, slot := range r.slots {
		if slot.assembler == nil {
			continue
		}
		if slot.always {
			table.fallback = append(table.fallback, slot.assembler)
		}
		for id := range slot.ids {
			table.byID[id] = nil
		}
	}
	for id := range table.byID {
		for _, slot := range r.slots {
			if slot.assembler != nil && (slot.always || slot.ids[id]) {
				table.byID[id] = append(table.byID[id], slot.assembler)
			}
		}
	}
	r.table.Store(table)
}

func (r *SyntheticRouter) routes(id string) []SyntheticAssembler {
	table := r.table.Load()
	if table == nil {
		return nil
	}
	if slots, ok := table.byID[id]; ok {
		return slots
	}
	return table.fallback
}
