package upstox

import (
	"context"
	"reflect"
	"testing"
)

func TestSharedSubscriptionDemandPreservesOwners(t *testing.T) {
	d := SharedSubscriptionDemand{
		Production: map[string]SubscriptionMode{"spot": ModeLTPC, "shared": ModeFull},
		Research:   map[string]SubscriptionMode{"shared": ModeOptionGreeks, "next": ModeOptionGreeks},
	}
	requests, applied, err := d.Reconcile("shared", nil)
	if err != nil || len(requests) != 3 || len(applied) != 3 || applied["shared"] != ModeFull {
		t.Fatalf("initial reconciliation: %+v %+v %v", requests, applied, err)
	}
	d.Production = map[string]SubscriptionMode{"spot": ModeLTPC}
	requests, applied, err = d.Reconcile("shared", applied)
	if err != nil || len(requests) != 1 || requests[0].Method != MethodChangeMode ||
		requests[0].Data.Mode != ModeOptionGreeks || !reflect.DeepEqual(requests[0].Data.InstrumentKeys, []string{"shared"}) {
		t.Fatalf("production release removed a research key: %+v %v", requests, err)
	}
	d.Production["shared"] = ModeFull
	d.Research = map[string]SubscriptionMode{}
	requests, applied, err = d.Reconcile("shared", applied)
	if err != nil || len(requests) != 2 || requests[0].Method != MethodUnsubscribe ||
		!reflect.DeepEqual(requests[0].Data.InstrumentKeys, []string{"next"}) ||
		requests[1].Method != MethodChangeMode || requests[1].Data.Mode != ModeFull || applied["shared"] != ModeFull {
		t.Fatalf("research release affected production: %+v %v", requests, err)
	}
	requests, _, err = d.Reconcile("shared", applied)
	if err != nil || len(requests) != 0 {
		t.Fatalf("unchanged desired state must not send messages: %+v %v", requests, err)
	}
	requests, _, err = d.Reconcile("shared", nil)
	if err != nil || len(requests) != 2 {
		t.Fatalf("reconnect must restore both desired modes: %+v %v", requests, err)
	}
}

func TestResearchDemandPreservesModeTiers(t *testing.T) {
	d := ResearchDemand(ResearchPlan{
		FullKeys:  []string{"a", "b"},
		GreekKeys: []string{"b", "c"},
	})
	want := map[string]SubscriptionMode{"a": ModeFull, "b": ModeFull, "c": ModeOptionGreeks}
	if !reflect.DeepEqual(d, want) {
		t.Fatalf("research mode tiers: %+v", d)
	}
}

func TestProductionDemandDoesNotExposeMutableState(t *testing.T) {
	state, err := NewSubscriptionState("production", ModeLTPC, []string{"NSE_INDEX|Nifty 50"})
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Subscribe(context.Background(), []string{"NSE_FO|123"}); err != nil {
		t.Fatal(err)
	}
	demand := state.ProductionDemand()
	if demand["NSE_INDEX|Nifty 50"] != ModeLTPC || demand["NSE_FO|123"] != ModeFull {
		t.Fatalf("incorrect production modes: %+v", demand)
	}
	delete(demand, "NSE_FO|123")
	if state.ProductionDemand()["NSE_FO|123"] != ModeFull {
		t.Fatal("external mutation changed production subscriptions")
	}
}
