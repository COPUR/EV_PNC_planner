package dag

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"
)

const (
	corridor500km  = 500.0
	replanP95SLA   = time.Second
	corridorSitesN = 40
	socBucketStep  = 5
)

type vehicleFamily struct {
	Name    string
	Vehicle Vehicle
}

type replanScenario struct {
	Name             string
	Sites            []Site
	Vehicle          Vehicle
	OfflineIDs       map[string]bool
	MaxExpectedTotal float64 // optional upper bound (0 means unset)
	Description      string
}

// fiveVehicleFamilies models five distinct EV segments for X-10 / PLN-03
// 500 km corridor re-plan benchmarking.
func fiveVehicleFamilies() []vehicleFamily {
	return []vehicleFamily{
		{
			Name: "compact-city",
			Vehicle: Vehicle{
				BatteryKWh:     45,
				ConsumptionKWh: 0.16,
				InitialSoC:     80,
				ReserveSoC:     15,
				MaxChargeSoC:   85,
				CruiseSpeedKmh: 95,
			},
		},
		{
			Name: "midsize-sedan",
			Vehicle: Vehicle{
				BatteryKWh:     68,
				ConsumptionKWh: 0.17,
				InitialSoC:     80,
				ReserveSoC:     15,
				MaxChargeSoC:   85,
				CruiseSpeedKmh: 110,
			},
		},
		{
			Name: "family-suv",
			Vehicle: Vehicle{
				BatteryKWh:     82,
				ConsumptionKWh: 0.21,
				InitialSoC:     80,
				ReserveSoC:     15,
				MaxChargeSoC:   85,
				CruiseSpeedKmh: 110,
			},
		},
		{
			Name: "long-range-touring",
			Vehicle: Vehicle{
				BatteryKWh:     100,
				ConsumptionKWh: 0.20,
				InitialSoC:     80,
				ReserveSoC:     15,
				MaxChargeSoC:   85,
				CruiseSpeedKmh: 120,
			},
		},
		{
			Name: "light-commercial-van",
			Vehicle: Vehicle{
				BatteryKWh:     75,
				ConsumptionKWh: 0.27,
				InitialSoC:     80,
				ReserveSoC:     20,
				MaxChargeSoC:   85,
				CruiseSpeedKmh: 90,
			},
		},
	}
}

// corridor500kmSites builds a deterministic 500 km highway corridor with 40
// fast-charging sites (12 km spacing from km 16 to km 484) and varied DC power
// and queue profiles.
func corridor500kmSites() []Site {
	powers := []float64{120, 180, 240, 300, 150, 350, 180, 250}
	queues := []float64{2, 6, 1, 8, 4, 0, 5, 3}
	sites := make([]Site, corridorSitesN)
	for i := 0; i < corridorSitesN; i++ {
		sites[i] = Site{
			ID:            fmt.Sprintf("CORR-500-%02d", i+1),
			Km:            float64(16 + i*12),
			PowerKW:       powers[i%len(powers)],
			ExpectedQueue: queues[i%len(queues)],
		}
	}
	return sites
}

func cloneSites(src []Site) []Site {
	dst := make([]Site, len(src))
	copy(dst, src)
	return dst
}

func expectedSoCDrop(distKm float64, v Vehicle) int {
	kwh := distKm * v.ConsumptionKWh
	pct := (kwh / v.BatteryKWh) * 100.0
	return int(math.Ceil(pct/float64(socBucketStep))) * socBucketStep
}

