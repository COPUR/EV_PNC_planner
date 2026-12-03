package dag

import (
	"fmt"
	"math"
	"sort"
	"testing"
	"time"
)

const (
	corridor500km  = 500.0
	replanP95SLA   = time.Second
	corridorSitesN = 40
)

type vehicleFamily struct {
	Name    string
	Vehicle Vehicle
}

type replanScenario struct {
	Name        string
	Sites       []Site
	Vehicle     Vehicle
	OfflineIDs  map[string]bool
	Description string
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

// buildReplanScenarios computes a baseline 500 km plan for the vehicle family
// and derives three realistic live re-plan perturbations from the chosen stops.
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

	// Scenario 1: Outage at all stops selected in the baseline plan.
	outageSites := cloneSites(baseSites)
	for i := range outageSites {
		if chosen[outageSites[i].ID] {
			outageSites[i].PowerKW = 0
		}
	}

	// Scenario 2: Queue surge (+35 min) at the baseline stops.
	surgeSites := cloneSites(baseSites)
	for i := range surgeSites {
		if chosen[surgeSites[i].ID] {
			surgeSites[i].ExpectedQueue += 35
		}
	}

	// Scenario 3: Adverse headwind/cold shift (+12% consumption, -10% initial SoC).
	headwindVehicle := fam.Vehicle
	headwindVehicle.ConsumptionKWh = fam.Vehicle.ConsumptionKWh * 1.12
	headwindVehicle.InitialSoC = fam.Vehicle.InitialSoC - 10

	return []replanScenario{
		{
			Name:        "charger-outage",
			Sites:       outageSites,
			Vehicle:     fam.Vehicle,
			OfflineIDs:  chosen,
			Description: "baseline stops offline (PowerKW=0)",
		},
		{
			Name:        "queue-surge",
			Sites:       surgeSites,
			Vehicle:     fam.Vehicle,
			Description: "+35 min queue surge on baseline stops",
		},
		{
			Name:        "headwind-consumption",
			Sites:       cloneSites(baseSites),
			Vehicle:     headwindVehicle,
			Description: "+12% consumption and -10% initial SoC",
		},
	}
}

func assertReplanValid(t *testing.T, family string, sc replanScenario, res PlanResult) {
	t.Helper()

	if len(res.Stops) == 0 {
		t.Fatalf("%s/%s: expected at least 1 charging stop on 500 km corridor", family, sc.Name)
	}
	if res.TotalMinutes < res.DriveMinutes {
		t.Fatalf("%s/%s: total minutes %.2f < drive minutes %.2f", family, sc.Name, res.TotalMinutes, res.DriveMinutes)
	}

	siteByID := make(map[string]Site, len(sc.Sites))
	for _, s := range sc.Sites {
		siteByID[s.ID] = s
	}

	prevKm := 0.0
	for _, st := range res.Stops {
		if st.Km <= prevKm || st.Km >= corridor500km {
			t.Fatalf("%s/%s: invalid stop km %.1f (prev %.1f)", family, sc.Name, st.Km, prevKm)
		}
		prevKm = st.Km

		if st.ArriveSoC < sc.Vehicle.ReserveSoC {
			t.Fatalf("%s/%s: stop %s arrive SoC %d < reserve %d", family, sc.Name, st.SiteID, st.ArriveSoC, sc.Vehicle.ReserveSoC)
		}
		if st.DepartSoC <= st.ArriveSoC || st.DepartSoC > sc.Vehicle.MaxChargeSoC {
			t.Fatalf("%s/%s: stop %s invalid depart SoC %d (arrive %d, max %d)", family, sc.Name, st.SiteID, st.DepartSoC, st.ArriveSoC, sc.Vehicle.MaxChargeSoC)
		}
		if st.ChargeMinutes <= 0 {
			t.Fatalf("%s/%s: stop %s non-positive charge minutes %.2f", family, sc.Name, st.SiteID, st.ChargeMinutes)
		}
		if sc.OfflineIDs[st.SiteID] {
			t.Fatalf("%s/%s: re-plan routed through offline site %s", family, sc.Name, st.SiteID)
		}
		site, ok := siteByID[st.SiteID]
		if !ok || site.PowerKW <= 0 {
			t.Fatalf("%s/%s: stop %s missing or unavailable (power=%.1f)", family, sc.Name, st.SiteID, site.PowerKW)
		}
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

// TestReplan500kmFiveFamiliesP95WithinSLA verifies correctness and enforces the
// PLN-03 / X-10 latency SLO (p95 <= 1 s) across all 5 EV families on a 500 km
// corridor under live re-plan perturbations.
func TestReplan500kmFiveFamiliesP95WithinSLA(t *testing.T) {
	const iterationsPerScenario = 30

	baseSites := corridor500kmSites()
	families := fiveVehicleFamilies()
	allSamples := make([]time.Duration, 0, len(families)*3*iterationsPerScenario)

	for _, fam := range families {
		fam := fam
		scenarios := buildReplanScenarios(t, baseSites, fam)
		famSamples := make([]time.Duration, 0, len(scenarios)*iterationsPerScenario)

		for _, sc := range scenarios {
			for iter := 0; iter < iterationsPerScenario; iter++ {
				start := time.Now()
				res, err := OptimizeCorridor(corridor500km, sc.Sites, sc.Vehicle)
				elapsed := time.Since(start)
				if err != nil {
					t.Fatalf("%s/%s iter %d: OptimizeCorridor failed: %v", fam.Name, sc.Name, iter, err)
				}
				if iter == 0 {
					assertReplanValid(t, fam.Name, sc, res)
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
	for i, fam := range families {
		prepared[i] = preparedFamily{
			name:      fam.Name,
			scenarios: buildReplanScenarios(b, baseSites, fam),
		}
	}

	for _, pf := range prepared {
		pf := pf
		b.Run(pf.name, func(b *testing.B) {
			samples := make([]time.Duration, 0, b.N)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				sc := pf.scenarios[i%len(pf.scenarios)]
				start := time.Now()
				res, err := OptimizeCorridor(corridor500km, sc.Sites, sc.Vehicle)
				elapsed := time.Since(start)
				if err != nil || len(res.Stops) == 0 {
					b.Fatalf("%s/%s: invalid re-plan result: stops=%d err=%v", pf.name, sc.Name, len(res.Stops), err)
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
				b.Fatalf("%s p95 %.3fms exceeded 1s SLO", pf.name, durationMs(p95))
			}
		})
	}

	b.Run("all-5-families", func(b *testing.B) {
		var flat []replanScenario
		for _, pf := range prepared {
			flat = append(flat, pf.scenarios...)
		}
		samples := make([]time.Duration, 0, b.N)
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			sc := flat[i%len(flat)]
			start := time.Now()
			res, err := OptimizeCorridor(corridor500km, sc.Sites, sc.Vehicle)
			elapsed := time.Since(start)
			if err != nil || len(res.Stops) == 0 {
				b.Fatalf("all-5-families/%s: invalid re-plan result: stops=%d err=%v", sc.Name, len(res.Stops), err)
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
			b.Fatalf("all-5-families p95 %.3fms exceeded 1s SLO", durationMs(p95))
		}
	})
}
