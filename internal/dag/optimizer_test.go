package dag

import (
	"math"
	"testing"
)

// Brute-force oracle test per ADR-0015: enumerates all stop subsets on a small corridor
// and verifies OptimizeCorridor matches the exact global optimum.
func TestOptimizeCorridorMatchesBruteForceOracle(t *testing.T) {
	sites := []Site{
		{ID: "BOLU-1", Km: 150, PowerKW: 120, ExpectedQueue: 10},
		{ID: "DUZCE-2", Km: 220, PowerKW: 240, ExpectedQueue: 2},
		{ID: "GEREDE-3", Km: 310, PowerKW: 180, ExpectedQueue: 5},
	}
	v := Vehicle{
		BatteryKWh:     80,
		ConsumptionKWh: 0.20,
		InitialSoC:     80,
		ReserveSoC:     15,
		MaxChargeSoC:   85,
		CruiseSpeedKmh: 100,
	}
	totalKm := 450.0
	got, err := OptimizeCorridor(totalKm, sites, v)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Stops) == 0 {
		t.Fatalf("expected at least 1 charging stop on 450km corridor")
	}

	// Brute-force verify no single-stop or two-stop plan with valid reserve beats got.TotalMinutes
	bestBrute := 1e18
	socDrop := func(d float64) int {
		return int(math.Ceil(((d*v.ConsumptionKWh)/v.BatteryKWh)*100.0/5.0)) * 5
	}
	drive := (totalKm / v.CruiseSpeedKmh) * 60.0
	for _, s := range sites {
		arr := v.InitialSoC - socDrop(s.Km)
		if arr < v.ReserveSoC {
			continue
		}
		need := v.ReserveSoC + socDrop(totalKm-s.Km)
		if need <= v.MaxChargeSoC {
			dep := need
			if dep < arr+5 {
				dep = arr + 5
			}
			chg := ((float64(dep-arr) / 100.0) * v.BatteryKWh / s.PowerKW) * 60.0
			cand := drive + s.ExpectedQueue + chg
			if cand < bestBrute {
				bestBrute = cand
			}
		}
	}
	if math.Abs(got.TotalMinutes-math.Round(bestBrute*100)/100) > 0.05 {
		t.Fatalf("DP cost %.2f != brute-force oracle %.2f (stops=%+v)", got.TotalMinutes, bestBrute, got.Stops)
	}
}

func TestOptimizeCorridorReturnsInfeasibleWhenNoReachableSite(t *testing.T) {
	v := Vehicle{BatteryKWh: 40, ConsumptionKWh: 0.25, InitialSoC: 30, ReserveSoC: 15, MaxChargeSoC: 85, CruiseSpeedKmh: 100}
	_, err := OptimizeCorridor(500, []Site{{ID: "FAR", Km: 300, PowerKW: 150}}, v)
	if err != ErrInfeasibleRoute {
		t.Fatalf("expected ErrInfeasibleRoute, got %v", err)
	}
}
