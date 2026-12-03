package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/COPUR/EV_PNC_planner/internal/dag"
	"github.com/COPUR/EV_PNC_planner/internal/trip"
)

// TestSmokeEndToEndPlanLifecycle verifies the full walking-skeleton HTTP surface
// (healthz, readyz, and POST /v1/plan) together with DAG optimization and outbox emission.
func TestSmokeEndToEndPlanLifecycle(t *testing.T) {
	outbox := &trip.Outbox{}
	handler := newHandler(outbox)

	for _, tc := range []struct {
		path       string
		wantStatus string
	}{
		{path: "/healthz", wantStatus: "ok"},
		{path: "/readyz", wantStatus: "ready"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want %d", tc.path, rec.Code, http.StatusOK)
		}
		var body map[string]string
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("GET %s decode failed: %v", tc.path, err)
		}
		if body["status"] != tc.wantStatus {
			t.Fatalf("GET %s status field = %q, want %q", tc.path, body["status"], tc.wantStatus)
		}
	}

	reqPayload := PlanRequest{
		TripID:  "trip-smoke-001",
		TotalKm: 450,
		Sites: []dag.Site{
			{ID: "BOLU-1", Km: 150, PowerKW: 120, ExpectedQueue: 10},
			{ID: "DUZCE-2", Km: 220, PowerKW: 240, ExpectedQueue: 2},
			{ID: "GEREDE-3", Km: 310, PowerKW: 180, ExpectedQueue: 5},
		},
		Vehicle: dag.Vehicle{
			BatteryKWh:     80,
			ConsumptionKWh: 0.20,
			InitialSoC:     80,
			ReserveSoC:     15,
			MaxChargeSoC:   85,
			CruiseSpeedKmh: 100,
		},
	}
	raw, err := json.Marshal(reqPayload)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/plan", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/plan status = %d, want %d (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
	}

	var planResp PlanResponse
	if err := json.NewDecoder(rec.Body).Decode(&planResp); err != nil {
		t.Fatalf("decode PlanResponse: %v", err)
	}
	if planResp.TripID != reqPayload.TripID {
		t.Fatalf("trip_id = %q, want %q", planResp.TripID, reqPayload.TripID)
	}
	if planResp.EventID == "" {
		t.Fatalf("expected non-empty event_id")
	}
	if len(planResp.Plan.Stops) == 0 {
		t.Fatalf("expected at least 1 charging stop, got 0")
	}
	if planResp.Plan.TotalMinutes <= planResp.Plan.DriveMinutes {
		t.Fatalf("expected total_minutes (%.2f) > drive_minutes (%.2f)", planResp.Plan.TotalMinutes, planResp.Plan.DriveMinutes)
	}

	events := outbox.Snapshot()
	if len(events) != 1 {
		t.Fatalf("outbox events = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.CeID != planResp.EventID {
		t.Fatalf("outbox ce_id = %q, want %q", ev.CeID, planResp.EventID)
	}
	if ev.Topic != "ev.trip.trip-state-changed.v1" {
		t.Fatalf("outbox topic = %q, want ev.trip.trip-state-changed.v1", ev.Topic)
	}
	if ev.Payload["state"] != "PLANNED" {
		t.Fatalf("outbox payload state = %v, want PLANNED", ev.Payload["state"])
	}
	if ev.Payload["stopCount"] != len(planResp.Plan.Stops) {
		t.Fatalf("outbox payload stopCount = %v, want %d", ev.Payload["stopCount"], len(planResp.Plan.Stops))
	}
}

func TestSmokePlanErrorResponses(t *testing.T) {
	outbox := &trip.Outbox{}
	handler := newHandler(outbox)

	// 1) Infeasible route -> 422 Unprocessable Entity
	infeasibleReq := PlanRequest{
		TripID:  "trip-infeasible",
		TotalKm: 500,
		Sites:   []dag.Site{{ID: "FAR", Km: 300, PowerKW: 150}},
		Vehicle: dag.Vehicle{
			BatteryKWh:     40,
			ConsumptionKWh: 0.25,
			InitialSoC:     30,
			ReserveSoC:     15,
			MaxChargeSoC:   85,
			CruiseSpeedKmh: 100,
		},
	}
	raw, err := json.Marshal(infeasibleReq)
	if err != nil {
		t.Fatalf("marshal infeasible request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/plan", bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("infeasible status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}

	// 2) Malformed JSON -> 400 Bad Request
	badReq := httptest.NewRequest(http.MethodPost, "/v1/plan", bytes.NewBufferString("{bad-json"))
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("malformed status = %d, want %d", badRec.Code, http.StatusBadRequest)
	}

	if got := len(outbox.Snapshot()); got != 0 {
		t.Fatalf("expected 0 outbox events after failed requests, got %d", got)
	}
}
