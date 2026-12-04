package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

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
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("GET %s X-Content-Type-Options = %q, want nosniff", tc.path, got)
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

	// 3) Trailing JSON garbage -> 400 Bad Request
	trailingBody := string(raw) + `{"extra":true}`
	trailingReq := httptest.NewRequest(http.MethodPost, "/v1/plan", strings.NewReader(trailingBody))
	trailingRec := httptest.NewRecorder()
	handler.ServeHTTP(trailingRec, trailingReq)
	if trailingRec.Code != http.StatusBadRequest {
		t.Fatalf("trailing JSON status = %d, want %d", trailingRec.Code, http.StatusBadRequest)
	}

	// 4) Out-of-range SoC -> 400 Bad Request (must not panic)
	invalidSoCReq := PlanRequest{
		TripID:  "trip-bad-soc",
		TotalKm: 200,
		Vehicle: dag.Vehicle{
			BatteryKWh:     80,
			ConsumptionKWh: 0.20,
			InitialSoC:     150,
			ReserveSoC:     -10,
			MaxChargeSoC:   85,
			CruiseSpeedKmh: 100,
		},
	}
	invalidSoCRaw, err := json.Marshal(invalidSoCReq)
	if err != nil {
		t.Fatalf("marshal invalid SoC request: %v", err)
	}
	socReq := httptest.NewRequest(http.MethodPost, "/v1/plan", bytes.NewReader(invalidSoCRaw))
	socRec := httptest.NewRecorder()
	handler.ServeHTTP(socRec, socReq)
	if socRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid SoC status = %d, want %d", socRec.Code, http.StatusBadRequest)
	}

	// 5) Too many candidate sites -> 400 Bad Request
	manySites := make([]dag.Site, maxPlanSites+1)
	for i := range manySites {
		manySites[i] = dag.Site{ID: "S", Km: float64(i), PowerKW: 150}
	}
	manyReqPayload := PlanRequest{
		TripID:  "trip-too-many-sites",
		TotalKm: 1000,
		Sites:   manySites,
		Vehicle: dag.Vehicle{
			BatteryKWh:     80,
			ConsumptionKWh: 0.20,
			InitialSoC:     80,
			ReserveSoC:     15,
			MaxChargeSoC:   85,
			CruiseSpeedKmh: 100,
		},
	}
	manyRaw, err := json.Marshal(manyReqPayload)
	if err != nil {
		t.Fatalf("marshal many sites request: %v", err)
	}
	manyReq := httptest.NewRequest(http.MethodPost, "/v1/plan", bytes.NewReader(manyRaw))
	manyRec := httptest.NewRecorder()
	handler.ServeHTTP(manyRec, manyReq)
	if manyRec.Code != http.StatusBadRequest {
		t.Fatalf("too many sites status = %d, want %d", manyRec.Code, http.StatusBadRequest)
	}

	// 6) Oversized payload -> 413 Request Entity Too Large
	oversized := `{"trip_id":"` + strings.Repeat("a", maxPlanBodyBytes+64) + `"}`
	largeReq := httptest.NewRequest(http.MethodPost, "/v1/plan", strings.NewReader(oversized))
	largeRec := httptest.NewRecorder()
	handler.ServeHTTP(largeRec, largeReq)
	if largeRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want %d", largeRec.Code, http.StatusRequestEntityTooLarge)
	}

	// 7) Control character in trip_id -> 400 Bad Request
	ctrlReq := httptest.NewRequest(http.MethodPost, "/v1/plan", strings.NewReader(`{"trip_id":"bad\nid","total_km":100,"vehicle":{"battery_kwh":80,"consumption_kwh_per_km":0.2,"initial_soc_pct":80,"reserve_soc_pct":15,"max_charge_soc_pct":85,"cruise_speed_kmh":100}}`))
	ctrlRec := httptest.NewRecorder()
	handler.ServeHTTP(ctrlRec, ctrlReq)
	if ctrlRec.Code != http.StatusBadRequest {
		t.Fatalf("control char trip_id status = %d, want %d", ctrlRec.Code, http.StatusBadRequest)
	}

	if got := len(outbox.Snapshot()); got != 0 {
		t.Fatalf("expected 0 outbox events after failed requests, got %d", got)
	}
}

func TestResolveListenAddr(t *testing.T) {
	addr, err := resolveListenAddr("")
	if err != nil || addr != ":8080" {
		t.Fatalf("default addr = (%q, %v), want (:8080, nil)", addr, err)
	}
	addr, err = resolveListenAddr("9090")
	if err != nil || addr != ":9090" {
		t.Fatalf("custom addr = (%q, %v), want (:9090, nil)", addr, err)
	}
	for _, bad := range []string{"0", "65536", "-1", "abc", "0.0.0.0:8080"} {
		if _, err := resolveListenAddr(bad); err == nil {
			t.Fatalf("expected error for invalid PORT %q", bad)
		}
	}
}

