package analytics

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	"github.com/lancewilhelm/ai-ledger/internal/store"
)

const (
	resetTolSec = 15 * 60.0
	linkGapSec  = 3 * 3600.0
	dropPoints  = 10.0
	minStepPts  = 1.0
	jumpPts     = 3.0
	lowRatio    = 0.2
	highRatio   = 5.0
	refDays     = 10.0
	unpricedMax = 0.10
	dominantShr = 0.80
	hitPct      = 99.5
)

type scopeRule struct {
	word string
	pool string // "separate" or "sub"
}

var limitScopes = map[string]scopeRule{
	"codex|codex_bengalfox":   {word: "spark", pool: "separate"},
	"claude|overage_included": {word: "fable", pool: "sub"},
	"claude|opus":             {word: "opus", pool: "sub"},
	"claude|sonnet":           {word: "sonnet", pool: "sub"},
	"antigravity|gemini":      {word: "gemini", pool: "separate"},
	"antigravity|3p":          {word: "!gemini", pool: "separate"},
}

var defaultLimitID = map[string]string{
	"codex":       "codex",
	"claude":      "claude",
	"antigravity": "gemini",
}

func providerOf(harness, model string) string {
	h := strings.ToLower(strings.TrimSpace(harness))
	m := strings.ToLower(strings.TrimSpace(model))
	switch h {
	case "antigravity", "cursor":
		return h
	case "gemini-cli":
		return "gemini"
	}
	base := m
	if idx := strings.LastIndex(base, "/"); idx >= 0 {
		base = base[idx+1:]
	}
	switch {
	case strings.HasPrefix(base, "claude") || strings.HasPrefix(m, "anthropic/"):
		return "claude"
	case strings.HasPrefix(base, "gpt-") || strings.HasPrefix(base, "codex") || strings.HasPrefix(base, "o3") || strings.HasPrefix(base, "o4") || strings.HasPrefix(m, "openai/"):
		return "codex"
	case strings.HasPrefix(base, "gemini"):
		return "gemini"
	}
	if h == "claude" || h == "claude-code" {
		return "claude"
	}
	if h == "codex" {
		return "codex"
	}
	return ""
}

func scopeMatch(provider, lid, model string) bool {
	m := strings.ToLower(model)
	if rule, ok := limitScopes[provider+"|"+lid]; ok {
		if strings.HasPrefix(rule.word, "!") {
			return !strings.Contains(m, rule.word[1:])
		}
		return strings.Contains(m, rule.word)
	}
	defLid := defaultLimitID[provider]
	if defLid == "" {
		defLid = lid
	}
	if lid == defLid {
		for k, rule := range limitScopes {
			parts := strings.SplitN(k, "|", 2)
			if parts[0] == provider && rule.pool == "separate" && parts[1] != lid && !strings.HasPrefix(rule.word, "!") && strings.Contains(m, rule.word) {
				return false
			}
		}
		return true
	}
	return true
}

func canonWindow(provider, window string) (string, string, bool) {
	w := strings.ToLower(strings.TrimSpace(window))
	if w == "" {
		return "", "", false
	}
	defLid := defaultLimitID[provider]
	if defLid == "" {
		defLid = provider
	}

	var lid string
	var mins int
	switch {
	case strings.HasPrefix(w, "codexbar:"):
		parts := strings.Split(w, ":")
		if len(parts) != 3 {
			return "", "", false
		}
		m, err := strconv.Atoi(strings.TrimSuffix(parts[2], "m"))
		if err != nil || m <= 0 {
			return "", "", false
		}
		mins = m
		if parts[1] == "session" || parts[1] == "weekly" {
			lid = defLid
		} else {
			lid = parts[1]
		}
	case provider == "antigravity" && strings.Contains(w, "-"):
		parts := strings.SplitN(w, "-", 2)
		cls := parts[1]
		if cls != "5h" && cls != "weekly" {
			cls = parts[1]
		}
		return parts[0], cls, true
	case strings.Contains(w, ":") && strings.HasSuffix(w, "m"):
		idx := strings.LastIndex(w, ":")
		m, err := strconv.Atoi(w[idx+1 : len(w)-1])
		if err != nil || m <= 0 {
			return "", "", false
		}
		lid = w[:idx]
		mins = m
	case w == "five_hour" || w == "session":
		return defLid, "5h", true
	case w == "seven_day" || w == "weekly":
		return defLid, "weekly", true
	case strings.HasPrefix(w, "seven_day_"):
		return strings.TrimPrefix(w, "seven_day_"), "weekly", true
	case w == "daily" || w == "monthly":
		return defLid, w, true
	default:
		return "", "", false
	}

	var cls string
	switch {
	case mins >= 280 && mins <= 320:
		cls = "5h"
	case mins >= 9900 && mins <= 10300:
		cls = "weekly"
	case mins >= 1380 && mins <= 1500:
		cls = "daily"
	default:
		cls = fmt.Sprintf("%dm", mins)
	}
	return lid, cls, true
}

