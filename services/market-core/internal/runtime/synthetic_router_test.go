package runtime

import (
	"reflect"
	"testing"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

type indexedTestAssembler struct {
	ids    []string
	always bool
	update func([]string, bool)
}

func (a *indexedTestAssembler) Apply(domain.Tick) (domain.Tick, bool, error) {
	return domain.Tick{}, false, nil
}

func (a *indexedTestAssembler) SetRouteObserver(update func([]string, bool)) {
	a.update = update
	update(a.ids, a.always)
}

func TestSyntheticRouterMembershipOverlapAndPendingActivation(t *testing.T) {
	first := &indexedTestAssembler{ids: []string{"spot-A", "shared", "old"}}
	fallback := &fakeAssembler{}
	second := &indexedTestAssembler{ids: []string{"spot-B", "shared"}}
	router := NewSyntheticRouter([]SyntheticAssembler{first, fallback, second})
	assert := func(id string, want ...SyntheticAssembler) {
		t.Helper()
		if got := router.routes(id); !reflect.DeepEqual(got, want) {
			t.Fatalf("route %s: got %v want %v", id, got, want)
		}
	}
	assert("shared", first, fallback, second)
	assert("old", first, fallback)
	assert("unrelated", fallback)
	first.update([]string{"spot-A", "shared", "old", "new"}, false)
	assert("new", first, fallback)
	first.update([]string{"spot-A", "shared", "new"}, true)
	assert("unrelated", first, fallback)
	assert("spot-B", first, fallback, second)
	first.update([]string{"spot-A", "shared", "new"}, false)
	assert("old", fallback)
	assert("new", first, fallback)
	assert("spot-A", first, fallback)
}

func TestSyntheticRouteSnapshotRemainsImmutableAfterRotation(t *testing.T) {
	first := &indexedTestAssembler{ids: []string{"old"}}
	router := NewSyntheticRouter([]SyntheticAssembler{first})
	before := router.routes("old")
	first.update([]string{"new"}, false)
	if len(before) != 1 || before[0] != first {
		t.Fatal("previous route snapshot changed")
	}
	if len(router.routes("old")) != 0 || len(router.routes("new")) != 1 {
		t.Fatal("rotated route membership is wrong")
	}
}