// buildReplanScenarios computes a baseline 500 km plan for the vehicle family
// and derives four single-lever live re-plan perturbations (per X-10: one lever
// per run from defaults) from the chosen stops.
func buildReplanScenarios(tb testing.TB, baseSites []Site, fam vehicleFamily) []replanScenario {
	tb.Helper()

	basePlan, err := OptimizeCorridor(corridor500km, baseSites, fam.Vehicle)
	if err != nil {
		tb.Fatalf("baseline 500 km plan failed for %s: %v", fam.Name, err)
	}
	if len(basePlan.Stops) == 0 {
		tb.Fatalf("baseline 500 km plan for %s returned 0 stops", fam.Name)
	}

	chosen := make(map[string]bool, len(basePlan.Stops))
	for _, st := range basePlan.Stops {
		chosen[st.SiteID] = true
	}

	// Lever 1: Charger outage at all stops selected in the baseline plan.
	outageSites := cloneSites(baseSites)
	for i := range outageSites {
		if chosen[outageSites[i].ID] {
			outageSites[i].PowerKW = 0
		}
	}

	// Lever 2: Queue surge (+35 min) at the baseline stops.
	const queueSurgeMin = 35.0
	surgeSites := cloneSites(baseSites)
	for i := range surgeSites {
		if chosen[surgeSites[i].ID] {
			surgeSites[i].ExpectedQueue += queueSurgeMin
		}
	}
	// Keeping the old baseline stops under surge would cost basePlan.TotalMinutes + 35*len(stops).
	surgeUpperBound := basePlan.TotalMinutes + queueSurgeMin*float64(len(basePlan.Stops)) + 0.05

	// Lever 3: Adverse headwind/cold shift (+12% consumption only).
	headwindVehicle := fam.Vehicle
	headwindVehicle.ConsumptionKWh = fam.Vehicle.ConsumptionKWh * 1.12

	// Lever 4: Reduced starting SoC (-15% initial SoC only).
	lowSoCVehicle := fam.Vehicle
	lowSoCVehicle.InitialSoC = fam.Vehicle.InitialSoC - 15

	return []replanScenario{
		{
			Name:        "charger-outage",
			Sites:       outageSites,
			Vehicle:     fam.Vehicle,
			OfflineIDs:  chosen,
			Description: "baseline stops offline (PowerKW=0)",
		},
		{
			Name:             "queue-surge",
			Sites:            surgeSites,
			Vehicle:          fam.Vehicle,
			MaxExpectedTotal: surgeUpperBound,
			Description:      "+35 min queue surge on baseline stops",
		},
		{
			Name:        "headwind-consumption",
			Sites:       cloneSites(baseSites),
			Vehicle:     headwindVehicle,
			Description: "+12% energy consumption (single lever)",
		},
		{
			Name:        "low-initial-soc",
			Sites:       cloneSites(baseSites),
			Vehicle:     lowSoCVehicle,
			Description: "-15% initial SoC (single lever)",
		},
	}
}

