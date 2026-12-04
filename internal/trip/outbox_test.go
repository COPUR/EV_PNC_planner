package trip

import (
	"sync"
	"testing"
)

func TestOutboxEmitsCloudEventsAndSnapshotsSafely(t *testing.T) {
	o := &Outbox{}
	ev1 := o.EmitTripStateChanged("trip-1", "PLANNED", 2)
	ev2 := o.EmitArrivalObserved("trip-1", "EVSE-42", 25)

	if ev1.CeID != "pln-1" || ev1.Topic != "ev.trip.trip-state-changed.v1" || ev1.PartitionKey != "trip-1" {
		t.Fatalf("unexpected ev1: %+v", ev1)
	}
	if ev2.CeID != "pln-2" || ev2.Topic != "ev.trip.arrival-observed.v1" || ev2.PartitionKey != "EVSE-42" {
		t.Fatalf("unexpected ev2: %+v", ev2)
	}

	ev1.Payload["state"] = "MUTATED_RETURN"
	snap := o.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot len = %d, want 2", len(snap))
	}
	snap[0].CeID = "mutated"
	snap[0].Payload["state"] = "MUTATED_SNAP"
	fresh := o.Snapshot()
	if fresh[0].CeID != "pln-1" || fresh[0].Payload["state"] != "PLANNED" {
		t.Fatalf("expected Snapshot and Emit to return defensive copies, got %+v", fresh[0])
	}
}

func TestOutboxEnforcesBoundedRetention(t *testing.T) {
	o := NewOutbox(2)
	o.EmitTripStateChanged("trip-1", "PLANNED", 1)
	o.EmitTripStateChanged("trip-2", "PLANNED", 2)
	o.EmitTripStateChanged("trip-3", "PLANNED", 3)

	snap := o.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("expected bounded len 2, got %d", len(snap))
	}
	if snap[0].CeID != "pln-2" || snap[1].CeID != "pln-3" {
		t.Fatalf("expected newest 2 events (pln-2, pln-3), got %s, %s", snap[0].CeID, snap[1].CeID)
	}
}

func TestOutboxConcurrentEmitAndSnapshot(t *testing.T) {
	o := NewOutbox(16)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				ev := o.EmitTripStateChanged("trip-race", "PLANNED", j)
				ev.Payload["state"] = "LOCAL"
				for _, s := range o.Snapshot() {
					s.Payload["state"] = "LOCAL_SNAP"
				}
			}
		}()
	}
	wg.Wait()
	if got := len(o.Snapshot()); got != 16 {
		t.Fatalf("expected bounded len 16, got %d", got)
	}
}