type readingPoint struct {
	t        float64
	used     float64
	reset    float64
	hasReset bool
	plan     string
	device   string
	source   string
	session  string
}

type limitCycle struct {
	start       float64
	end         float64
	first       float64
	maxVal      float64
	crossings   [][2]float64
	plan        string
	reset       float64
	hasReset    bool
	rows        []readingPoint
	fit         []float64
	hitT        float64
	hasHit      bool
	resetActual float64
	hasActual   bool
}

type limitInterval struct {
	t0       float64
	t1       float64
	d        float64
	cost     float64
	n        int
	unpriced int
	amb      float64
	models   map[string]float64
	ci       int
}

// IsotonicL1 computes a non-decreasing step function minimizing the sum of
// absolute deviations via pool-adjacent-violators with block medians.
func IsotonicL1(vals []float64) []float64 {
	type block struct {
		vals   []float64
		median float64
	}
	blocks := make([]block, 0, len(vals))
	for _, v := range vals {
		blocks = append(blocks, block{vals: []float64{v}, median: v})
		for len(blocks) > 1 && blocks[len(blocks)-2].median > blocks[len(blocks)-1].median {
			b := blocks[len(blocks)-1]
			blocks = blocks[:len(blocks)-1]
			a := &blocks[len(blocks)-1]
			a.vals = append(a.vals, b.vals...)
			a.median = lowerMedian(a.vals)
		}
	}
	out := make([]float64, 0, len(vals))
	for _, b := range blocks {
		for range b.vals {
			out = append(out, b.median)
		}
	}
	return out
}

func lowerMedian(vals []float64) float64 {
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	return cp[(len(cp)-1)/2]
}

func dropBursts(rows []readingPoint) ([]readingPoint, int) {
	byDev := make(map[string][]int)
	for i, r := range rows {
		byDev[r.device] = append(byDev[r.device], i)
	}
	bad := make(map[int]bool)
	for _, idxs := range byDev {
		if len(idxs) < 3 {
			continue
		}
		run := []int{idxs[0]}
		flush := func() {
			if len(run) >= 3 {
				minV, maxV := rows[run[0]].used, rows[run[0]].used
				for _, j := range run[1:] {
					if rows[j].used < minV {
						minV = rows[j].used
					}
					if rows[j].used > maxV {
						maxV = rows[j].used
					}
				}
				if maxV-minV > 1.0 {
					for _, j := range run {
						bad[j] = true
					}
				}
			}
		}
		for _, idx := range idxs[1:] {
			if rows[idx].t-rows[run[len(run)-1]].t <= 2.0 {
				run = append(run, idx)
			} else {
				flush()
				run = []int{idx}
			}
		}
		flush()
	}
	if len(bad) == 0 {
		return rows, 0
	}
	out := make([]readingPoint, 0, len(rows)-len(bad))
	for i, r := range rows {
		if !bad[i] {
			out = append(out, r)
		}
	}
	return out, len(bad)
}

func splitDrops(rows []readingPoint) [][]readingPoint {
	var segs [][]readingPoint
	var cur []readingPoint
	for i, r := range rows {
		if len(cur) >= 2 {
			start := len(cur) - 5
			if start < 0 {
				start = 0
			}
			recent := make([]float64, len(cur)-start)
			for j := start; j < len(cur); j++ {
				recent[j-start] = cur[j].used
			}
			sort.Float64s(recent)
			level := recent[len(recent)/2]
			if r.used <= level-dropPoints {
				end := i + 5
				if end > len(rows) {
					end = len(rows)
				}
				ahead := make([]float64, end-i)
				for j := i; j < end; j++ {
					ahead[j-i] = rows[j].used
				}
				sort.Float64s(ahead)
				if ahead[len(ahead)/2] <= level-dropPoints {
					segs = append(segs, cur)
					cur = nil
				}
			}
		}
		cur = append(cur, r)
	}
	if len(cur) > 0 {
		segs = append(segs, cur)
	}
	return segs
}