func assertReplanValid(t *testing.T, family string, sc replanScenario, res PlanResult) {
	t.Helper()

	if len(res.Stops) == 0 {
		t.Fatalf("%s/%s: expected at least 1 charging stop on 500 km corridor", family, sc.Name)
	}
	expectedDrive := math.Round((corridor500km/sc.Vehicle.CruiseSpeedKmh)*60.0*100) / 100
	if math.Abs(res.DriveMinutes-expectedDrive) > 0.02 {
		t.Fatalf("%s/%s: drive minutes %.2f != expected %.2f", family, sc.Name, res.DriveMinutes, expectedDrive)
	}
	if res.TotalMinutes < res.DriveMinutes {
		t.Fatalf("%s/%s: total minutes %.2f < drive minutes %.2f", family, sc.Name, res.TotalMinutes, res.DriveMinutes)
	}
	if sc.MaxExpectedTotal > 0 && res.TotalMinutes > sc.MaxExpectedTotal {
		t.Fatalf("%s/%s: total minutes %.2f exceeded upper bound %.2f", family, sc.Name, res.TotalMinutes, sc.MaxExpectedTotal)
	}

	siteByID := make(map[string]Site, len(sc.Sites))
	for _, s := range sc.Sites {
		siteByID[s.ID] = s
	}

	maxChargeSoC := sc.Vehicle.MaxChargeSoC
	if maxChargeSoC <= sc.Vehicle.ReserveSoC || maxChargeSoC > 100 {
		maxChargeSoC = 90
	}

	prevKm := 0.0
	prevSoC := (sc.Vehicle.InitialSoC / socBucketStep) * socBucketStep
	var sumOverhead float64

	for _, st := range res.Stops {
		if st.Km <= prevKm || st.Km >= corridor500km {
			t.Fatalf("%s/%s: invalid stop km %.1f (prev %.1f)", family, sc.Name, st.Km, prevKm)
		}
		if sc.OfflineIDs[st.SiteID] {
			t.Fatalf("%s/%s: re-plan routed through offline site %s", family, sc.Name, st.SiteID)
		}
		site, ok := siteByID[st.SiteID]
		if !ok || site.PowerKW <= 0 {
			t.Fatalf("%s/%s: stop %s missing or unavailable (power=%.1f)", family, sc.Name, st.SiteID, site.PowerKW)
		}

		wantArriveSoC := prevSoC - expectedSoCDrop(st.Km-prevKm, sc.Vehicle)
		if st.ArriveSoC != wantArriveSoC {
			t.Fatalf("%s/%s: stop %s arrive SoC %d != expected %d (from km %.1f SoC %d)",
				family, sc.Name, st.SiteID, st.ArriveSoC, wantArriveSoC, prevKm, prevSoC)
		}
		if st.ArriveSoC < sc.Vehicle.ReserveSoC {
			t.Fatalf("%s/%s: stop %s arrive SoC %d < reserve %d", family, sc.Name, st.SiteID, st.ArriveSoC, sc.Vehicle.ReserveSoC)
		}
		if st.DepartSoC <= st.ArriveSoC || st.DepartSoC > maxChargeSoC {
			t.Fatalf("%s/%s: stop %s invalid depart SoC %d (arrive %d, max %d)",
				family, sc.Name, st.SiteID, st.DepartSoC, st.ArriveSoC, maxChargeSoC)
		}

		wantChargeMin := ((float64(st.DepartSoC-st.ArriveSoC) / 100.0) * sc.Vehicle.BatteryKWh / site.PowerKW) * 60.0
		if math.Abs(st.ChargeMinutes-wantChargeMin) > 0.02 {
			t.Fatalf("%s/%s: stop %s charge minutes %.3f != expected %.3f",
				family, sc.Name, st.SiteID, st.ChargeMinutes, wantChargeMin)
		}
		if math.Abs(st.QueueMinutes-site.ExpectedQueue) > 1e-9 {
			t.Fatalf("%s/%s: stop %s queue minutes %.2f != site queue %.2f",
				family, sc.Name, st.SiteID, st.QueueMinutes, site.ExpectedQueue)
		}

		sumOverhead += st.ChargeMinutes + st.QueueMinutes
		prevKm = st.Km
		prevSoC = st.DepartSoC
	}

	// Verify final leg from last charging stop to the 500 km destination preserves reserve SoC.
	finalSoC := prevSoC - expectedSoCDrop(corridor500km-prevKm, sc.Vehicle)
	if finalSoC < sc.Vehicle.ReserveSoC {
		t.Fatalf("%s/%s: destination arrival SoC %d < reserve %d (last stop km %.1f depart %d)",
			family, sc.Name, finalSoC, sc.Vehicle.ReserveSoC, prevKm, prevSoC)
	}

	rawDrive := (corridor500km / sc.Vehicle.CruiseSpeedKmh) * 60.0
	wantTotal := math.Round((rawDrive+sumOverhead)*100) / 100
	if math.Abs(res.TotalMinutes-wantTotal) > 0.02 {
		t.Fatalf("%s/%s: total minutes %.2f != drive+overhead %.2f", family, sc.Name, res.TotalMinutes, wantTotal)
	}
}