func TestSanitizeTripID(t *testing.T) {
	id, err := sanitizeTripID("   ")
	if err != nil || id != "trip-anonymous" {
		t.Fatalf("blank trip_id = (%q, %v), want (trip-anonymous, nil)", id, err)
	}
	id, err = sanitizeTripID("  trip-42  ")
	if err != nil || id != "trip-42" {
		t.Fatalf("trimmed trip_id = (%q, %v), want (trip-42, nil)", id, err)
	}
	if _, err := sanitizeTripID(strings.Repeat("x", maxTripIDLen+1)); err == nil {
		t.Fatalf("expected error for trip_id exceeding max length")
	}
	for _, bad := range []string{"bad\nid", "bad\x7fid", "bad\u0085id"} {
		if _, err := sanitizeTripID(bad); err == nil {
			t.Fatalf("expected error for control char trip_id %q", bad)
		}
	}
}

func TestNewHandlerWithNilOutbox(t *testing.T) {
	handler := newHandler(nil)
	body := `{"total_km":100,"vehicle":{"battery_kwh":80,"consumption_kwh_per_km":0.2,"initial_soc_pct":80,"reserve_soc_pct":15,"max_charge_soc_pct":85,"cruise_speed_kmh":100}}`
	req := httptest.NewRequest(http.MethodPost, "/v1/plan", strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/plan with nil outbox status = %d, want %d", rec.Code, http.StatusOK)
	}
	var resp PlanResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.TripID != "trip-anonymous" {
		t.Fatalf("trip_id = %q, want trip-anonymous", resp.TripID)
	}
}

func TestWriteJSONMarshalFailure(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, map[string]any{"bad": make(chan int)})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if !strings.Contains(rec.Body.String(), "internal server error") {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

type failingResponseWriter struct {
	header http.Header
	code   int
}

func (f *failingResponseWriter) Header() http.Header  { return f.header }
func (f *failingResponseWriter) WriteHeader(code int) { f.code = code }
func (f *failingResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("simulated write failure")
}

func TestWriteJSONHandlesWriteError(t *testing.T) {
	fw := &failingResponseWriter{header: make(http.Header)}
	writeJSON(fw, http.StatusOK, map[string]string{"status": "ok"})
	if fw.code != http.StatusOK {
		t.Fatalf("status code = %d, want %d", fw.code, http.StatusOK)
	}
}

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		conns:  make(chan net.Conn),
		closed: make(chan struct{}),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr("plannerd-pipe") }

func (l *pipeListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	server, client := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.closed:
		server.Close()
		client.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		server.Close()
		client.Close()
		return nil, ctx.Err()
	}
}

func TestSmokeLiveHTTPServerLifecycle(t *testing.T) {
	ln := newPipeListener()
	outbox := trip.NewOutbox(10)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, ln, outbox)
	}()

	transport := &http.Transport{DialContext: ln.DialContext}
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()

	resp, err := client.Get("http://plannerd.local/healthz")
	if err != nil {
		t.Fatalf("GET /healthz failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	readyResp, err := client.Get("http://plannerd.local/readyz")
	if err != nil {
		t.Fatalf("GET /readyz failed: %v", err)
	}
	readyResp.Body.Close()
	if readyResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /readyz status = %d, want %d", readyResp.StatusCode, http.StatusOK)
	}

	planBody := `{"trip_id":"trip-live-1","total_km":100,"vehicle":{"battery_kwh":80,"consumption_kwh_per_km":0.2,"initial_soc_pct":80,"reserve_soc_pct":15,"max_charge_soc_pct":85,"cruise_speed_kmh":100}}`
	postResp, err := client.Post("http://plannerd.local/v1/plan", "application/json", strings.NewReader(planBody))
	if err != nil {
		t.Fatalf("POST /v1/plan failed: %v", err)
	}
	defer postResp.Body.Close()
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/plan status = %d, want %d", postResp.StatusCode, http.StatusOK)
	}
	if got := len(outbox.Snapshot()); got != 1 {
		t.Fatalf("outbox events = %d, want 1", got)
	}

	client.CloseIdleConnections()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve returned error on graceful shutdown: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for graceful shutdown")
	}
}

type errListener struct {
	err error
}

func (l errListener) Accept() (net.Conn, error) { return nil, l.err }
func (l errListener) Close() error              { return nil }
func (l errListener) Addr() net.Addr            { return pipeAddr("err-pipe") }

func TestServePropagatesListenerError(t *testing.T) {
	want := errors.New("accept failed")
	err := serve(context.Background(), errListener{err: want}, nil)
	if !errors.Is(err, want) {
		t.Fatalf("serve error = %v, want %v", err, want)
	}
}

func TestRunRejectsInvalidPort(t *testing.T) {
	if err := run(context.Background(), "not-a-port", nil); err == nil {
		t.Fatalf("expected error for invalid PORT")
	}
}