func makeCycles(rows []readingPoint) []limitCycle {
	type cluster struct {
		rep  float64
		last float64
		rows []readingPoint
	}
	var clusters []*cluster
	var active []*cluster
	var noReset []readingPoint

	for _, r := range rows {
		if !r.hasReset {
			noReset = append(noReset, r)
			continue
		}
		var hit *cluster
		for _, c := range active {
			if math.Abs(c.rep-r.reset) <= resetTolSec {
				hit = c
				break
			}
		}
		if hit == nil {
			hit = &cluster{rep: r.reset}
			clusters = append(clusters, hit)
			active = append(active, hit)
		}
		hit.rows = append(hit.rows, r)
		hit.rep = r.reset
		hit.last = r.t
		if len(active) > 12 {
			filtered := active[:0]
			for _, c := range active {
				if r.t-c.last < 8*86400 {
					filtered = append(filtered, c)
				}
			}
			if len(filtered) > 12 {
				filtered = filtered[len(filtered)-12:]
			}
			active = filtered
		}
	}

	var groups [][]readingPoint
	for _, c := range clusters {
		groups = append(groups, c.rows)
	}
	if len(noReset) > 0 {
		groups = append(groups, noReset)
	}

	var cycles []limitCycle
	for _, g := range groups {
		for _, seg := range splitDrops(g) {
			vals := make([]float64, len(seg))
			planCounts := make(map[string]int)
			var resets []float64
			for i, r := range seg {
				vals[i] = r.used
				if r.plan != "" {
					planCounts[r.plan]++
				}
				if r.hasReset {
					resets = append(resets, r.reset)
				}
			}
			fit := IsotonicL1(vals)
			crossings := [][2]float64{{seg[0].t, fit[0]}}
			for i := 1; i < len(seg); i++ {
				if fit[i] > fit[i-1] {
					crossings = append(crossings, [2]float64{seg[i].t, fit[i]})
				}
			}
			bestPlan := ""
			bestCnt := 0
			for p, cnt := range planCounts {
				if cnt > bestCnt || (cnt == bestCnt && p < bestPlan) {
					bestPlan = p
					bestCnt = cnt
				}
			}
			c := limitCycle{
				start:     seg[0].t,
				end:       seg[len(seg)-1].t,
				first:     fit[0],
				maxVal:    fit[len(fit)-1],
				crossings: crossings,
				plan:      bestPlan,
				rows:      seg,
				fit:       fit,
			}
			if len(resets) > 0 {
				sort.Float64s(resets)
				c.reset = resets[len(resets)/2]
				c.hasReset = true
			}
			cycles = append(cycles, c)
		}
	}
	sort.Slice(cycles, func(i, j int) bool { return cycles[i].start < cycles[j].start })
	return cycles
}

func markCycleHits(cycles []limitCycle) {
	var usedStarts []float64
	for _, c := range cycles {
		if c.maxVal >= 1.0 {
			usedStarts = append(usedStarts, c.start)
		}
	}
	sort.Float64s(usedStarts)
	for i := range cycles {
		c := &cycles[i]
		if c.maxVal < hitPct {
			continue
		}
		for j, fv := range c.fit {
			if fv >= hitPct {
				c.hitT = c.rows[j].t
				c.hasHit = true
				break
			}
		}
		if !c.hasHit {
			continue
		}
		idx := sort.Search(len(usedStarts), func(k int) bool { return usedStarts[k] > c.hitT })
		var cand []float64
		if c.hasReset && c.reset > c.hitT {
			cand = append(cand, c.reset)
		}
		if idx < len(usedStarts) && usedStarts[idx] > c.hitT {
			cand = append(cand, usedStarts[idx])
		}
		if len(cand) > 0 {
			sort.Float64s(cand)
			c.resetActual = cand[0]
			c.hasActual = true
		}
	}
}

func intervalsOfCycle(c limitCycle, ci int) []limitInterval {
	if len(c.crossings) <= 2 {
		return nil
	}
	cr := c.crossings[1:]
	var out []limitInterval
	i := 0
	for i < len(cr)-1 {
		j := i + 1
		for j < len(cr)-1 && cr[j][1]-cr[i][1] < minStepPts-1e-9 {
			j++
		}
		d := cr[j][1] - cr[i][1]
		if d >= minStepPts-1e-9 {
			out = append(out, limitInterval{
				t0:     cr[i][0],
				t1:     cr[j][0],
				d:      d,
				models: make(map[string]float64),
				ci:     ci,
			})
		}
		i = j
	}
	return out
}

type weightedVal struct {
	v float64
	w float64
}

func weightedQuantile(vals []weightedVal, q float64) (float64, bool) {
	if len(vals) == 0 {
		return 0, false
	}
	cp := append([]weightedVal(nil), vals...)
	sort.Slice(cp, func(i, j int) bool { return cp[i].v < cp[j].v })
	var tot float64
	for _, x := range cp {
		tot += x.w
	}
	if tot <= 0 {
		return 0, false
	}
	var acc float64
	for _, x := range cp {
		acc += x.w
		if acc >= q*tot {
			return x.v, true
		}
	}
	return cp[len(cp)-1].v, true
}

