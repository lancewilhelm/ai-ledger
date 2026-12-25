package analytics

import (
	"math"
	"sort"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/energy"
	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	"github.com/lancewilhelm/ai-ledger/internal/store"
)

const (
	joyBinMin    = 5
	joyBinsPerDay = 24 * 60 / joyBinMin // 288
	idleGapSec   = 15 * 60.0
	leadInSec    = 60.0
)

// WrappedOptions configures windowing and timezone for BuildWrapped.
type WrappedOptions struct {
	From                *time.Time
	To                  *time.Time
	TZOffsetMin         int
	MaxJoyDays          int // defaults to 31
	PrecomputedTurns    []store.AnalyticsTurnRecord
	UsePrecomputedTurns bool
	Energy              protocol.EnergySettings
}

// BuildWrapped computes the full Wrapped breakdown (concurrency joyplot, activity rhythm,
// model/effort/tool rankings, latency, turn durations, and subscription limit values).
func BuildWrapped(
	usage []store.AnalyticsUsageRow,
	allTime store.AnalyticsAllTime,
	topTools []protocol.WrappedToolRow,
	turnInputs []store.AnalyticsTurnInput,
	limitReadings []protocol.LimitReadingRecord,
	limitEvents []protocol.LimitEventRecord,
	opts WrappedOptions,
) protocol.WrappedResponse {
	tzMin := opts.TZOffsetMin
	if tzMin < -12*60 || tzMin > 14*60 {
		tzMin = 0
	}
	loc := time.FixedZone("local", tzMin*60)

	maxJoyDays := opts.MaxJoyDays
	if maxJoyDays <= 0 || maxJoyDays > 62 {
		maxJoyDays = 31
	}

	resp := protocol.WrappedResponse{
		Days:          []string{},
		Joy:           [][]float64{},
		DailyPeak:     []float64{},
		Hours:         make([]int64, 24),
		Weekdays:      make([]int64, 7),
		Daily:         []protocol.WrappedDayPoint{},
		ByModel:       []protocol.WrappedModelRow{},
		ByHarness:     []protocol.WrappedHarnessRow{},
		ByEffort:      []protocol.WrappedEffortRow{},
		ByModelEffort: []protocol.WrappedModelEffortRow{},
		TopTools:      topTools,
		AllTime: protocol.WrappedAllTime{
			Events:   allTime.Events,
			Sessions: allTime.Sessions,
			Tokens:   allTime.Tokens,
			Cost:     roundTo(allTime.Cost, 2),
		},
	}
	if resp.TopTools == nil {
		resp.TopTools = []protocol.WrappedToolRow{}
	}
	if allTime.First != nil {
		resp.AllTime.First = allTime.First.In(loc).Format("2006-01-02")
	}
	if allTime.Last != nil {
		resp.AllTime.Last = allTime.Last.In(loc).Format("2006-01-02")
	}

	if len(usage) == 0 {
		lv := EstimateLimitValues(limitReadings, limitEventsToUsage(usage))
		if len(lv.Rows) > 0 || len(lv.Notes) > 0 {
			resp.LimitsValue = &lv
		}
		return resp
	}

	// Determine local day span for the window
	firstTS := usage[0].Timestamp.In(loc)
	lastTS := usage[len(usage)-1].Timestamp.In(loc)
	if opts.From != nil && !opts.From.IsZero() {
		firstTS = opts.From.In(loc)
	}
	if opts.To != nil && !opts.To.IsZero() {
		lastTS = opts.To.In(loc)
	}

	endDay := time.Date(lastTS.Year(), lastTS.Month(), lastTS.Day(), 0, 0, 0, 0, loc)
	startDay := time.Date(firstTS.Year(), firstTS.Month(), firstTS.Day(), 0, 0, 0, 0, loc)
	if opts.From == nil {
		// Default Wrapped window: 31 local days ending on last activity day
		candidate := endDay.AddDate(0, 0, -(maxJoyDays - 1))
		if candidate.After(startDay) {
			startDay = candidate
		}
	}
	if startDay.After(endDay) {
		startDay = endDay
	}

	// Cap joyplot grid to most recent maxJoyDays ending at endDay
	joyStartDay := startDay
	totalDays := int(endDay.Sub(startDay).Hours()/24) + 1
	if totalDays > maxJoyDays {
		joyStartDay = endDay.AddDate(0, 0, -(maxJoyDays - 1))
	}
	joyDays := int(endDay.Sub(joyStartDay).Hours()/24) + 1
	if joyDays < 1 {
		joyDays = 1
	}

	w0 := startDay.UTC()
	w1 := endDay.AddDate(0, 0, 1).UTC()
	joyW0 := joyStartDay.UTC()
	joyW1 := w1

	resp.Start = startDay.Format("2006-01-02")
	resp.End = endDay.Format("2006-01-02")
	resp.WindowDays = totalDays

	dayLabels := make([]string, joyDays)
	dayDates := make([]string, joyDays)
	joyDayIdx := make(map[string]int, joyDays)
	dailyPts := make([]protocol.WrappedDayPoint, joyDays)
	for i := 0; i < joyDays; i++ {
		d := joyStartDay.AddDate(0, 0, i)
		iso := d.Format("2006-01-02")
		lbl := d.Format("Mon Jan 2")
		dayDates[i] = iso
		dayLabels[i] = lbl
		joyDayIdx[iso] = i
		dailyPts[i] = protocol.WrappedDayPoint{Date: iso, Label: lbl}
	}
	resp.Days = dayLabels

	type modelAgg struct {
		events    int64
		tokens    int64
		output    int64
		cost      float64
		cacheRead int64
		inputAll  int64
	}
	type harnessAgg struct {
		events int64
		tokens int64
		cost   float64
	}
	type effortAgg struct {
		events int64
		cost   float64
	}
	type meKey struct {
		model  string
		effort string
	}
	type meAgg struct {
		events    int64
		cost      float64
		output    int64
		reasoning int64
	}
	type unitKey struct {
		session string
		agent   string
	}
	type unitPt struct {
		t    float64
		lead float64
	}

	models := make(map[string]*modelAgg)
	harnesses := make(map[string]*harnessAgg)
	efforts := make(map[string]*effortAgg)
	meMap := make(map[meKey]*meAgg)
	units := make(map[unitKey][]unitPt)
	waits := make(map[meKey][]float64)
	sessions := make(map[string]struct{})
	devices := make(map[string]struct{})
	activeDaySet := make(map[string]struct{})
	lastSessME := make(map[string]meKey)

	var (
		subEvents     int64
		modelSwitches int
		tokInput      int64
		tokCacheRead  int64
		tokCacheWrite int64
		tokOutput     int64
		tokReasoning  int64
		totalCost     float64
		totalEvents   int64
	)

	joyLeadCutoff := joyW0.Add(-time.Duration(idleGapSec) * time.Second)

	for _, r := range usage {
		if !r.Timestamp.Before(joyLeadCutoff) && r.Timestamp.Before(joyW1) {
			agent := "main"
			if r.IsSidechain {
				agent = "sub"
			}
			lead := leadInSec
			if r.WaitMs > 0 && r.WaitMs < 3600*1000 {
				lead = float64(r.WaitMs) / 1000.0
			}
			uk := unitKey{session: r.SessionID, agent: agent}
			units[uk] = append(units[uk], unitPt{t: float64(r.Timestamp.Unix()), lead: lead})
		}

		if r.Timestamp.Before(w0) || !r.Timestamp.Before(w1) {
			continue
		}

		lt := r.Timestamp.In(loc)
		dayISO := lt.Format("2006-01-02")
		activeDaySet[dayISO] = struct{}{}

		m := r.Model
		if m == "" {
			m = "unknown"
		}
		h := r.Harness
		if h == "" {
			h = "unknown"
		}
		ef := r.Effort
		if ef == "" {
			ef = "not logged"
		}

		cw := r.CacheWrite5mTokens + r.CacheWrite1hTokens
		inAll := r.InputTokens + r.CachedInputTokens + cw
		tot := inAll + r.OutputTokens

		totalEvents++
		tokInput += r.InputTokens
		tokCacheRead += r.CachedInputTokens
		tokCacheWrite += cw
		tokOutput += r.OutputTokens
		tokReasoning += r.ReasoningTokens
		totalCost += r.EstimatedCostUSD
		resp.Energy.Add(energy.Estimate(opts.Energy, m, energy.Tokens{
			Input: r.InputTokens, CacheWrite: cw, CachedInput: r.CachedInputTokens, Output: r.OutputTokens,
		}))

		ma := models[m]
		if ma == nil {
			ma = &modelAgg{}
			models[m] = ma
		}
		ma.events++
		ma.tokens += tot
		ma.output += r.OutputTokens
		ma.cost += r.EstimatedCostUSD
		ma.cacheRead += r.CachedInputTokens
		ma.inputAll += inAll

		ha := harnesses[h]
		if ha == nil {
			ha = &harnessAgg{}
			harnesses[h] = ha
		}
		ha.events++
		ha.tokens += tot
		ha.cost += r.EstimatedCostUSD

		ea := efforts[ef]
		if ea == nil {
			ea = &effortAgg{}
			efforts[ef] = ea
		}
		ea.events++
		ea.cost += r.EstimatedCostUSD

		mk := meKey{model: m, effort: ef}
		me := meMap[mk]
		if me == nil {
			me = &meAgg{}
			meMap[mk] = me
		}
		me.events++
		me.cost += r.EstimatedCostUSD
		me.output += r.OutputTokens
		me.reasoning += r.ReasoningTokens

		// Local hour-of-day (0..23) and weekday (Mon=0..Sun=6)
		resp.Hours[lt.Hour()]++
		wd := (int(lt.Weekday()) + 6) % 7
		resp.Weekdays[wd]++

		if di, ok := joyDayIdx[dayISO]; ok {
			dailyPts[di].Events++
			dailyPts[di].Tokens += tot
			dailyPts[di].Cost += r.EstimatedCostUSD
		}

		if r.SessionID != "" {
			sessions[r.SessionID] = struct{}{}
			if !r.IsSidechain {
				if prev, ok := lastSessME[r.SessionID]; ok && (prev.model != m || prev.effort != ef) {
					modelSwitches++
				}
				lastSessME[r.SessionID] = mk
			}
		}
		if r.DeviceID != "" {
			devices[r.DeviceID] = struct{}{}
		}
		if r.IsSidechain {
			subEvents++
		}
		if r.WaitMs > 0 && r.WaitMs < 3600*1000 {
			waits[meKey{model: m, effort: r.Effort}] = append(waits[meKey{model: m, effort: r.Effort}], float64(r.WaitMs)/1000.0)
		}
	}

	// Active days & longest consecutive active streak
	resp.ActiveDays = len(activeDaySet)
	if len(activeDaySet) > 0 {
		sortedDays := make([]string, 0, len(activeDaySet))
		for d := range activeDaySet {
			sortedDays = append(sortedDays, d)
		}
		sort.Strings(sortedDays)
		curStreak, bestStreak := 1, 1
		prevT, _ := time.Parse("2006-01-02", sortedDays[0])
		for _, d := range sortedDays[1:] {
			curT, err := time.Parse("2006-01-02", d)
			if err != nil {
				continue
			}
			if int(curT.Sub(prevT).Hours()/24+0.5) == 1 {
				curStreak++
				if curStreak > bestStreak {
					bestStreak = curStreak
				}
			} else {
				curStreak = 1
			}
			prevT = curT
		}
		resp.LongestStreak = bestStreak
	}

	// Compute smoothed 5-minute concurrency joyplot
	type span struct{ s, e float64 }
	var spans []span
	for _, pts := range units {
		sort.Slice(pts, func(i, j int) bool { return pts[i].t < pts[j].t })
		var s, e float64
		has := false
		for _, pt := range pts {
			if !has {
				s, e, has = pt.t-pt.lead, pt.t, true
			} else if pt.t-e <= idleGapSec {
				if pt.t > e {
					e = pt.t
				}
			} else {
				spans = append(spans, span{s: s, e: e})
				s, e = pt.t-pt.lead, pt.t
			}
		}
		if has {
			spans = append(spans, span{s: s, e: e})
		}
	}

	joyRaw := make([][]float64, joyDays)
	for i := range joyRaw {
		joyRaw[i] = make([]float64, joyBinsPerDay)
	}
	joyW0Sec := float64(joyW0.Unix())
	joyW1Sec := float64(joyW1.Unix())
	stepSec := float64(joyBinMin * 60)

	for _, sp := range spans {
		s := math.Max(sp.s, joyW0Sec)
		e := math.Min(sp.e, joyW1Sec-1)
		if e <= s {
			continue
		}
		b := int((s - joyW0Sec) / stepSec)
		for float64(b)*stepSec+joyW0Sec < e {
			b0 := joyW0Sec + float64(b)*stepSec
			overlap := math.Min(e, b0+stepSec) - math.Max(s, b0)
			di := b / joyBinsPerDay
			bi := b % joyBinsPerDay
			if di >= 0 && di < joyDays && bi >= 0 && bi < joyBinsPerDay && overlap > 0 {
				joyRaw[di][bi] += overlap / stepSec
			}
			b++
		}
	}

	kernel := []float64{1, 2, 3, 2, 1}
	smooth := make([][]float64, joyDays)
	dailyPeak := make([]float64, joyDays)
	var peakVal float64
	peakDI := -1
	peakBin := 0
	var peakSum float64

	for di, row := range joyRaw {
		out := make([]float64, joyBinsPerDay)
		rowMax := 0.0
		rowMaxBin := 0
		for i := 0; i < joyBinsPerDay; i++ {
			acc, wsum := 0.0, 0.0
			for j, kw := range kernel {
				x := i + j - 2
				if x >= 0 && x < joyBinsPerDay {
					acc += row[x] * kw
					wsum += kw
				}
			}
			v := roundTo(acc/wsum, 2)
			out[i] = v
			if v > rowMax {
				rowMax = v
				rowMaxBin = i
			}
		}
		smooth[di] = out
		dp := roundTo(rowMax, 1)
		dailyPeak[di] = dp
		peakSum += dp
		if dp > peakVal {
			peakVal = dp
			peakDI = di
			peakBin = rowMaxBin
		}
	}
	resp.Joy = smooth
	resp.DailyPeak = dailyPeak
	if joyDays > 0 {
		resp.AvgDailyPeak = roundTo(peakSum/float64(joyDays), 2)
	}
	if peakDI >= 0 && peakVal > 0 {
		resp.Peak = protocol.WrappedPeak{
			Agents: int(math.Round(peakVal)),
			Day:    dayLabels[peakDI],
			Minute: peakBin * joyBinMin,
		}
	}

	for i := range dailyPts {
		dailyPts[i].Cost = roundTo(dailyPts[i].Cost, 2)
	}
	resp.Daily = dailyPts

	// Headline totals
	var totalTools int64
	for _, t := range topTools {
		totalTools += t.Calls
	}
	resp.Events = totalEvents
	resp.Sessions = int64(len(sessions))
	resp.Devices = len(devices)
	resp.ToolCalls = totalTools
	resp.ModelSwitches = modelSwitches
	resp.Tokens = protocol.WrappedTokens{
		Input:      tokInput,
		CacheRead:  tokCacheRead,
		CacheWrite: tokCacheWrite,
		Output:     tokOutput,
		Reasoning:  tokReasoning,
		Total:      tokInput + tokCacheRead + tokCacheWrite + tokOutput,
	}
	resp.Cost = roundTo(totalCost, 2)
	if inp := tokInput + tokCacheRead + tokCacheWrite; inp > 0 {
		cs := roundTo(float64(tokCacheRead)/float64(inp), 4)
		resp.CacheShare = &cs
	}
	if totalEvents > 0 {
		ss := roundTo(float64(subEvents)/float64(totalEvents), 4)
		resp.SubShare = &ss
	}

	// Ranked breakdowns
	for m, a := range models {
		row := protocol.WrappedModelRow{
			Model:  m,
			Events: a.events,
			Tokens: a.tokens,
			Output: a.output,
			Cost:   roundTo(a.cost, 2),
		}
		if a.inputAll > 0 {
			cs := roundTo(float64(a.cacheRead)/float64(a.inputAll), 4)
			row.CacheShare = &cs
		}
		resp.ByModel = append(resp.ByModel, row)
	}
	sort.Slice(resp.ByModel, func(i, j int) bool {
		if totalCost > 0 && resp.ByModel[i].Cost != resp.ByModel[j].Cost {
			return resp.ByModel[i].Cost > resp.ByModel[j].Cost
		}
		return resp.ByModel[i].Tokens > resp.ByModel[j].Tokens
	})
	if len(resp.ByModel) > 20 {
		resp.ByModel = resp.ByModel[:20]
	}

	for h, a := range harnesses {
		resp.ByHarness = append(resp.ByHarness, protocol.WrappedHarnessRow{
			Harness: h,
			Events:  a.events,
			Tokens:  a.tokens,
			Cost:    roundTo(a.cost, 2),
		})
	}
	sort.Slice(resp.ByHarness, func(i, j int) bool { return resp.ByHarness[i].Events > resp.ByHarness[j].Events })

	for ef, a := range efforts {
		resp.ByEffort = append(resp.ByEffort, protocol.WrappedEffortRow{
			Effort: ef,
			Events: a.events,
			Cost:   roundTo(a.cost, 2),
		})
	}
	sort.Slice(resp.ByEffort, func(i, j int) bool { return resp.ByEffort[i].Events > resp.ByEffort[j].Events })

	for mk, a := range meMap {
		resp.ByModelEffort = append(resp.ByModelEffort, protocol.WrappedModelEffortRow{
			Model:     mk.model,
			Effort:    mk.effort,
			Events:    a.events,
			Cost:      roundTo(a.cost, 2),
			Output:    a.output,
			Reasoning: a.reasoning,
		})
	}
	sort.Slice(resp.ByModelEffort, func(i, j int) bool { return resp.ByModelEffort[i].Events > resp.ByModelEffort[j].Events })
	if len(resp.ByModelEffort) > 24 {
		resp.ByModelEffort = resp.ByModelEffort[:24]
	}

	// Response latency per (model, effort)
	for mk, vals := range waits {
		if len(vals) < 3 {
			continue
		}
		sort.Float64s(vals)
		var sum float64
		for _, v := range vals {
			sum += v
		}
		resp.Latency = append(resp.Latency, protocol.WrappedLatencyRow{
			Model:   mk.model,
			Effort:  mk.effort,
			N:       len(vals),
			MedianS: roundTo(percentile(vals, 0.5), 1),
			P90S:    roundTo(percentile(vals, 0.9), 1),
			MeanS:   roundTo(sum/float64(len(vals)), 1),
		})
	}
	sort.Slice(resp.Latency, func(i, j int) bool { return resp.Latency[i].N > resp.Latency[j].N })
	if len(resp.Latency) > 16 {
		resp.Latency = resp.Latency[:16]
	}

	// Turn duration anatomy from precomputed session_turns (or raw message timestamps)
	if opts.UsePrecomputedTurns || len(opts.PrecomputedTurns) > 0 {
		resp.Turns = computeTurnSummaryFromPrecomputed(opts.PrecomputedTurns, w0, w1)
	} else {
		resp.Turns = computeTurnSummary(turnInputs, w0, w1)
	}

	// Subscription value & limit hits
	lv := EstimateLimitValues(limitReadings, usage)
	if len(lv.Rows) > 0 || len(lv.Notes) > 0 {
		resp.LimitsValue = &lv
	}
	resp.LimitHits = SummarizeLimitHits(limitEvents, limitReadings, w0, w1)

	return resp
}

