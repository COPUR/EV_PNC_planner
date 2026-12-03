package dag

import (
	"errors"
	"math"
)

// Site represents a fast-charging candidate along a corridor (sorted by Km).
type Site struct {
	ID            string  `json:"id"`
	Km            float64 `json:"km"`
	PowerKW       float64 `json:"power_kw"`
	ExpectedQueue float64 `json:"expected_queue_min"`
}

// Vehicle models EV battery and consumption parameters.
type Vehicle struct {
	BatteryKWh     float64 `json:"battery_kwh"`
	ConsumptionKWh float64 `json:"consumption_kwh_per_km"`
	InitialSoC     int     `json:"initial_soc_pct"`
	ReserveSoC     int     `json:"reserve_soc_pct"`
	MaxChargeSoC   int     `json:"max_charge_soc_pct"`
	CruiseSpeedKmh float64 `json:"cruise_speed_kmh"`
}

// StopPlan is a single charging stop chosen by the optimizer.
type StopPlan struct {
	SiteID        string  `json:"site_id"`
	Km            float64 `json:"km"`
	ArriveSoC     int     `json:"arrive_soc_pct"`
	DepartSoC     int     `json:"depart_soc_pct"`
	ChargeMinutes float64 `json:"charge_minutes"`
	QueueMinutes  float64 `json:"queue_minutes"`
}

// PlanResult is the optimal charging plan for a corridor route.
type PlanResult struct {
	TotalMinutes float64    `json:"total_minutes"`
	DriveMinutes float64    `json:"drive_minutes"`
	Stops        []StopPlan `json:"stops"`
}

var (
	ErrInfeasibleRoute = errors.New("infeasible route with given battery and reserve constraints")
	ErrInvalidInput    = errors.New("invalid route or vehicle parameters")
)

func isFinitePositive(x float64) bool {
	return !math.IsNaN(x) && !math.IsInf(x, 0) && x > 0
}

func isFiniteNonNegative(x float64) bool {
	return !math.IsNaN(x) && !math.IsInf(x, 0) && x >= 0
}