// EstimateLimitValues computes list-price API dollars per 1% of each subscription plan window.
func EstimateLimitValues(readings []protocol.LimitReadingRecord, events []store.AnalyticsUsageRow) protocol.LimitValueResponse {
	if len(readings) == 0 {
		return protocol.LimitValueResponse{
			Rows:  []protocol.LimitValueRow{},
			Notes: []string{"No plan-limit readings recorded yet. Sync Codex rollouts, ~/.claude.json, or enable the Claude statusline / Antigravity quota collector to populate subscription value."},
		}
	}

	type seriesKey struct {
		prov string
		lid  string
		cls  string
	}
	series := make(map[seriesKey][]readingPoint)
	seen := make(map[string]bool)
	providers := make(map[string]bool)

	for _, r := range readings {
		prov := strings.ToLower(strings.TrimSpace(r.Provider))
		if prov == "" || r.UsedPercent < 0 || r.UsedPercent > 100.5 || r.Timestamp.IsZero() {
			continue
		}
		lid, cls, ok := canonWindow(prov, r.WindowName)
		if !ok {
			continue
		}
		sig := fmt.Sprintf("%s|%s|%s|%d|%.4f|%s|%s", prov, lid, cls, r.Timestamp.Unix(), r.UsedPercent, r.DeviceID, r.Source)
		if seen[sig] {
			continue
		}
		seen[sig] = true
		rp := readingPoint{
			t:       float64(r.Timestamp.Unix()),
			used:    r.UsedPercent,
			plan:    strings.ToLower(strings.TrimSpace(r.PlanType)),
			device:  r.DeviceID,
			source:  r.Source,
			session: r.SessionID,
		}
		if r.ResetsAt != nil && !r.ResetsAt.IsZero() {
			rp.reset = float64(r.ResetsAt.Unix())
			rp.hasReset = true
		}
		sk := seriesKey{prov: prov, lid: lid, cls: cls}
		series[sk] = append(series[sk], rp)
		providers[prov] = true
	}

	droppedBursts := 0
	for sk, pts := range series {
		sort.Slice(pts, func(i, j int) bool {
			if pts[i].t != pts[j].t {
				return pts[i].t < pts[j].t
			}
			return pts[i].used < pts[j].used
		})
		clean, nDrop := dropBursts(pts)
		droppedBursts += nDrop
		series[sk] = clean
	}

	type evRec struct {
		t        float64
		model    string
		cost     float64
		hasPrice bool
		device   string
		session  string
	}
	evByProv := make(map[string][]evRec)
	for _, e := range events {
		prov := providerOf(e.Harness, e.Model)
		if prov == "" || !providers[prov] {
			continue
		}
		evByProv[prov] = append(evByProv[prov], evRec{
			t:        float64(e.Timestamp.Unix()),
			model:    e.Model,
			cost:     e.EstimatedCostUSD,
			hasPrice: e.EstimatedCostUSD > 0 || (e.InputTokens == 0 && e.OutputTokens == 0),
			device:   e.DeviceID,
			session:  e.SessionID,
		})
	}
	for p := range evByProv {
		sort.Slice(evByProv[p], func(i, j int) bool { return evByProv[p][i].t < evByProv[p][j].t })
	}

	type groupKey struct {
		prov string
		plan string
		cls  string
		lid  string
	}
	groups := make(map[groupKey][]limitInterval)
	cycInfo := make(map[groupKey][]limitCycle)

	sks := make([]seriesKey, 0, len(series))
	for sk := range series {
		sks = append(sks, sk)
	}
	sort.Slice(sks, func(i, j int) bool {
		if sks[i].prov != sks[j].prov {
			return sks[i].prov < sks[j].prov
		}
		if sks[i].lid != sks[j].lid {
			return sks[i].lid < sks[j].lid
		}
		return sks[i].cls < sks[j].cls
	})

	type tcPair struct {
		t  float64
		ci int
	}
	type ivSpan struct {
		t0 float64
		t1 float64
		ci int
		k  int
	}

	for _, sk := range sks {
		cycles := makeCycles(series[sk])
		markCycleHits(cycles)

		hasCrossings := false
		for _, c := range cycles {
			if len(c.crossings) > 2 {
				hasCrossings = true
				break
			}
		}
		if !hasCrossings {
			for _, c := range cycles {
				gk := groupKey{prov: sk.prov, plan: c.plan, cls: sk.cls, lid: sk.lid}
				cycInfo[gk] = append(cycInfo[gk], c)
			}
			continue
		}

		bySess := make(map[string][]tcPair)
		byDev := make(map[string][]tcPair)
		civs := make([][]limitInterval, len(cycles))
		var spans []ivSpan
		var maxSpanLen float64

		for ci, c := range cycles {
			for _, r := range c.rows {
				if r.source == "codex-rollout" && r.session != "" {
					bySess[r.session] = append(bySess[r.session], tcPair{t: r.t, ci: ci})
				}
				if r.device != "" {
					byDev[r.device] = append(byDev[r.device], tcPair{t: r.t, ci: ci})
				}
			}
			ivs := intervalsOfCycle(c, ci)
			civs[ci] = ivs
			for k, iv := range ivs {
				spans = append(spans, ivSpan{t0: iv.t0, t1: iv.t1, ci: ci, k: k})
				if iv.t1-iv.t0 > maxSpanLen {
					maxSpanLen = iv.t1 - iv.t0
				}
			}
		}
		for k := range bySess {
			sort.Slice(bySess[k], func(i, j int) bool { return bySess[k][i].t < bySess[k][j].t })
		}
		for k := range byDev {
			sort.Slice(byDev[k], func(i, j int) bool { return byDev[k][i].t < byDev[k][j].t })
		}
		sort.Slice(spans, func(i, j int) bool { return spans[i].t0 < spans[j].t0 })

		nearest := func(lst []tcPair, t float64) (tcPair, bool) {
			if len(lst) == 0 {
				return tcPair{}, false
			}
			idx := sort.Search(len(lst), func(i int) bool { return lst[i].t >= t })
			bestIdx := -1
			for _, j := range []int{idx - 1, idx} {
				if j >= 0 && j < len(lst) {
					if bestIdx < 0 || math.Abs(lst[j].t-t) < math.Abs(lst[bestIdx].t-t) {
						bestIdx = j
					}
				}
			}
			return lst[bestIdx], true
		}

		findIV := func(ci int, t float64) *limitInterval {
			ivs := civs[ci]
			if len(ivs) == 0 {
				return nil
			}
			k := sort.Search(len(ivs), func(i int) bool { return ivs[i].t0 > t }) - 1
			if k >= 0 && t < ivs[k].t1 {
				return &ivs[k]
			}
			return nil
		}

		evs := evByProv[sk.prov]
		if len(spans) > 0 && len(evs) > 0 {
			loT := spans[0].t0
			hiT := spans[0].t1
			for _, sp := range spans {
				if sp.t1 > hiT {
					hiT = sp.t1
				}
			}
			loIdx := sort.Search(len(evs), func(i int) bool { return evs[i].t >= loT })
			for _, e := range evs[loIdx:] {
				if e.t > hiT {
					break
				}
				if !scopeMatch(sk.prov, sk.lid, e.model) {
					continue
				}
				var iv *limitInterval
				ci := -1
				if sl := bySess[e.session]; len(sl) > 0 {
					if nb, ok := nearest(sl, e.t); ok {
						ci = nb.ci
					}
				} else if dl := byDev[e.device]; len(dl) > 0 {
					if nb, ok := nearest(dl, e.t); ok && math.Abs(nb.t-e.t) <= linkGapSec {
						ci = nb.ci
					}
				}
				if ci >= 0 {
					iv = findIV(ci, e.t)
				} else {
					j := sort.Search(len(spans), func(i int) bool { return spans[i].t0 > e.t }) - 1
					var cands []*limitInterval
					for j >= 0 && spans[j].t0 >= e.t-maxSpanLen {
						if e.t < spans[j].t1 {
							cands = append(cands, &civs[spans[j].ci][spans[j].k])
						}
						j--
					}
					if len(cands) == 1 {
						iv = cands[0]
					} else if len(cands) > 1 {
						for _, c := range cands {
							c.amb += e.cost
						}
						continue
					}
				}
				if iv == nil {
					continue
				}
				iv.n++
				if !e.hasPrice {
					iv.unpriced++
				} else {
					iv.cost += e.cost
					iv.models[e.model] += e.cost
				}
			}
		}

		for ci, c := range cycles {
			gk := groupKey{prov: sk.prov, plan: c.plan, cls: sk.cls, lid: sk.lid}
			cycInfo[gk] = append(cycInfo[gk], c)
			groups[gk] = append(groups[gk], civs[ci]...)
		}
	}

	allKeysMap := make(map[groupKey]bool)
	for gk := range groups {
		allKeysMap[gk] = true
	}
	for gk := range cycInfo {
		allKeysMap[gk] = true
	}

	var rowsOut []protocol.LimitValueRow
	for gk := range allKeysMap {
		ivs := groups[gk]
		var activeCycles []limitCycle
		var hits []limitCycle
		for _, c := range cycInfo[gk] {
			if c.maxVal > 0 {
				activeCycles = append(activeCycles, c)
				if c.hasHit {
					hits = append(hits, c)
				}
			}
		}
		if len(ivs) == 0 && len(hits) == 0 {
			continue
		}

		var movement float64
		for _, iv := range ivs {
			movement += iv.d
		}
		plan := gk.plan
		if plan == "" {
			plan = "unknown"
		}
		row := protocol.LimitValueRow{
			Provider: gk.prov,
			Plan:     plan,
			Window:   gk.cls,
			Limit:    gk.lid,
			Hits: protocol.LimitValueHits{
				N:  len(hits),
				Of: len(activeCycles),
			},
		}
		if len(activeCycles) > 0 {
			minS, maxE := activeCycles[0].start, activeCycles[0].end
			for _, c := range activeCycles[1:] {
				if c.start < minS {
					minS = c.start
				}
				if c.end > maxE {
					maxE = c.end
				}
			}
			row.Period = []string{
				time.Unix(int64(minS), 0).UTC().Format("2006-01-02"),
				time.Unix(int64(maxE), 0).UTC().Format("2006-01-02"),
			}
		}
		var leftHours []float64
		early := 0
		for _, c := range hits {
			if c.hasActual {
				leftHours = append(leftHours, (c.resetActual-c.hitT)/3600.0)
				if c.hasReset && c.resetActual < c.reset-3600.0 {
					early++
				}
			}
		}
		if len(leftHours) > 0 {
			var sum float64
			for _, h := range leftHours {
				sum += h
			}
			avg := roundTo(sum/float64(len(leftHours)), 1)
			row.Hits.HoursToReset = &avg
		}
		row.Hits.ResetEarly = early

		// Detect dense cycles (mostly 1-point steps)
		type stepStat struct{ one, total int }
		stepMap := make(map[int]*stepStat)
		for _, iv := range ivs {
			st := stepMap[iv.ci]
			if st == nil {
				st = &stepStat{}
				stepMap[iv.ci] = st
			}
			if iv.d <= minStepPts+1e-9 {
				st.one++
			}
			st.total++
		}
		dense := make(map[int]bool, len(stepMap))
		for ci, st := range stepMap {
			dense[ci] = float64(st.one) >= 0.7*float64(st.total)
		}

		excl := make(map[string]float64)
		var cand []limitInterval
		for _, iv := range ivs {
			switch {
			case dense[iv.ci] && iv.d >= jumpPts:
				excl["unexplained"] += iv.d
			case iv.n > 0 && float64(iv.unpriced)/float64(iv.n) > unpricedMax:
				excl["unpriced"] += iv.d
			case iv.amb > 0 && iv.amb > 0.1*iv.cost:
				excl["ambiguous"] += iv.d
			default:
				cand = append(cand, iv)
			}
		}

		type pricedPt struct {
			t    float64
			rate float64
			cost float64
		}
		var priced []pricedPt
		for _, iv := range cand {
			if iv.cost > 0 {
				priced = append(priced, pricedPt{t: iv.t0, rate: iv.cost / iv.d, cost: iv.cost})
			}
		}
		sort.Slice(priced, func(i, j int) bool { return priced[i].t < priced[j].t })

		refCache := make(map[int64]float64)
		var kept []limitInterval
		for _, iv := range cand {
			r := iv.cost / iv.d
			dk := int64(iv.t0 / 86400.0)
			med, ok := refCache[dk]
			if !ok {
				loI := sort.Search(len(priced), func(i int) bool { return priced[i].t >= iv.t0-refDays*86400 })
				hiI := sort.Search(len(priced), func(i int) bool { return priced[i].t > iv.t0+refDays*86400 })
				wv := make([]weightedVal, 0, hiI-loI)
				for _, x := range priced[loI:hiI] {
					wv = append(wv, weightedVal{v: x.rate, w: x.cost})
				}
				med, _ = weightedQuantile(wv, 0.5)
				refCache[dk] = med
			}
			if med <= 0 || r < lowRatio*med {
				excl["unexplained"] += iv.d
			} else if r > highRatio*med {
				excl["excess"] += iv.d
			} else {
				kept = append(kept, iv)
			}
		}

		var pctMatched, costMatched float64
		for _, iv := range kept {
			pctMatched += iv.d
			costMatched += iv.cost
		}
		row.PctMoved = roundTo(movement, 1)
		row.PctMatched = roundTo(pctMatched, 1)
		row.CostMatched = roundTo(costMatched, 2)
		if movement > 0 && len(excl) > 0 {
			aside := make(map[string]float64)
			for _, k := range []string{"unexplained", "unpriced", "excess", "ambiguous"} {
				if excl[k] > 0 {
					aside[k] = roundTo(excl[k]/movement, 3)
				}
			}
			if len(aside) > 0 {
				row.SetAside = aside
			}
		}

		if pctMatched < 1.0 {
			row.Confidence = "none"
			if len(ivs) == 0 {
				row.Why = "no crossings of a whole point were recorded"
			} else if excl["unpriced"] >= 0.5*movement {
				row.Why = "models moving this limit have no list price"
			} else {
				row.Why = "limit moved without matching local usage"
			}
			rowsOut = append(rowsOut, row)
			continue
		}

		v := costMatched / pctMatched
		usdPerPct := roundTo(v, 3)
		fullWin := math.Round(100.0 * v)
		row.USDPerPct = &usdPerPct
		row.FullWindowUSD = &fullWin
		row.Intervals = len(kept)

		perCycle := make(map[int][2]float64)
		for _, iv := range kept {
			cur := perCycle[iv.ci]
			cur[0] += iv.cost
			cur[1] += iv.d
			perCycle[iv.ci] = cur
		}
		var pc []weightedVal
		for _, pair := range perCycle {
			if pair[1] > 0 {
				pc = append(pc, weightedVal{v: pair[0] / pair[1], w: pair[1]})
			}
		}
		p25, _ := weightedQuantile(pc, 0.25)
		p75, _ := weightedQuantile(pc, 0.75)
		row.Spread = []float64{roundTo(p25, 3), roundTo(p75, 3)}
		row.CyclesUsed = len(pc)

		rel := 0.0
		if v > 0 {
			rel = (p75 - p25) / v
		}
		conf := 0
		if pctMatched >= 100 && len(pc) >= 4 && rel < 0.6 {
			conf = 2
		} else if pctMatched >= 20 && len(pc) >= 2 && rel < 1.2 {
			conf = 1
		}
		var shareAside float64
		for _, val := range row.SetAside {
			shareAside += val
		}
		if shareAside > 0.5 && conf > 1 {
			conf = 1
		}
		if shareAside > 0.8 {
			conf = 0
		}
		row.Confidence = []string{"low", "medium", "high"}[conf]

		// Per-model dominant intervals (>=80% cost)
		type mStat struct {
			cost float64
			pts  float64
		}
		mm := make(map[string]*mStat)
		for _, iv := range kept {
			if iv.cost <= 0 || len(iv.models) == 0 {
				continue
			}
			topM := ""
			topC := 0.0
			for m, c := range iv.models {
				if c > topC {
					topC = c
					topM = m
				}
			}
			if topM != "" && topC >= dominantShr*iv.cost {
				st := mm[topM]
				if st == nil {
					st = &mStat{}
					mm[topM] = st
				}
				st.cost += iv.cost
				st.pts += iv.d
			}
		}
		var domPts float64
		for m, st := range mm {
			domPts += st.pts
			if st.pts >= 5 {
				row.Models = append(row.Models, protocol.LimitValueModel{
					Model:     m,
					USDPerPct: roundTo(st.cost/st.pts, 3),
					Points:    roundTo(st.pts, 1),
				})
			}
		}
		sort.Slice(row.Models, func(i, j int) bool { return row.Models[i].Points > row.Models[j].Points })
		if len(row.Models) > 5 {
			row.Models = row.Models[:5]
		}
		if len(row.Models) == 0 {
			row.ModelsNote = "no single model led enough intervals (5 pts) to rate alone"
		} else if domPts < 0.5*pctMatched {
			row.ModelsNote = fmt.Sprintf("only %d%% of matched points came from single-model intervals", int(math.Round(100*domPts/pctMatched)))
		}

		// Per-month trend
		ms := make(map[string]*mStat)
		for _, iv := range kept {
			mo := time.Unix(int64(iv.t0), 0).UTC().Format("2006-01")
			st := ms[mo]
			if st == nil {
				st = &mStat{}
				ms[mo] = st
			}
			st.cost += iv.cost
			st.pts += iv.d
		}
		for mo, st := range ms {
			if st.pts >= 10 {
				row.Months = append(row.Months, protocol.LimitValueMonth{
					Month:     mo,
					USDPerPct: roundTo(st.cost/st.pts, 3),
					Points:    roundTo(st.pts, 1),
				})
			}
		}
		sort.Slice(row.Months, func(i, j int) bool { return row.Months[i].Month < row.Months[j].Month })
		if len(row.Months) > 6 {
			row.Months = row.Months[len(row.Months)-6:]
		}

		rowsOut = append(rowsOut, row)
	}

	sort.Slice(rowsOut, func(i, j int) bool {
		a, b := rowsOut[i], rowsOut[j]
		if (a.USDPerPct == nil) != (b.USDPerPct == nil) {
			return a.USDPerPct != nil
		}
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		if (a.Window == "weekly") != (b.Window == "weekly") {
			return a.Window == "weekly"
		}
		return a.PctMatched > b.PctMatched
	})

	var notes []string
	if droppedBursts > 0 {
		notes = append(notes, fmt.Sprintf("%d burst-replayed readings from forked or resumed sessions were filtered out.", droppedBursts))
	}
	return protocol.LimitValueResponse{
		Rows:  rowsOut,
		Notes: notes,
	}
}

