package research

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

type optionalLaneFixture struct {
	entered chan struct{}
	release chan struct{}
	err     error
	events  []int64
}

func (f *optionalLaneFixture) ObserveState(update ResearchStateUpdate) error {
	if f.entered != nil {
		close(f.entered)
		<-f.release
		f.entered = nil
	}
	f.events = append(f.events, update.SourceMS)
	return f.err
}

func (f *optionalLaneFixture) ResetLiveState() { f.events = append(f.events, -1) }
func (f *optionalLaneFixture) Close() error    { return nil }

func TestOptionalResearchLaneDoesNotBlockMandatoryFrames(t *testing.T) {
	f := &optionalLaneFixture{entered: make(chan struct{}), release: make(chan struct{})}
	entered := f.entered
	lane := newOptionalResearchLane(f, 1)
	_ = lane.ObserveState(ResearchStateUpdate{SourceMS: 1})
	select {
	case <-entered:
	case <-time.After(time.Second):
		close(f.release)
		_ = lane.Close()
		t.Fatal("optional worker did not start")
	}
	done := make(chan struct{})
	go func() {
		_ = lane.ObserveState(ResearchStateUpdate{SourceMS: 2})
		_ = lane.ObserveState(ResearchStateUpdate{SourceMS: 3})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		close(f.release)
		<-done
		_ = lane.Close()
		t.Fatal("optional disk pressure blocked mandatory processing")
	}
	if state := lane.Status(); state["failed"] != true || state["queued"] != 1 {
		t.Errorf("overflow not exposed: %+v", state)
	}
	close(f.release)
	if err := lane.Close(); err == nil {
		t.Fatal("overflow must remain visible")
	}
	if state := lane.Status(); state["discarded"] != uint64(2) {
		t.Fatalf("incomplete records were not accounted for: %+v", state)
	}
	if !reflect.DeepEqual(f.events, []int64{1, -1}) {
		t.Fatalf("failed lane finalized incomplete state: %+v", f.events)
	}
}

func TestOptionalResearchLanePreservesFIFOAndReportsWriteFailure(t *testing.T) {
	f := &optionalLaneFixture{}
	lane := newOptionalResearchLane(f, 8)
	_ = lane.ObserveState(ResearchStateUpdate{SourceMS: 1})
	lane.ResetLiveState()
	_ = lane.ObserveState(ResearchStateUpdate{SourceMS: 2})
	if err := lane.Close(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.events, []int64{1, -1, 2}) {
		t.Fatalf("optional order changed: %+v", f.events)
	}
	bad := newOptionalResearchLane(&optionalLaneFixture{err: errors.New("disk unavailable")}, 8)
	if err := bad.ObserveState(ResearchStateUpdate{SourceMS: 1}); err != nil {
		t.Fatal("optional errors must not abort mandatory pricing")
	}
	if err := bad.Close(); err == nil || err.Error() != "disk unavailable" {
		t.Fatalf("write failure missing: %v", err)
	}
	if state := bad.Status(); state["failed"] != true || state["discarded"] != uint64(1) {
		t.Fatalf("write failure missing from telemetry: %+v", state)
	}
}
