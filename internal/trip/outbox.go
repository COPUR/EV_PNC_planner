package trip

import (
	"fmt"
	"sync"
	"time"
)

// OutboxEvent models ADR-0010/0011 CloudEvents records for ev.trip.*.
type OutboxEvent struct {
	CeID          string         `json:"ce_id"`
	Topic         string         `json:"topic"`
	PartitionKey  string         `json:"partition_key"`
	CeType        string         `json:"ce_type"`
	CeSource      string         `json:"ce_source"`
	CorrelationID string         `json:"correlationid"`
	DataClass     string         `json:"dataclass"`
	OccurredAt    time.Time      `json:"ce_time"`
	Payload       map[string]any `json:"payload"`
}

type Outbox struct {
	mu     sync.Mutex
	seq    int
	events []OutboxEvent
}

func (o *Outbox) EmitTripStateChanged(tripID, state string, stopCount int) OutboxEvent {
	return o.append("ev.trip.trip-state-changed.v1", tripID, "ev.trip.trip-state-changed", tripID, map[string]any{
		"tripId":    tripID,
		"state":     state,
		"stopCount": stopCount,
	})
}

func (o *Outbox) EmitArrivalObserved(tripID, evseUID string, arrivedSoC int) OutboxEvent {
	return o.append("ev.trip.arrival-observed.v1", evseUID, "ev.trip.arrival-observed", tripID, map[string]any{
		"tripId":     tripID,
		"evseUid":    evseUID,
		"arrivedSoC": arrivedSoC,
	})
}

func (o *Outbox) append(topic, key, ceType, corr string, payload map[string]any) OutboxEvent {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.seq++
	ev := OutboxEvent{
		CeID:          fmt.Sprintf("pln-%d", o.seq),
		Topic:         topic,
		PartitionKey:  key,
		CeType:        ceType,
		CeSource:      "ev-pnc-planner",
		CorrelationID: corr,
		DataClass:     "pseudonymous",
		OccurredAt:    time.Now().UTC(),
		Payload:       payload,
	}
	o.events = append(o.events, ev)
	return ev
}

func (o *Outbox) Snapshot() []OutboxEvent {
	o.mu.Lock()
	defer o.mu.Unlock()
	cp := make([]OutboxEvent, len(o.events))
	copy(cp, o.events)
	return cp
}
