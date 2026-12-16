import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { Filters, TimeseriesPoint, TimeseriesResponse } from '../types'
import { api, tzOffsetMinutes } from '../api'
import { useAsync, usePersistentState } from '../hooks'
import { fmtCompact, fmtInt, fmtUSD } from '../format'
import { Empty, ErrorBox, Segmented, Spinner } from './ui'

export type HeatmapMetric = 'tokens' | 'cost' | 'calls' | 'sessions'

const HEATMAP_METRICS: readonly HeatmapMetric[] = ['tokens', 'cost', 'calls', 'sessions']
const DAY_MS = 86_400_000
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
const DOW_SHORT = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
const DOW_FULL = ['Sundays', 'Mondays', 'Tuesdays', 'Wednesdays', 'Thursdays', 'Fridays', 'Saturdays']

interface DayDatum {
  i: number
  t: number // UTC midnight timestamp representing local calendar date
  d: string // YYYY-MM-DD
  tokens: number
  cost: number
  calls: number
  sessions: number
  active: boolean
  dow: number // 0=Sun..6=Sat
  col: number
}

interface MetricSpec {
  label: string
  short: string
  unit: string
  fmt: (n: number) => string
  fmtAxis: (n: number) => string
}

const METRIC_SPEC: Record<HeatmapMetric, MetricSpec> = {
  tokens: {
    label: 'Tokens',
    short: 'Tokens',
    unit: 'tokens',
    fmt: (n) => fmtCompact(n),
    fmtAxis: (n) => fmtCompact(n),
  },
  cost: {
    label: 'Cost',
    short: 'Cost',
    unit: '',
    fmt: (n) => fmtUSD(n, n >= 1000 ? 0 : 2),
    fmtAxis: (n) => '$' + fmtCompact(n),
  },
  calls: {
    label: 'API calls',
    short: 'Calls',
    unit: 'calls',
    fmt: (n) => fmtInt(n),
    fmtAxis: (n) => fmtCompact(n),
  },
  sessions: {
    label: 'Sessions',
    short: 'Sessions',
    unit: 'sessions',
    fmt: (n) => fmtInt(n),
    fmtAxis: (n) => fmtCompact(n),
  },
}

function parseISODateUTC(s: string): number | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s.trim())
  if (!m) return null
  return Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]))
}

function toISODateUTC(t: number): string {
  return new Date(t).toISOString().slice(0, 10)
}

function fmtShortDate(t: number): string {
  const d = new Date(t)
  return `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}`
}

function fmtFullDate(t: number): string {
  const d = new Date(t)
  return `${DOW_SHORT[d.getUTCDay()]}, ${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}, ${d.getUTCFullYear()}`
}

function localMidnightISO(utcDateMs: number, endOfDay = false): string {
  const d = new Date(utcDateMs)
  const local = endOfDay
    ? new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate(), 23, 59, 59, 999)
    : new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate(), 0, 0, 0, 0)
  return local.toISOString()
}

function quantile(sorted: number[], q: number): number {
  if (!sorted.length) return 0
  const p = (sorted.length - 1) * q
  const lo = Math.floor(p)
  const hi = Math.ceil(p)
  return sorted[lo] + (sorted[hi] - sorted[lo]) * (p - lo)
}

function computeThresholds(days: DayDatum[], m: HeatmapMetric): [number, number, number] {
  const active = days
    .map((x) => x[m])
    .filter((v) => v > 0)
    .sort((a, b) => a - b)
  if (!active.length) return [1, 1, 1]
  return [quantile(active, 0.25), quantile(active, 0.5), quantile(active, 0.75)]
}

function heatLevel(v: number, th: [number, number, number]): 0 | 1 | 2 | 3 | 4 {
  if (v <= 0) return 0
  if (v < th[0]) return 1
  if (v < th[1]) return 2
  if (v < th[2]) return 3
  return 4
}

function metricSum(arr: DayDatum[], m: HeatmapMetric): number {
  let total = 0
  for (const x of arr) total += x[m]
  return total
}

function withUnit(m: HeatmapMetric, v: number): string {
  const spec = METRIC_SPEC[m]
  return spec.unit ? `${spec.fmt(v)} ${spec.unit}` : spec.fmt(v)
}

