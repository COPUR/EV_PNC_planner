package trip

import (
	"fmt"
	"maps"
	"sync"
	"time"
)

const defaultMaxOutboxEvents = 10000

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

// Outbox is a bounded, thread-safe in-memory CloudEvents outbox for the walking skeleton.
type Outbox struct {
	mu        sync.Mutex
	seq       int
	maxEvents int
	events    []OutboxEvent
}

// NewOutbox returns an Outbox retaining at most maxEvents records (or defaultMaxOutboxEvents if <= 0).
func NewOutbox(maxEvents int) *Outbox {
	return &Outbox{maxEvents: maxEvents}
}

func (o *Outbox) limit() int {
	if o.maxEvents > 0 {
		return o.maxEvents
	}
	return defaultMaxOutboxEvents
}

func cloneEvent(ev OutboxEvent) OutboxEvent {
	ev.Payload = maps.Clone(ev.Payload)
	return ev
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
		Payload:       maps.Clone(payload),
	}
	limit := o.limit()
	if len(o.events) >= limit {
		drop := len(o.events) - limit + 1
		copy(o.events, o.events[drop:])
		clear(o.events[len(o.events)-drop:])
		o.events = o.events[:len(o.events)-drop]
	}
	o.events = append(o.events, ev)
	return cloneEvent(ev)
}

func (o *Outbox) Snapshot() []OutboxEvent {
	o.mu.Lock()
	defer o.mu.Unlock()
	cp := make([]OutboxEvent, len(o.events))
	for i, ev := range o.events {
		cp[i] = cloneEvent(ev)
	}
	return cp
}