func limitEventsToUsage(u []store.AnalyticsUsageRow) []store.AnalyticsUsageRow {
	return u
}

func computeTurnSummaryFromPrecomputed(turns []store.AnalyticsTurnRecord, w0, w1 time.Time) *protocol.WrappedTurns {
	if len(turns) == 0 {
		return nil
	}
	var allDur []float64
	byModel := make(map[string][]float64)
	for _, t := range turns {
		if t.StartedAt.Before(w0) || !t.StartedAt.Before(w1) {
			continue
		}
		d := float64(t.DurationMs) / 1000.0
		if d < 1.0 || d > 4*3600 {
			continue
		}
		allDur = append(allDur, d)
		m := t.Model
		if m == "" {
			m = "unknown"
		}
		byModel[m] = append(byModel[m], d)
	}
	return buildWrappedTurns(allDur, byModel)
}

func computeTurnSummary(inputs []store.AnalyticsTurnInput, w0, w1 time.Time) *protocol.WrappedTurns {
	if len(inputs) == 0 {
		return nil
	}
	var allDur []float64
	byModel := make(map[string][]float64)

	var (
		curSess     string
		turnStart   time.Time
		turnLastEnd time.Time
		turnModel   string
		asstCount   int
	)
	flushTurn := func() {
		if turnStart.IsZero() || asstCount == 0 || !turnLastEnd.After(turnStart) {
			return
		}
		if turnStart.Before(w0) || !turnStart.Before(w1) {
			return
		}
		d := turnLastEnd.Sub(turnStart).Seconds()
		// Ignore instant echoes (<1s) and suspended sessions (>4h)
		if d < 1.0 || d > 4*3600 {
			return
		}
		allDur = append(allDur, d)
		m := turnModel
		if m == "" {
			m = "unknown"
		}
		byModel[m] = append(byModel[m], d)
	}

	for _, in := range inputs {
		if in.SessionID != curSess {
			flushTurn()
			curSess = in.SessionID
			turnStart = time.Time{}
			turnLastEnd = time.Time{}
			turnModel = ""
			asstCount = 0
		}
		if in.Role == "user" {
			flushTurn()
			turnStart = in.Timestamp
			turnLastEnd = time.Time{}
			turnModel = ""
			asstCount = 0
		} else if in.Role == "assistant" && !turnStart.IsZero() {
			if !in.Timestamp.Before(turnStart) {
				asstCount++
				if in.Timestamp.After(turnLastEnd) {
					turnLastEnd = in.Timestamp
				}
				if turnModel == "" && in.Model != "" {
					turnModel = in.Model
				}
			}
		}
	}
	flushTurn()
	return buildWrappedTurns(allDur, byModel)
}