function r1(n: number): number {
  return Math.round(n * 10) / 10
}

type HoverTarget =
  | { kind: 'day'; index: number; x: number; y: number }
  | { kind: 'week'; col: number; x: number; y: number }
  | { kind: 'dow'; dow: number; x: number; y: number }

export default function ActivityHeatmap({ filters, refreshKey }: { filters: Filters; refreshKey: number }) {
  const [metric, setMetric] = usePersistentState<HeatmapMetric>('ail-heatmap-metric', 'tokens', HEATMAP_METRICS)
  const [hover, setHover] = useState<HoverTarget | null>(null)
  const [pinnedDay, setPinnedDay] = useState<number | null>(null)
  const [scrollEl, setScrollEl] = useState<HTMLDivElement | null>(null)
  const cardBodyRef = useRef<HTMLDivElement>(null)
  const [containerW, setContainerW] = useState(980)

  // Determine the trailing 52-week grid window anchored to today (or to custom.to if older than 1 year).
  const todayUTC = useMemo(() => {
    const now = new Date()
    return Date.UTC(now.getFullYear(), now.getMonth(), now.getDate())
  }, [refreshKey])

  const customToUTC = filters.range === 'custom' && filters.to ? parseISODateUTC(filters.to) : null
  const endUTC = customToUTC !== null && customToUTC < todayUTC - 364 * DAY_MS ? customToUTC : todayUTC
  const win0UTC = endUTC - 364 * DAY_MS
  const grid0UTC = win0UTC - new Date(win0UTC).getUTCDay() * DAY_MS
  const isHistoricalWindow = endUTC < todayUTC

  const dimKey = `${filters.harness}|${filters.model}|${filters.device}|${filters.project}|${grid0UTC}|${isHistoricalWindow ? endUTC : 'now'}`

  const res = useAsync<TimeseriesResponse>(
    () => {
      const params = new URLSearchParams()
      params.set('bucket', 'day')
      params.set('tz_offset', String(tzOffsetMinutes()))
      params.set('from', localMidnightISO(grid0UTC, false))
      if (isHistoricalWindow) {
        params.set('to', localMidnightISO(endUTC, true))
      }
      if (filters.harness) params.set('harness', filters.harness)
      if (filters.model) params.set('model', filters.model)
      if (filters.device) params.set('device', filters.device)
      if (filters.project) params.set('project', filters.project)
      return api.getCached<TimeseriesResponse>('/api/timeseries', params, refreshKey)
    },
    [dimKey, refreshKey],
  )

  useLayoutEffect(() => {
    if (!scrollEl) return
    const update = () => {
      const w = Math.floor(scrollEl.clientWidth)
      if (w > 0) setContainerW(w)
    }
    update()
    const obs = new ResizeObserver(update)
    obs.observe(scrollEl)
    return () => obs.disconnect()
  }, [scrollEl])

  // On narrow viewports where the grid scrolls horizontally, start scrolled to the most recent weeks.
  useEffect(() => {
    if (!scrollEl) return
    if (scrollEl.scrollWidth > scrollEl.clientWidth + 2) {
      scrollEl.scrollLeft = scrollEl.scrollWidth
    }
  }, [scrollEl, containerW, res.data])

  const points: TimeseriesPoint[] = useMemo(() => res.data?.points ?? [], [res.data])

  const { days, ncol, monthTicks, hasAnyActivity } = useMemo(() => {
    const byDate = new Map<string, TimeseriesPoint>()
    for (const p of points) {
      if (p.bucket) byDate.set(p.bucket, p)
    }
    const list: DayDatum[] = []
    let anyActive = false
    for (let t = grid0UTC, i = 0; t <= endUTC; t += DAY_MS, i++) {
      const d = toISODateUTC(t)
      const p = byDate.get(d)
      const tokens = p?.total_tokens ?? 0
      const cost = p?.estimated_cost_usd ?? 0
      const calls = p?.api_call_count ?? 0
      const sessions = p?.session_count ?? 0
      const active = tokens > 0 || sessions > 0 || calls > 0
      if (active) anyActive = true
      list.push({
        i,
        t,
        d,
        tokens,
        cost,
        calls,
        sessions,
        active,
        dow: new Date(t).getUTCDay(),
        col: Math.floor(i / 7),
      })
    }
    const cols = list.length ? list[list.length - 1].col + 1 : 0
    const ticks: { col: number; label: string }[] = []
    let lastMo = -1
    for (let c = 0; c < cols; c++) {
      const x = list[c * 7]
      if (!x) continue
      const dt = new Date(x.t)
      const mo = dt.getUTCMonth()
      if (mo !== lastMo) {
        if (c > 0 || dt.getUTCDate() <= 7) {
          ticks.push({ col: c, label: MONTHS[mo] })
        }
        lastMo = mo
      }
    }
    if (ticks.length > 1 && ticks[1].col - ticks[0].col < 3) {
      ticks.shift()
    }
    return { days: list, ncol: cols, monthTicks: ticks, hasAnyActivity: anyActive }
  }, [points, grid0UTC, endUTC])

  // Map the global dashboard filter range onto [r0Idx, r1Idx] inside the 53-week grid.
  const { r0Idx, r1Idx, rangeLabel } = useMemo(() => {
    if (!days.length) return { r0Idx: 0, r1Idx: 0, rangeLabel: 'Full year' }
    const lastIdx = days.length - 1
    let startT = days[0].t
    let endT = endUTC
    let label = 'Full year'

    switch (filters.range) {
      case '24h':
        startT = endUTC - DAY_MS
        label = 'Last 24 hours'
        break
      case '7d':
        startT = endUTC - 6 * DAY_MS
        label = 'Last 7 days'
        break
      case '30d':
        startT = endUTC - 29 * DAY_MS
        label = 'Last 30 days'
        break
      case '90d':
        startT = endUTC - 89 * DAY_MS
        label = 'Last 90 days'
        break
      case 'custom': {
        const cf = filters.from ? parseISODateUTC(filters.from) : null
        const ct = filters.to ? parseISODateUTC(filters.to) : null
        if (cf !== null) startT = cf
        if (ct !== null) endT = ct
        label = 'Custom range'
        break
      }
      default:
        startT = days[0].t
        endT = endUTC
        label = 'Full year'
        break
    }

    let i0 = 0
    while (i0 < lastIdx && days[i0].t < startT) i0++
    let i1 = lastIdx
    while (i1 > i0 && days[i1].t > endT) i1--
    return { r0Idx: i0, r1Idx: i1, rangeLabel: label }
  }, [days, endUTC, filters.range, filters.from, filters.to])

  const thresholds = useMemo(() => computeThresholds(days, metric), [days, metric])

  const { weeks, wkVals, wkMax, rangeDays, dowAvg, dowMax, dowPeak, rangeTotal, rangeCost, rangeTokens, activeInRange } = useMemo(() => {
    const wks: DayDatum[][] = Array.from({ length: ncol }, (_, c) => days.slice(c * 7, c * 7 + 7))
    const wv = wks.map((w) => metricSum(w, metric))
    const wMax = Math.max(...wv, 1)
    const rDays = days.slice(r0Idx, r1Idx + 1)
    const dAvg = [0, 1, 2, 3, 4, 5, 6].map((dow) => {
      const ds = rDays.filter((x) => x.dow === dow)
      return ds.length ? metricSum(ds, metric) / ds.length : 0
    })
    const dMax = Math.max(...dAvg, 1)
    let peakIdx = 0
    for (let k = 1; k < 7; k++) {
      if (dAvg[k] > dAvg[peakIdx]) peakIdx = k
    }
    const rTot = metricSum(rDays, metric)
    const rCost = metricSum(rDays, 'cost')
    const rTok = metricSum(rDays, 'tokens')
    const actCount = rDays.filter((x) => x.active).length
    return {
      weeks: wks,
      wkVals: wv,
      wkMax: wMax,
      rangeDays: rDays,
      dowAvg: dAvg,
      dowMax: dMax,
      dowPeak: peakIdx,
      rangeTotal: rTot,
      rangeCost: rCost,
      rangeTokens: rTok,
      activeInRange: actCount,
    }
  }, [days, ncol, metric, r0Idx, r1Idx])

  // Clear pinned day if data/range resets out of bounds.
  useEffect(() => {
    setPinnedDay(null)
    setHover(null)
  }, [dimKey])

  // Geometry: scale smoothly from mobile min-width (680px scrollable) up to the centered 980px stage.
  const svgW = Math.max(680, Math.min(containerW, 980))
  const L = 30
  const R = svgW >= 900 ? 96 : 84
  const TB = 34
  const TM = 15
  const pitch = ncol > 0 ? (svgW - L - R) / ncol : 12
  const gap = Math.max(2.2, Math.min(3.5, pitch * 0.2))
  const cell = Math.max(7, pitch - gap)
  const gridTop = TB + TM
  const gridH = 7 * pitch
  const svgH = gridTop + gridH + 22

  const c0 = days[r0Idx]?.col ?? 0
  const c1 = days[r1Idx]?.col ?? Math.max(0, ncol - 1)
  const xa = L + c0 * pitch
  const xb = L + c1 * pitch + cell
  const yb = gridTop + gridH + 4
  const anchorEnd = xa > svgW * 0.45

  const bx = svgW - R + 12
  const bw = R - 14 - 24

  const spec = METRIC_SPEC[metric]
  const legendRanges = [
    'No activity',
    `< ${spec.fmtAxis(thresholds[0])}`,
    `${spec.fmtAxis(thresholds[0])}–${spec.fmtAxis(thresholds[1])}`,
    `${spec.fmtAxis(thresholds[1])}–${spec.fmtAxis(thresholds[2])}`,
    `≥ ${spec.fmtAxis(thresholds[2])}`,
  ]

  const updateTooltipPos = (target: HoverTarget['kind'], id: number, el: SVGElement) => {
    const body = cardBodyRef.current
    if (!body) return
    const br = body.getBoundingClientRect()
    const er = el.getBoundingClientRect()
    const cx = er.left - br.left + er.width / 2
    const cy = er.top - br.top
    if (target === 'day') setHover({ kind: 'day', index: id, x: cx, y: cy })
    else if (target === 'week') setHover({ kind: 'week', col: id, x: cx, y: cy })
    else setHover({ kind: 'dow', dow: id, x: cx, y: cy })
  }

  const activeDay = hover?.kind === 'day' ? days[hover.index] : pinnedDay !== null ? days[pinnedDay] : null
  const rangeWord =
    filters.range === 'all'
      ? 'full year'
      : filters.range === 'custom'
        ? 'selected range'
        : `last ${filters.range}`

  return (
    <section className="card heatmap-card">
      <div className="heatmap-stage">
        <header className="card-head heatmap-head">
          <h3>Year in activity</h3>
          <div className="card-actions">
            <Segmented
              size="sm"
              value={metric}
              onChange={setMetric}
              options={[
                { value: 'tokens', label: 'Tokens' },
                { value: 'cost', label: 'Cost' },
                { value: 'calls', label: 'Calls' },
                { value: 'sessions', label: 'Sessions' },
              ]}
            />
          </div>
        </header>
        {res.error && !res.data ? (
          <ErrorBox error={res.error} onRetry={res.reload} />
        ) : !res.data ? (
          <div className="heatmap-placeholder">
            <Spinner label="Loading yearly activity…" />
          </div>
        ) : !hasAnyActivity ? (
          <Empty title="No activity in the trailing year" icon="activity" />
        ) : (
          <div
            ref={cardBodyRef}
            className={`heatmap-body ${res.loading ? 'is-loading' : ''}`}
            onMouseLeave={() => setHover(null)}
          >
            <div className="heatmap-summary">
              <span className="heatmap-summary-big">
                {spec.fmt(rangeTotal)}
                {spec.unit && <span className="heatmap-summary-unit"> {spec.unit}</span>}
              </span>
              <span>
                <b>{fmtInt(activeInRange)}</b>/{fmtInt(rangeDays.length)} active days
              </span>
              {metric === 'cost' ? (
                <span>
                  <b>{fmtCompact(rangeTokens)}</b> tokens
                </span>
              ) : (
                <span>
                  <b>{fmtUSD(rangeCost, rangeCost >= 1000 ? 0 : 2)}</b> est. cost
                </span>
              )}
              {activeInRange > 0 && (
                <span>
                  busiest weekday <b>{DOW_SHORT[dowPeak]}</b>
                </span>
              )}
            </div>

            <div ref={setScrollEl} className="heatmap-scroll">
            <svg
              width={svgW}
              height={r1(svgH)}
              viewBox={`0 0 ${svgW} ${r1(svgH)}`}
              className="heatmap-svg"
              role="img"
              aria-label={`Trailing year daily ${spec.label.toLowerCase()} activity heatmap`}
            >
              {/* Highlighted active-range background */}
              <rect
                className="hm-range-bg"
                x={r1(xa - 2)}
                y={0}
                width={r1(xb - xa + 4)}
                height={r1(gridTop + gridH + 1)}
                rx={5}
              />

              {/* Top weekly total sparkbars */}
              <text className="hm-ax" x={0} y={10}>
                Wk
              </text>
              {wkVals.map((v, c) => {
                const h = v > 0 ? Math.max(1.5, (v / wkMax) * (TB - 6)) : 0
                const anyIn = weeks[c]?.some((x) => x.i >= r0Idx && x.i <= r1Idx) ?? false
                const isHovered = hover?.kind === 'week' && hover.col === c
                return (
                  <g key={c}>
                    <rect
                      className={`hm-wk-bar${anyIn ? '' : ' out'}${isHovered ? ' hover' : ''}`}
                      x={r1(L + c * pitch)}
                      y={r1(TB - 3 - h)}
                      width={r1(cell)}
                      height={r1(h)}
                      rx={1.5}
                    />
                    <rect
                      className="hm-hit"
                      x={r1(L + c * pitch)}
                      y={0}
                      width={r1(pitch)}
                      height={TB}
                      onMouseEnter={(e) => updateTooltipPos('week', c, e.currentTarget)}
                    />
                  </g>
                )
              })}

              {/* Month labels */}
              {monthTicks.map((k) => (
                <text key={`${k.col}-${k.label}`} className="hm-ax" x={r1(L + k.col * pitch)} y={TB + 10}>
                  {k.label}
                </text>
              ))}

              {/* Weekday row labels */}
              {[1, 3, 5].map((r) => (
                <text key={r} className="hm-ax" x={0} y={r1(gridTop + r * pitch + cell - 1.5)}>
                  {DOW_SHORT[r]}
                </text>
              ))}

              {/* Daily heatmap cells */}
              {days.map((x) => {
                const inRange = x.i >= r0Idx && x.i <= r1Idx
                const lvl = heatLevel(x[metric], thresholds)
                const isPinned = pinnedDay === x.i
                return (
                  <rect
                    key={x.d}
                    className={`hm-cell hm-l${lvl}${inRange ? '' : ' dim'}${isPinned ? ' pinned' : ''}`}
                    x={r1(L + x.col * pitch)}
                    y={r1(gridTop + x.dow * pitch)}
                    width={r1(cell)}
                    height={r1(cell)}
                    rx={Math.min(3, Math.max(2, r1(cell * 0.18)))}
                    onMouseEnter={(e) => updateTooltipPos('day', x.i, e.currentTarget)}
                    onClick={() => setPinnedDay((prev) => (prev === x.i ? null : x.i))}
                  />
                )
              })}

              {/* Right-hand weekday average sparkbars */}
              <text className="hm-ax" x={bx} y={TB + 10}>
                avg/day
              </text>
              {dowAvg.map((v, k) => {
                const y = gridTop + k * pitch
                const barW = v > 0 ? Math.max(2, (v / dowMax) * bw) : 0
                const isPeak = activeInRange > 0 && k === dowPeak
                const isHovered = hover?.kind === 'dow' && hover.dow === k
                return (
                  <g key={k}>
                    <rect className="hm-dow-track" x={bx} y={r1(y)} width={bw} height={r1(cell)} rx={2} />
                    <rect
                      className={`hm-dow-bar${isPeak ? ' peak' : ''}${isHovered ? ' hover' : ''}`}
                      x={bx}
                      y={r1(y)}
                      width={r1(barW)}
                      height={r1(cell)}
                      rx={2}
                    />
                    <text
                      className={isPeak ? 'hm-ax-strong' : 'hm-ax'}
                      x={bx + bw + 5}
                      y={r1(y + cell - 1.5)}
                    >
                      {DOW_SHORT[k].slice(0, 2)}
                    </text>
                    <rect
                      className="hm-hit"
                      x={bx}
                      y={r1(y)}
                      width={R - 12}
                      height={r1(pitch)}
                      onMouseEnter={(e) => updateTooltipPos('dow', k, e.currentTarget)}
                    />
                  </g>
                )
              })}

              {/* Active range bracket */}
              <path className="hm-bracket" d={`M${r1(xa)} ${r1(yb)} v4 H${r1(xb)} v-4`} />
              <text
                className="hm-bracket-lbl"
                x={r1(anchorEnd ? xb : xa)}
                y={r1(yb + 15)}
                textAnchor={anchorEnd ? 'end' : 'start'}
              >
                {rangeLabel} · {fmtShortDate(days[r0Idx].t)} – {fmtShortDate(days[r1Idx].t)}
              </text>
            </svg>
          </div>

          <div className="heatmap-foot">
            <span className="heatmap-readout">
              {activeDay ? (
                <>
                  <b>{fmtFullDate(activeDay.t)}</b>
                  {activeDay.active ? (
                    <>
                      {' · '}
                      <b>{fmtCompact(activeDay.tokens)}</b> tokens · <b>{fmtUSD(activeDay.cost, 2)}</b> ·{' '}
                      {fmtInt(activeDay.calls)} calls · {fmtInt(activeDay.sessions)} sessions
                    </>
                  ) : (
                    ' · No activity'
                  )}
                </>
              ) : (
                'The bracket follows the global date filter. Days outside it stay visible for context.'
              )}
            </span>
            <span className="heatmap-legend">
              <span className="hm-legend-lbl">Less</span>
              {legendRanges.map((title, k) => (
                <i key={k} className={`hm-l${k}`} title={title} />
              ))}
              <span className="hm-legend-lbl">More</span>
            </span>
          </div>

          {/* Floating tooltip on pointer hover */}
          {hover && (
            <div
              className="heatmap-tooltip"
              style={{
                left: Math.max(104, Math.min(hover.x, (cardBodyRef.current?.clientWidth ?? 680) - 104)),
                top: hover.y < 110 ? hover.y + 22 : hover.y - 8,
                transform: hover.y < 110 ? 'translate(-50%, 0)' : 'translate(-50%, -100%)',
              }}
            >
              {hover.kind === 'day' && (() => {
                const d = days[hover.index]
                if (!d) return null
                return (
                  <>
                    <div className="hm-tt-title">{fmtFullDate(d.t)}</div>
                    {d.active ? (
                      (['tokens', 'cost', 'calls', 'sessions'] as const).map((k) => (
                        <div key={k} className={`hm-tt-row${k === metric ? ' on' : ''}`}>
                          <span>{METRIC_SPEC[k].label}</span>
                          <b>{METRIC_SPEC[k].fmt(d[k])}</b>
                        </div>
                      ))
                    ) : (
                      <div className="muted">No activity</div>
                    )}
                  </>
                )
              })()}
              {hover.kind === 'week' && (() => {
                const w = weeks[hover.col]
                if (!w?.length) return null
                const actW = w.filter((x) => x.active).length
                return (
                  <>
                    <div className="hm-tt-title">Week of {fmtShortDate(w[0].t)}</div>
                    <div className="hm-tt-big">{withUnit(metric, wkVals[hover.col])}</div>
                    <div className="hm-tt-row">
                      <span>Active days</span>
                      <b>
                        {actW}/{w.length}
                      </b>
                    </div>
                  </>
                )
              })()}
              {hover.kind === 'dow' && (
                <>
                  <div className="hm-tt-title">
                    {DOW_FULL[hover.dow]} · {rangeWord}
                  </div>
                  <div className="hm-tt-row on">
                    <span>Average per day</span>
                    <b>{spec.fmt(dowAvg[hover.dow])}</b>
                  </div>
                </>
              )}
            </div>
          )}
        </div>
      )}
      </div>
    </section>
  )
}