func percentileDuration(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil((p/100.0)*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func durationMs(d time.Duration) float64 {
	return float64(d.Nanoseconds()) / 1e6
}

// TestPercentileDuration verifies nearest-rank percentile computation and edge clamping.
func TestPercentileDuration(t *testing.T) {
	if got := percentileDuration(nil, 95); got != 0 {
		t.Fatalf("empty slice: got %v, want 0", got)
	}
	single := []time.Duration{5 * time.Millisecond}
	if got := percentileDuration(single, 95); got != 5*time.Millisecond {
		t.Fatalf("single element: got %v, want 5ms", got)
	}

	samples := make([]time.Duration, 100)
	for i := range samples {
		samples[i] = time.Duration(i+1) * time.Millisecond
	}
	cases := []struct {
		p    float64
		want time.Duration
	}{
		{p: 0, want: 1 * time.Millisecond},
		{p: -10, want: 1 * time.Millisecond},
		{p: 50, want: 50 * time.Millisecond},
		{p: 95, want: 95 * time.Millisecond},
		{p: 99, want: 99 * time.Millisecond},
		{p: 100, want: 100 * time.Millisecond},
		{p: 150, want: 100 * time.Millisecond},
	}
	for _, tc := range cases {
		if got := percentileDuration(samples, tc.p); got != tc.want {
			t.Errorf("percentileDuration(1..100ms, %.1f) = %v, want %v", tc.p, got, tc.want)
		}
	}
}

// TestOptimizeCorridorBoundaryAndDefaultCases covers validation errors, default
// MaxChargeSoC fallback, and out-of-order/past-destination sites so optimizer
// edge behavior is explicitly verified alongside the 500 km benchmark suite.
func TestOptimizeCorridorBoundaryAndDefaultCases(t *testing.T) {
	baseSites := corridor500kmSites()
	validVehicle := fiveVehicleFamilies()[1].Vehicle

	invalidCases := []struct {
		name    string
		totalKm float64
		vehicle Vehicle
	}{
		{name: "non-positive-distance", totalKm: 0, vehicle: validVehicle},
		{name: "negative-distance", totalKm: -10, vehicle: validVehicle},
		{name: "non-positive-battery", totalKm: 500, vehicle: Vehicle{BatteryKWh: 0, ConsumptionKWh: 0.17, InitialSoC: 80, ReserveSoC: 15, MaxChargeSoC: 85, CruiseSpeedKmh: 100}},
		{name: "non-positive-consumption", totalKm: 500, vehicle: Vehicle{BatteryKWh: 68, ConsumptionKWh: 0, InitialSoC: 80, ReserveSoC: 15, MaxChargeSoC: 85, CruiseSpeedKmh: 100}},
		{name: "non-positive-speed", totalKm: 500, vehicle: Vehicle{BatteryKWh: 68, ConsumptionKWh: 0.17, InitialSoC: 80, ReserveSoC: 15, MaxChargeSoC: 85, CruiseSpeedKmh: 0}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := OptimizeCorridor(tc.totalKm, baseSites, tc.vehicle); err == nil {
				t.Fatalf("%s: expected validation error, got nil", tc.name)
			}
		})
	}

	t.Run("default-max-charge-soc-when-unset-or-above-100", func(t *testing.T) {
		for _, badMax := range []int{0, 15, 110} {
			v := validVehicle
			v.MaxChargeSoC = badMax
			res, err := OptimizeCorridor(corridor500km, baseSites, v)
			if err != nil {
				t.Fatalf("MaxChargeSoC=%d: unexpected error: %v", badMax, err)
			}
			if len(res.Stops) == 0 {
				t.Fatalf("MaxChargeSoC=%d: expected charging stops", badMax)
			}
			for _, st := range res.Stops {
				if st.DepartSoC > 90 {
					t.Fatalf("MaxChargeSoC=%d: depart SoC %d exceeded fallback 90%%", badMax, st.DepartSoC)
				}
			}
		}
	})

	t.Run("ignores-backward-and-beyond-destination-sites", func(t *testing.T) {
		sites := []Site{
			{ID: "S-180", Km: 180, PowerKW: 240, ExpectedQueue: 2},
			{ID: "S-BACKWARD-120", Km: 120, PowerKW: 350, ExpectedQueue: 0},
			{ID: "S-320", Km: 320, PowerKW: 240, ExpectedQueue: 2},
			{ID: "S-PAST-550", Km: 550, PowerKW: 350, ExpectedQueue: 0},
		}
		res, err := OptimizeCorridor(corridor500km, sites, validVehicle)
		if err != nil {
			t.Fatalf("unexpected error with unsorted/past sites: %v", err)
		}
		prevKm := 0.0
		for _, st := range res.Stops {
			if st.SiteID == "S-PAST-550" || st.Km >= corridor500km || st.Km <= prevKm {
				t.Fatalf("selected invalid stop %+v (prevKm=%.1f)", st, prevKm)
			}
			prevKm = st.Km
		}
	})
}

// TestReplan500kmFiveFamiliesP95WithinSLA verifies correctness and enforces the
// PLN-03 / X-10 latency SLO (p95 <= 1 s) across all 5 EV families on a 500 km
// corridor under single-lever live re-plan perturbations.
func TestReplan500kmFiveFamiliesP95WithinSLA(t *testing.T) {
	const iterationsPerScenario = 30

	baseSites := corridor500kmSites()
	families := fiveVehicleFamilies()
	allSamples := make([]time.Duration, 0, len(families)*4*iterationsPerScenario)

	for _, fam := range families {
		scenarios := buildReplanScenarios(t, baseSites, fam)
		famSamples := make([]time.Duration, 0, len(scenarios)*iterationsPerScenario)

		for _, sc := range scenarios {
			sitesBefore := cloneSites(sc.Sites)
			for iter := 0; iter < iterationsPerScenario; iter++ {
				start := time.Now()
				res, err := OptimizeCorridor(corridor500km, sc.Sites, sc.Vehicle)
				elapsed := time.Since(start)
				if err != nil {
					t.Fatalf("%s/%s iter %d: OptimizeCorridor failed: %v", fam.Name, sc.Name, iter, err)
				}
				if iter == 0 {
					assertReplanValid(t, fam.Name, sc, res)
					if !reflect.DeepEqual(sc.Sites, sitesBefore) {
						t.Fatalf("%s/%s: OptimizeCorridor mutated input sites slice", fam.Name, sc.Name)
					}
				}
				famSamples = append(famSamples, elapsed)
				allSamples = append(allSamples, elapsed)
			}
		}

		sort.Slice(famSamples, func(i, j int) bool { return famSamples[i] < famSamples[j] })
		p50 := percentileDuration(famSamples, 50)
		p95 := percentileDuration(famSamples, 95)
		p99 := percentileDuration(famSamples, 99)
		maxDur := famSamples[len(famSamples)-1]

		t.Logf("family=%-20s samples=%d p50=%.3fms p95=%.3fms p99=%.3fms max=%.3fms (SLO p95<=1000ms)",
			fam.Name, len(famSamples), durationMs(p50), durationMs(p95), durationMs(p99), durationMs(maxDur))

		if p95 > replanP95SLA {
			t.Errorf("family %s p95 latency %.3fms exceeded 1s SLO", fam.Name, durationMs(p95))
		}
	}

	sort.Slice(allSamples, func(i, j int) bool { return allSamples[i] < allSamples[j] })
	p50 := percentileDuration(allSamples, 50)
	p95 := percentileDuration(allSamples, 95)
	p99 := percentileDuration(allSamples, 99)
	maxDur := allSamples[len(allSamples)-1]

	t.Logf("aggregate-5-families samples=%d p50=%.3fms p95=%.3fms p99=%.3fms max=%.3fms (SLO p95<=1000ms)",
		len(allSamples), durationMs(p50), durationMs(p95), durationMs(p99), durationMs(maxDur))

	if p95 > replanP95SLA {
		t.Fatalf("aggregate 5-family 500 km re-plan p95 latency %.3fms exceeded 1s SLO", durationMs(p95))
	}
}

// TestReplan500kmFiveFamiliesConcurrentRaceSafe verifies concurrent re-planning
// across all 5 families on shared site fixtures is race-free and deterministic.
func TestReplan500kmFiveFamiliesConcurrentRaceSafe(t *testing.T) {
	baseSites := corridor500kmSites()
	families := fiveVehicleFamilies()

	type expectedScenario struct {
		family   string
		scenario replanScenario
		want     PlanResult
	}
	var work []expectedScenario
	for _, fam := range families {
		for _, sc := range buildReplanScenarios(t, baseSites, fam) {
			want, err := OptimizeCorridor(corridor500km, sc.Sites, sc.Vehicle)
			if err != nil {
				t.Fatalf("%s/%s baseline failed: %v", fam.Name, sc.Name, err)
			}
			work = append(work, expectedScenario{family: fam.Name, scenario: sc, want: want})
		}
	}

	var wg sync.WaitGroup
	errCh := make(chan error, len(work)*4)
	for _, item := range work {
		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func(w expectedScenario) {
				defer wg.Done()
				got, err := OptimizeCorridor(corridor500km, w.scenario.Sites, w.scenario.Vehicle)
				if err != nil {
					errCh <- fmt.Errorf("%s/%s concurrent replan error: %w", w.family, w.scenario.Name, err)
					return
				}
				if !reflect.DeepEqual(got, w.want) {
					errCh <- fmt.Errorf("%s/%s non-deterministic result: got %+v, want %+v", w.family, w.scenario.Name, got, w.want)
				}
			}(item)
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

func runReplanBenchmark(b *testing.B, label string, scenarios []replanScenario) {
	b.Helper()

	samples := make([]time.Duration, 0, b.N)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sc := scenarios[i%len(scenarios)]
		start := time.Now()
		res, err := OptimizeCorridor(corridor500km, sc.Sites, sc.Vehicle)
		elapsed := time.Since(start)
		if err != nil || len(res.Stops) == 0 {
			b.Fatalf("%s/%s: invalid re-plan result: stops=%d err=%v", label, sc.Name, len(res.Stops), err)
		}
		samples = append(samples, elapsed)
	}
	b.StopTimer()

	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	p50 := percentileDuration(samples, 50)
	p95 := percentileDuration(samples, 95)
	p99 := percentileDuration(samples, 99)
	b.ReportMetric(durationMs(p50), "p50_ms")
	b.ReportMetric(durationMs(p95), "p95_ms")
	b.ReportMetric(durationMs(p99), "p99_ms")
	if p95 > replanP95SLA {
		b.Fatalf("%s p95 %.3fms exceeded 1s SLO", label, durationMs(p95))
	}
}

// BenchmarkReplan500kmFiveFamilies measures per-family and aggregate 500 km
// re-plan latency and reports p50_ms, p95_ms, and p99_ms metrics for X-10.
func BenchmarkReplan500kmFiveFamilies(b *testing.B) {
	baseSites := corridor500kmSites()
	families := fiveVehicleFamilies()

	type preparedFamily struct {
		name      string
		scenarios []replanScenario
	}
	prepared := make([]preparedFamily, len(families))
	var flat []replanScenario
	for i, fam := range families {
		scenarios := buildReplanScenarios(b, baseSites, fam)
		prepared[i] = preparedFamily{
			name:      fam.Name,
			scenarios: scenarios,
		}
		flat = append(flat, scenarios...)
	}

	for _, pf := range prepared {
		b.Run(pf.name, func(b *testing.B) {
			runReplanBenchmark(b, pf.name, pf.scenarios)
		})
	}

	b.Run("all-5-families", func(b *testing.B) {
		runReplanBenchmark(b, "all-5-families", flat)
	})
}