func buildWrappedTurns(allDur []float64, byModel map[string][]float64) *protocol.WrappedTurns {
	if len(allDur) == 0 {
		return nil
	}
	sort.Float64s(allDur)
	var totSec float64
	for _, d := range allDur {
		totSec += d
	}

	edges := []int{30, 60, 120, 300, 600, 900, 1800, 3600}
	hist := make([]int, len(edges)+1)
	for _, d := range allDur {
		bucket := 0
		for _, e := range edges {
			if d >= float64(e) {
				bucket++
			}
		}
		hist[bucket]++
	}

	var bm []protocol.WrappedTurnModelRow
	for m, vals := range byModel {
		if len(vals) < 3 {
			continue
		}
		sort.Float64s(vals)
		var sum float64
		for _, v := range vals {
			sum += v
		}
		bm = append(bm, protocol.WrappedTurnModelRow{
			Model:   m,
			N:       len(vals),
			MedianS: roundTo(percentile(vals, 0.5), 1),
			P90S:    roundTo(percentile(vals, 0.9), 1),
			Hours:   roundTo(sum/3600.0, 1),
		})
	}
	sort.Slice(bm, func(i, j int) bool { return bm[i].Hours > bm[j].Hours })
	if len(bm) > 8 {
		bm = bm[:8]
	}

	return &protocol.WrappedTurns{
		N:          len(allDur),
		MedianS:    roundTo(percentile(allDur, 0.5), 1),
		P90S:       roundTo(percentile(allDur, 0.9), 1),
		TotalHours: roundTo(totSec/3600.0, 1),
		ByModel:    bm,
		Hist: protocol.WrappedTurnHist{
			EdgesS: edges,
			All:    hist,
		},
	}
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Round(p * float64(len(sorted)-1)))
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}