// OptimizeCorridor solves the layered-DAG DP (ADR-0015) over (siteIndex, socPct)
// minimizing total drive + queue + charge time with strict reserve SoC enforcement.
func OptimizeCorridor(totalKm float64, sites []Site, v Vehicle) (PlanResult, error) {
	if !isFinitePositive(totalKm) || !isFinitePositive(v.BatteryKWh) || !isFinitePositive(v.ConsumptionKWh) || !isFinitePositive(v.CruiseSpeedKmh) {
		return PlanResult{}, ErrInvalidInput
	}
	if v.InitialSoC < 0 || v.InitialSoC > 100 || v.ReserveSoC < 0 || v.ReserveSoC > 100 {
		return PlanResult{}, ErrInvalidInput
	}
	if v.MaxChargeSoC < 0 || v.MaxChargeSoC > 100 {
		return PlanResult{}, ErrInvalidInput
	}
	if v.MaxChargeSoC == 0 {
		v.MaxChargeSoC = 90
	} else if v.MaxChargeSoC <= v.ReserveSoC {
		return PlanResult{}, ErrInvalidInput
	}
	for i, s := range sites {
		if !isFiniteNonNegative(s.Km) || s.Km > totalKm || !isFiniteNonNegative(s.PowerKW) || !isFiniteNonNegative(s.ExpectedQueue) {
			return PlanResult{}, ErrInvalidInput
		}
		if i > 0 && s.Km < sites[i-1].Km {
			return PlanResult{}, ErrInvalidInput
		}
	}
	// Nodes: 0 = origin (km=0), 1..n = sites, n+1 = destination (km=totalKm)
	n := len(sites)
	kms := make([]float64, n+2)
	kms[0] = 0
	for i, s := range sites {
		kms[i+1] = s.Km
	}
	kms[n+1] = totalKm

	const inf = 1e18
	const step = 5 // 5% SoC buckets (L <= 21 buckets -> sub-millisecond DP)
	buckets := 100/step + 1

	dp := make([][]float64, n+2)
	type prevState struct {
		node      int
		prevSoC   int
		departSoC int
		charged   bool
	}
	parent := make([][]prevState, n+2)
	for i := range dp {
		dp[i] = make([]float64, buckets)
		parent[i] = make([]prevState, buckets)
		for b := range dp[i] {
			dp[i][b] = inf
		}
	}

	initBucket := (v.InitialSoC / step) * step
	dp[0][initBucket/step] = 0

	socDrop := func(distKm float64) int {
		kwh := distKm * v.ConsumptionKWh
		pct := (kwh / v.BatteryKWh) * 100.0
		if math.IsNaN(pct) || math.IsInf(pct, 0) || pct > 100.0 {
			return 100 + step
		}
		// Round up to nearest bucket step so feasibility is strictly conservative
		return int(math.Ceil(pct/float64(step))) * step
	}
	driveMin := func(distKm float64) float64 {
		return (distKm / v.CruiseSpeedKmh) * 60.0
	}

	for i := 0; i <= n; i++ {
		for b := 0; b < buckets; b++ {
			curCost := dp[i][b]
			if curCost >= inf/2 {
				continue
			}
			curSoC := b * step
			if i > 0 && curSoC < v.ReserveSoC {
				continue
			}

			// Option A: pass through without charging (or depart origin)
			for j := i + 1; j <= n+1; j++ {
				dist := kms[j] - kms[i]
				if dist < 0 {
					continue
				}
				arrSoC := curSoC - socDrop(dist)
				if arrSoC < v.ReserveSoC {
					continue
				}
				cost := curCost + driveMin(dist)
				if cost < dp[j][arrSoC/step] {
					dp[j][arrSoC/step] = cost
					parent[j][arrSoC/step] = prevState{node: i, prevSoC: curSoC, departSoC: curSoC, charged: false}
				}
			}

			// Option B: charge at site i (only for intermediate charging sites 1..n)
			if i >= 1 && i <= n {
				site := sites[i-1]
				if site.PowerKW <= 0 {
					continue
				}
				for targetSoC := curSoC + step; targetSoC <= v.MaxChargeSoC; targetSoC += step {
					addKWh := (float64(targetSoC-curSoC) / 100.0) * v.BatteryKWh
					chargeMin := (addKWh / site.PowerKW) * 60.0
					stopOverhead := site.ExpectedQueue + chargeMin
					for j := i + 1; j <= n+1; j++ {
						dist := kms[j] - kms[i]
						if dist < 0 {
							continue
						}
						arrSoC := targetSoC - socDrop(dist)
						if arrSoC < v.ReserveSoC {
							continue
						}
						cost := curCost + stopOverhead + driveMin(dist)
						if cost < dp[j][arrSoC/step] {
							dp[j][arrSoC/step] = cost
							parent[j][arrSoC/step] = prevState{node: i, prevSoC: curSoC, departSoC: targetSoC, charged: true}
						}
					}
				}
			}
		}
	}

	bestCost := inf
	bestBucket := -1
	for b := 0; b < buckets; b++ {
		if b*step >= v.ReserveSoC && dp[n+1][b] < bestCost {
			bestCost = dp[n+1][b]
			bestBucket = b
		}
	}
	if bestBucket < 0 {
		return PlanResult{}, ErrInfeasibleRoute
	}

	var revStops []StopPlan
	curNode, curB := n+1, bestBucket
	for curNode > 0 {
		p := parent[curNode][curB]
		if p.charged && p.node >= 1 && p.node <= n {
			site := sites[p.node-1]
			addKWh := (float64(p.departSoC-p.prevSoC) / 100.0) * v.BatteryKWh
			revStops = append(revStops, StopPlan{
				SiteID:        site.ID,
				Km:            site.Km,
				ArriveSoC:     p.prevSoC,
				DepartSoC:     p.departSoC,
				ChargeMinutes: (addKWh / site.PowerKW) * 60.0,
				QueueMinutes:  site.ExpectedQueue,
			})
		}
		curNode, curB = p.node, p.prevSoC/step
	}
	stops := make([]StopPlan, len(revStops))
	for i := range revStops {
		stops[i] = revStops[len(revStops)-1-i]
	}
	return PlanResult{
		TotalMinutes: math.Round(bestCost*100) / 100,
		DriveMinutes: math.Round(driveMin(totalKm)*100) / 100,
		Stops:        stops,
	}, nil
}
