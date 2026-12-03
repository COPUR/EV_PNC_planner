package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/COPUR/EV_PNC_planner/internal/dag"
	"github.com/COPUR/EV_PNC_planner/internal/trip"
)

const (
	maxPlanBodyBytes = 1 << 20 // 1 MiB
	maxPlanSites     = 256
	maxTripIDLen     = 128
)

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

func sanitizeTripID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "trip-anonymous", nil
	}
	if len(id) > maxTripIDLen {
		return "", errors.New("invalid trip_id")
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("invalid trip_id")
		}
	}
	return id, nil
}

func resolveListenAddr(portEnv string) (string, error) {
	portStr := strings.TrimSpace(portEnv)
	if portStr == "" {
		portStr = "8080"
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("invalid PORT %q: must be between 1 and 65535", portStr)
	}
	return ":" + strconv.Itoa(port), nil
}

func newHandler(outbox *trip.Outbox) http.Handler {
	if outbox == nil {
		outbox = &trip.Outbox{}
	}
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
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "request payload too large"})
				return
			}
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request payload"})
			return
		}
		if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request payload"})
			return
		}

		if len(req.Sites) > maxPlanSites {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "too many candidate sites"})
			return
		}

		tripID, err := sanitizeTripID(req.TripID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}

		res, err := dag.OptimizeCorridor(req.TotalKm, req.Sites, req.Vehicle)
		if err != nil {
			switch {
			case errors.Is(err, dag.ErrInfeasibleRoute):
				writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
			case errors.Is(err, dag.ErrInvalidInput):
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			default:
				writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal planning error"})
			}
			return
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
	data, err := json.Marshal(payload)
	if err != nil {
		log.Printf("plannerd marshal response failed: %v", err)
		status = http.StatusInternalServerError
		data = []byte(`{"error":"internal server error"}`)
	}
	data = append(data, '\n')
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if _, err := w.Write(data); err != nil {
		log.Printf("plannerd write response failed: %v", err)
	}
}

func main() {
	addr, err := resolveListenAddr(os.Getenv("PORT"))
	if err != nil {
		log.Fatalf("plannerd configuration error: %v", err)
	}

	outbox := &trip.Outbox{}
	srv := &http.Server{
		Addr:              addr,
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