// SummarizeLimitHits collapses logged limit hits into blocks and supplements them
// with reading-inferred hits when no logged hits exist for a provider/window.
func SummarizeLimitHits(logged []protocol.LimitEventRecord, readings []protocol.LimitReadingRecord, winStart, winEnd time.Time) []protocol.LimitHitSummary {
	type key struct {
		prov  string
		span  string
		basis string
	}
	normalizeSpan := func(w string) string {
		lw := strings.ToLower(w)
		switch {
		case strings.Contains(lw, "five_hour") || strings.Contains(lw, "5h") || strings.Contains(lw, "session") || strings.Contains(lw, "300m") || strings.Contains(lw, "299m"):
			return "5h"
		case strings.Contains(lw, "seven_day") || strings.Contains(lw, "weekly") || strings.Contains(lw, "10080m") || strings.Contains(lw, "10079m"):
			return "weekly"
		default:
			if lw == "" {
				return "limit"
			}
			return lw
		}
	}

	agg := make(map[key]*protocol.LimitHitSummary)

	// Collapse logged hits into blocks (within 10m reset or 30m gap per provider/span/device)
	sortedLogged := append([]protocol.LimitEventRecord(nil), logged...)
	sort.Slice(sortedLogged, func(i, j int) bool { return sortedLogged[i].Timestamp.Before(sortedLogged[j].Timestamp) })
	lastBlockTS := make(map[string]time.Time)
	lastBlockReset := make(map[string]time.Time)

	for _, ev := range sortedLogged {
		if ev.Kind != "hit" || ev.Timestamp.IsZero() {
			continue
		}
		prov := strings.ToLower(strings.TrimSpace(ev.Provider))
		span := normalizeSpan(ev.WindowName)
		bKey := prov + "|" + span + "|" + ev.DeviceID
		merged := false
		if ev.ResetsAt != nil && !ev.ResetsAt.IsZero() {
			if prevR, ok := lastBlockReset[bKey]; ok && ev.ResetsAt.Sub(prevR).Abs() <= 10*time.Minute {
				merged = true
			}
		} else if prevT, ok := lastBlockTS[bKey]; ok && ev.Timestamp.Sub(prevT) <= 30*time.Minute {
			merged = true
		}
		if merged {
			lastBlockTS[bKey] = ev.Timestamp
			continue
		}
		lastBlockTS[bKey] = ev.Timestamp
		if ev.ResetsAt != nil {
			lastBlockReset[bKey] = *ev.ResetsAt
		}
		k := key{prov: prov, span: span, basis: "logged"}
		s := agg[k]
		if s == nil {
			s = &protocol.LimitHitSummary{Provider: prov, Window: span, Basis: "logged"}
			agg[k] = s
		}
		s.Hits++
		if !ev.Timestamp.Before(winStart) && ev.Timestamp.Before(winEnd) {
			s.HitsWin++
		}
		d := ev.Timestamp.UTC().Format("2006-01-02")
		if d > s.Last {
			s.Last = d
		}
	}

	// Infer reading hits (>=99.5% transition after <99.5%) per series
	sortedReads := append([]protocol.LimitReadingRecord(nil), readings...)
	sort.Slice(sortedReads, func(i, j int) bool { return sortedReads[i].Timestamp.Before(sortedReads[j].Timestamp) })
	wasFull := make(map[string]bool)
	for _, r := range sortedReads {
		prov := strings.ToLower(strings.TrimSpace(r.Provider))
		_, cls, ok := canonWindow(prov, r.WindowName)
		if !ok {
			continue
		}
		sKey := prov + "|" + r.WindowName + "|" + r.DeviceID + "|" + r.Source
		full := r.UsedPercent >= hitPct
		if full && !wasFull[sKey] {
			k := key{prov: prov, span: cls, basis: "reading"}
			s := agg[k]
			if s == nil {
				s = &protocol.LimitHitSummary{Provider: prov, Window: cls, Basis: "reading"}
				agg[k] = s
			}
			s.Hits++
			if !r.Timestamp.Before(winStart) && r.Timestamp.Before(winEnd) {
				s.HitsWin++
			}
			d := r.Timestamp.UTC().Format("2006-01-02")
			if d > s.Last {
				s.Last = d
			}
		}
		wasFull[sKey] = full
	}

	var out []protocol.LimitHitSummary
	for k, s := range agg {
		if k.basis == "reading" {
			if _, hasLogged := agg[key{prov: k.prov, span: k.span, basis: "logged"}]; hasLogged {
				continue
			}
		}
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Hits != out[j].Hits {
			return out[i].Hits > out[j].Hits
		}
		return out[i].Provider < out[j].Provider
	})
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

func roundTo(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}
