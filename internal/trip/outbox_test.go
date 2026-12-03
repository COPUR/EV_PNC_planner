package trip

import "testing"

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

	snap := o.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot len = %d, want 2", len(snap))
	}
	snap[0].CeID = "mutated"
	if o.Snapshot()[0].CeID != "pln-1" {
		t.Fatalf("expected Snapshot to return a defensive copy")
	}
}
