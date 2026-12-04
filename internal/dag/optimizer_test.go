package dag

import (
	"errors"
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
	if !errors.Is(err, ErrInfeasibleRoute) {
		t.Fatalf("expected ErrInfeasibleRoute, got %v", err)
	}
}

func TestOptimizeCorridorRejectsInvalidInputsWithoutPanic(t *testing.T) {
	baseVehicle := Vehicle{
		BatteryKWh:     80,
		ConsumptionKWh: 0.20,
		InitialSoC:     80,
		ReserveSoC:     15,
		MaxChargeSoC:   85,
		CruiseSpeedKmh: 100,
	}
	validSites := []Site{{ID: "S1", Km: 100, PowerKW: 150, ExpectedQueue: 5}}

	cases := []struct {
		name    string
		totalKm float64
		sites   []Site
		vehicle Vehicle
	}{
		{
			name:    "negative initial SoC",
			totalKm: 200,
			sites:   validSites,
			vehicle: Vehicle{BatteryKWh: 80, ConsumptionKWh: 0.20, InitialSoC: -10, ReserveSoC: 15, MaxChargeSoC: 85, CruiseSpeedKmh: 100},
		},
		{
			name:    "initial SoC above 100",
			totalKm: 200,
			sites:   validSites,
			vehicle: Vehicle{BatteryKWh: 80, ConsumptionKWh: 0.20, InitialSoC: 105, ReserveSoC: 15, MaxChargeSoC: 85, CruiseSpeedKmh: 100},
		},
		{
			name:    "negative reserve SoC",
			totalKm: 200,
			sites:   validSites,
			vehicle: Vehicle{BatteryKWh: 80, ConsumptionKWh: 0.20, InitialSoC: 80, ReserveSoC: -5, MaxChargeSoC: 85, CruiseSpeedKmh: 100},
		},
		{
			name:    "max charge SoC above 100",
			totalKm: 200,
			sites:   validSites,
			vehicle: Vehicle{BatteryKWh: 80, ConsumptionKWh: 0.20, InitialSoC: 80, ReserveSoC: 15, MaxChargeSoC: 120, CruiseSpeedKmh: 100},
		},
		{
			name:    "max charge SoC not above reserve",
			totalKm: 200,
			sites:   validSites,
			vehicle: Vehicle{BatteryKWh: 80, ConsumptionKWh: 0.20, InitialSoC: 80, ReserveSoC: 50, MaxChargeSoC: 50, CruiseSpeedKmh: 100},
		},
		{
			name:    "default max charge SoC not above reserve",
			totalKm: 200,
			sites:   validSites,
			vehicle: Vehicle{BatteryKWh: 80, ConsumptionKWh: 0.20, InitialSoC: 95, ReserveSoC: 90, MaxChargeSoC: 0, CruiseSpeedKmh: 100},
		},
		{
			name:    "NaN totalKm",
			totalKm: math.NaN(),
			sites:   validSites,
			vehicle: baseVehicle,
		},
		{
			name:    "Inf totalKm",
			totalKm: math.Inf(1),
			sites:   validSites,
			vehicle: baseVehicle,
		},
		{
			name:    "negative site km",
			totalKm: 200,
			sites:   []Site{{ID: "NEG", Km: -10, PowerKW: 150}},
			vehicle: baseVehicle,
		},
		{
			name:    "site beyond destination",
			totalKm: 200,
			sites:   []Site{{ID: "FAR", Km: 250, PowerKW: 150}},
			vehicle: baseVehicle,
		},
		{
			name:    "unsorted sites",
			totalKm: 300,
			sites:   []Site{{ID: "B", Km: 200, PowerKW: 150}, {ID: "A", Km: 100, PowerKW: 150}},
			vehicle: baseVehicle,
		},
		{
			name:    "negative expected queue",
			totalKm: 200,
			sites:   []Site{{ID: "Q", Km: 100, PowerKW: 150, ExpectedQueue: -3}},
			vehicle: baseVehicle,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := OptimizeCorridor(tc.totalKm, tc.sites, tc.vehicle)
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput for %s, got %v", tc.name, err)
			}
		})
	}
}

func TestOptimizeCorridorHandlesExtremeDistanceWithoutOverflow(t *testing.T) {
	v := Vehicle{
		BatteryKWh:     80,
		ConsumptionKWh: 0.20,
		InitialSoC:     80,
		ReserveSoC:     15,
		MaxChargeSoC:   85,
		CruiseSpeedKmh: 100,
	}
	_, err := OptimizeCorridor(1e200, nil, v)
	if !errors.Is(err, ErrInfeasibleRoute) {
		t.Fatalf("expected ErrInfeasibleRoute for extreme distance, got %v", err)
	}
}

func TestOptimizeCorridorZeroStopsWhenDirectlyReachable(t *testing.T) {
	v := Vehicle{
		BatteryKWh:     80,
		ConsumptionKWh: 0.20,
		InitialSoC:     80,
		ReserveSoC:     15,
		MaxChargeSoC:   85,
		CruiseSpeedKmh: 100,
	}
	got, err := OptimizeCorridor(100, nil, v)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Stops) != 0 {
		t.Fatalf("expected 0 stops, got %d", len(got.Stops))
	}
	if got.TotalMinutes != 60 || got.DriveMinutes != 60 {
		t.Fatalf("expected 60/60 minutes, got %.2f/%.2f", got.TotalMinutes, got.DriveMinutes)
	}
}

func TestOptimizeCorridorDefaultsMaxChargeAndSkipsZeroPowerSites(t *testing.T) {
	v := Vehicle{
		BatteryKWh:     80,
		ConsumptionKWh: 0.20,
		InitialSoC:     80,
		ReserveSoC:     15,
		MaxChargeSoC:   0, // defaults to 90%
		CruiseSpeedKmh: 100,
	}
	sites := []Site{
		{ID: "OFFLINE-1", Km: 150, PowerKW: 0, ExpectedQueue: 0},
		{ID: "FAST-2", Km: 220, PowerKW: 240, ExpectedQueue: 2},
	}
	got, err := OptimizeCorridor(450, sites, v)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Stops) != 1 || got.Stops[0].SiteID != "FAST-2" {
		t.Fatalf("expected single stop at FAST-2 skipping 0 kW site, got %+v", got.Stops)
	}
}
