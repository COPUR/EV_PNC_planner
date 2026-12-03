package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/COPUR/EV_PNC_planner/internal/dag"
	"github.com/COPUR/EV_PNC_planner/internal/trip"
)

const maxPlanBodyBytes = 1 << 20 // 1 MiB

// PlanRequest is the HTTP payload for POST /v1/plan.
type PlanRequest struct {
	TripID  string      `json:"trip_id"`
	TotalKm float64     `json:"total_km"`
	Sites   []dag.Site  `json:"sites"`
	Vehicle dag.Vehicle `json:"vehicle"`
}

// PlanResponse is the HTTP response for POST /v1/plan.
type PlanResponse struct {
	TripID  string         `json:"trip_id"`
	Plan    dag.PlanResult `json:"plan"`
	EventID string         `json:"event_id"`
}

type errorResponse struct {
	Error string `json:"error"`
}

func newHandler(outbox *trip.Outbox) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("POST /v1/plan", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxPlanBodyBytes)
		defer r.Body.Close()

		var req PlanRequest
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request payload"})
			return
		}

		res, err := dag.OptimizeCorridor(req.TotalKm, req.Sites, req.Vehicle)
		if err != nil {
			if errors.Is(err, dag.ErrInfeasibleRoute) {
				writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
				return
			}
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}

		tripID := req.TripID
		if tripID == "" {
			tripID = "trip-anonymous"
		}
		ev := outbox.EmitTripStateChanged(tripID, "PLANNED", len(res.Stops))
		writeJSON(w, http.StatusOK, PlanResponse{
			TripID:  tripID,
			Plan:    res,
			EventID: ev.CeID,
		})
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	outbox := &trip.Outbox{}
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           newHandler(outbox),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		log.Printf("plannerd listening on %s", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			log.Fatalf("plannerd failed: %v", err)
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("plannerd shutdown error: %v", err)
		}
	}
}
