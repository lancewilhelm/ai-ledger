import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent, PointerEvent } from 'react'
import { fmtCompact, fmtInt, fmtPct, fmtUSD } from '../format'
import type { WrappedResponse } from '../types'
import { Badge, Card, CodeBlock, Empty, HarnessBadge, Icon, ModelBadge } from './ui'

const WEEKDAYS = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']
const JOYPLOT_HOURS = Array.from({ length: 25 }, (_, hr) => hr)
const TURN_BUCKET_LABELS = ['<30s', '30s–1m', '1–2m', '2–5m', '5–10m', '10–15m', '15–30m', '30–60m', '≥1h']

export function fmtSec(s?: number | null): string {
  if (s == null || s <= 0) return '—'
  if (s < 60) return `${s.toFixed(1)}s`
  const m = Math.floor(s / 60)
  const rem = Math.round(s % 60)
  if (m < 60) return `${m}m ${rem}s`
  return `${Math.floor(m / 60)}h ${m % 60}m`
}

export function fmtMinuteClock(minute: number): string {
  const h = Math.floor(minute / 60) % 24
  const m = minute % 60
  const ampm = h >= 12 ? 'PM' : 'AM'
  const h12 = h % 12 === 0 ? 12 : h % 12
  return `${h12}:${String(m).padStart(2, '0')} ${ampm}`
}

function moveChartFocus(event: KeyboardEvent<HTMLElement | SVGElement>) {
  const marks = [...event.currentTarget.querySelectorAll<HTMLElement | SVGElement>('[tabindex]')]
  const index = marks.findIndex(mark => mark === event.target)
  if (index < 0) return

  const last = marks.length - 1
  let next: number
  switch (event.key) {
    case 'ArrowLeft':
    case 'ArrowUp':
      next = Math.max(0, index - 1)
      break
    case 'ArrowRight':
    case 'ArrowDown':
      next = Math.min(last, index + 1)
      break
    case 'Home':
      next = 0
      break
    case 'End':
      next = last
      break
    default:
      return
  }
  event.preventDefault()
  marks[next].focus()
}

function InteractiveJoyplot({ data }: { data: WrappedResponse }) {
  const [hoverDay, setHoverDay] = useState<string | null>(null)
  const [focusDay, setFocusDay] = useState<string | null>(null)
  const [hoverMinute, setHoverMinute] = useState<number | null>(null)
  const container = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(920)
  const rows = data.joy
  const hasRows = rows.length > 0

  useLayoutEffect(() => {
    const element = container.current
    if (!element) return
    const resize = () => setWidth(element.clientWidth || 920)
    resize()
    const observer = new ResizeObserver(resize)
    observer.observe(element)
    return () => observer.disconnect()
  }, [hasRows])

  const labelW = 82
  const plotW = width - labelW - 8
  const rowStep = rows.length > 20 ? 20 : 26
  const amp = 44
  const topPad = amp + 6
  const bottomPad = 28
  const height = topPad + Math.max(0, rows.length - 1) * rowStep + bottomPad
  const { maxValue, ridges } = useMemo(() => {
    const maxVal = Math.max(0.5, ...rows.map(row => Math.max(...row)))
    const items = rows.map((row, index) => {
      const baseY = topPad + index * rowStep
      const points = row.map((value, bin) => {
        const x = labelW + ((bin + 0.5) / row.length) * plotW
        const y = baseY - (value / maxVal) * amp
        return `${x.toFixed(1)},${y.toFixed(1)}`
      }).join(' L ')
      const closedLine = `M ${labelW},${baseY} L ${points} L ${labelW + plotW},${baseY}`
      return { baseY, area: `${closedLine} Z`, line: `M ${points}` }
    })
    return { maxValue: maxVal, ridges: items }
  }, [rows, labelW, plotW, topPad, rowStep, amp])

  if (!hasRows) {
    return <Empty title="No concurrency data in this range" icon="activity" />
  }

  const activeDate = hoverDay ?? focusDay
  const activeIndex = data.daily.findIndex(day => day.date === activeDate)
  const activeDay = data.daily[activeIndex]
  const focusIndex = data.daily.findIndex(day => day.date === focusDay)
  const axisY = height - bottomPad
  const majorTicks = new Set(width < 300 ? [0, 12, 24] : [0, 6, 12, 18, 24])
  const detail = (day: WrappedResponse['daily'][number], index: number) =>
    `Peak ${data.daily_peak[index].toFixed(1)} active agents · ${fmtInt(day.events)} responses · ${fmtInt(day.tokens)} tokens · ${fmtUSD(day.cost, 2)} list-price cost`

  const updateHoverTime = (event: PointerEvent<SVGSVGElement>) => {
    if (event.pointerType !== 'mouse') return
    const rect = event.currentTarget.getBoundingClientRect()
    if (rect.width <= 0) return
    const svgX = ((event.clientX - rect.left) / rect.width) * width
    if (svgX < labelW || svgX > labelW + plotW) {
      setHoverMinute(null)
      return
    }
    const frac = (svgX - labelW) / plotW
    setHoverMinute(Math.min(1439, Math.max(0, Math.round(frac * 1440))))
  }

  const hoverX = hoverMinute !== null ? labelW + (hoverMinute / 1440) * plotW : null
  const hoverLabel = hoverMinute !== null ? fmtMinuteClock(hoverMinute) : null
  const pillW = 68
  const pillH = 18
  const pillY = height - pillH - 1
  const pillX = hoverX !== null ? Math.min(Math.max(hoverX - pillW / 2, labelW), width - pillW - 2) : 0

  let hoverSlotAgents: number | null = null
  let hoverDotY: number | null = null
  if (hoverMinute !== null && activeIndex >= 0 && rows[activeIndex]?.length) {
    const row = rows[activeIndex]
    const bin = Math.min(row.length - 1, Math.floor((hoverMinute / 1440) * row.length))
    hoverSlotAgents = row[bin]
    const f = (hoverMinute / 1440) * row.length - 0.5
    const i0 = Math.max(0, Math.min(row.length - 1, Math.floor(f)))
    const i1 = Math.max(0, Math.min(row.length - 1, Math.ceil(f)))
    const t = Math.max(0, Math.min(1, f - i0))
    const interp = row[i0] + (row[i1] - row[i0]) * t
    hoverDotY = ridges[activeIndex].baseY - (interp / maxValue) * amp
  }

  return (
    <div ref={container} className="joyplot-wrap">
      <div className="muted small">Estimated active agents in 5-minute windows · Local time</div>
      <div className="chart-readout">
        {activeDay ? (
          <span>
            <b>{activeDay.label}</b>
            {hoverLabel !== null && hoverSlotAgents !== null && (
              <> · <b>{hoverLabel}</b> ({hoverSlotAgents > 0 ? `${hoverSlotAgents.toFixed(1)} active` : 'idle'})</>
            )}
            {' · '}
            {detail(activeDay, activeIndex)}
          </span>
        ) : hoverLabel !== null ? (
          <span><b>{hoverLabel}</b> · <span className="muted">Move over a day to inspect its totals.</span></span>
        ) : (
          <span className="muted">Hover, tap, or focus a day to see its totals.</span>
        )}
      </div>
      <svg
        viewBox={`0 0 ${width} ${height}`}
        className="joyplot-svg"
        role="group"
        aria-label="Agent concurrency by day. Use arrow keys to inspect days."
        onKeyDown={moveChartFocus}
        onPointerMove={updateHoverTime}
        onPointerLeave={() => {
          setHoverMinute(null)
          setHoverDay(null)
        }}
      >
        {JOYPLOT_HOURS.map((hr) => {
          const gx = labelW + (hr / 24) * plotW
          const isMajor = majorTicks.has(hr)
          return (
            <g key={hr}>
              {isMajor && <line x1={gx} y1={4} x2={gx} y2={axisY} className="joy-grid" />}
              <line
                x1={gx}
                y1={axisY}
                x2={gx}
                y2={axisY + (isMajor ? 7 : 4)}
                className={isMajor ? 'joy-tick joy-tick-major' : 'joy-tick'}
              />
              {isMajor && (
                <text x={gx} y={height - 4} textAnchor={hr === 24 ? 'end' : 'middle'} className="joy-axis">
                  {fmtMinuteClock(hr * 60).replace(':00', '')}
                </text>
              )}
            </g>
          )
        })}

        {ridges.map(({ baseY, area, line }, index) => {
          const day = data.daily[index]
          const rowTop = index === 0 ? 0 : baseY - rowStep / 2
          return (
            <g
              key={day.date}
              className={`joy-row ${activeDate === day.date ? 'active' : ''}`}
              role="group"
              tabIndex={index === Math.max(focusIndex, 0) ? 0 : -1}
              aria-label={`${day.label} · ${detail(day, index)}`}
              onPointerEnter={event => { if (event.pointerType === 'mouse') setHoverDay(day.date) }}
              onPointerLeave={() => setHoverDay(null)}
              onFocus={() => {
                setHoverDay(null)
                setFocusDay(day.date)
              }}
              onBlur={() => setFocusDay(null)}
              onClick={event => event.currentTarget.focus()}
            >
              <rect y={rowTop} width={width} height={baseY + rowStep / 2 - rowTop} className="joy-hit" />
              <path d={area} className="joy-mask" />
              <path d={area} className="joy-fill" />
              <path d={line} className="joy-stroke" />
              <text x={labelW - 10} y={baseY + 4} textAnchor="end" className="joy-label">{day.label}</text>
            </g>
          )
        })}

        {hoverX !== null && hoverLabel !== null && (
          <g className="joy-hover" aria-hidden="true">
            <line x1={hoverX} y1={4} x2={hoverX} y2={pillY} className="joy-hover-line" />
            {hoverDotY !== null && <circle cx={hoverX} cy={hoverDotY} r={3} className="joy-hover-dot" />}
            <rect x={pillX} y={pillY} width={pillW} height={pillH} rx={4} className="joy-hover-pill" />
            <text x={pillX + pillW / 2} y={height - 6} textAnchor="middle" className="joy-hover-time">
              {hoverLabel}
            </text>
          </g>
        )}
      </svg>
    </div>
  )
}

function InteractiveHistogram({ bars, className, description, idleDetail, scaleTicks }: {
  bars: { label: string; detail: string; heightPct: number; peak?: boolean }[]
  className: string
  description: string
  idleDetail: string
  scaleTicks?: number[]
}) {
  const [hoverIndex, setHoverIndex] = useState<number | null>(null)
  const [focusIndex, setFocusIndex] = useState<number | null>(null)
  const activeIndex = hoverIndex ?? focusIndex
  const activeBar = activeIndex !== null ? bars[activeIndex] : undefined
  const chart = (
    <div
      className={`bar-hist ${className}`}
      role="group"
      aria-label={`${description}. Use arrow keys to inspect bars.`}
      onKeyDown={moveChartFocus}
    >
      {bars.map(({ label, detail, heightPct, peak }, index) => (
        <button
          key={index}
          type="button"
          className={`bar-hist-col ${activeIndex === index ? 'active' : ''}`}
          tabIndex={index === (focusIndex ?? 0) ? 0 : -1}
          aria-label={detail}
          onPointerEnter={event => { if (event.pointerType === 'mouse') setHoverIndex(index) }}
          onPointerLeave={() => setHoverIndex(null)}
          onFocus={() => {
            setHoverIndex(null)
            setFocusIndex(index)
          }}
          onBlur={() => setFocusIndex(null)}
          onClick={event => event.currentTarget.focus()}
        >
          <span className="bar-hist-track">
            <span className={`bar-hist-fill ${peak ? 'peak' : ''}`} style={{ height: `${heightPct}%` }} />
          </span>
          <span className="bar-hist-lbl">{label}</span>
        </button>
      ))}
    </div>
  )
  return (
    <>
      {scaleTicks ? (
        <div className="hour-chart">
          <div className="hour-scale" aria-hidden="true">
            {scaleTicks.map(tick => <span key={tick}>{fmtCompact(tick)}</span>)}
          </div>
          {chart}
        </div>
      ) : chart}
      <div className="chart-readout">
        {activeBar?.detail ?? <span className="muted">{idleDetail}</span>}
      </div>
    </>
  )
}

function RhythmCharts({ hours, weekdays }: { hours: number[]; weekdays: number[] }) {
  const maxH = Math.max(...hours, 0)
  const midTick = Math.max(1, Math.ceil(maxH / 2))
  const topTick = 2 * midTick
  const maxW = Math.max(...weekdays, 1)
  const hourDetail = (hr: number) =>
    `${fmtMinuteClock(hr * 60)}–${fmtMinuteClock((hr + 1) * 60)} · ${fmtInt(hours[hr])} responses`

  return (
    <div className="wrapped-two-col">
      <Card title="Activity by Hour of Day (Local)">
        <div className="muted small">Model responses across the selected date range</div>
        <InteractiveHistogram
          className="hour-hist"
          description="Model responses by local hour"
          idleDetail={maxH > 0 ? `Peak hour · ${hourDetail(hours.indexOf(maxH))}` : 'No model responses'}
          scaleTicks={[topTick, midTick, 0]}
          bars={hours.map((count, hr) => ({
            label: hr % 3 === 0 ? fmtMinuteClock(hr * 60).replace(':00 ', '').toLowerCase() : '',
            detail: hourDetail(hr),
            heightPct: (count / topTick) * 100,
            peak: count === maxH && count > 0,
          }))}
        />
      </Card>

      <Card title="Activity by Day of Week">
        <div className="muted small">Model responses across the selected date range</div>
        <div className="weekday-list">
          {WEEKDAYS.map((name, i) => {
            const v = weekdays[i] ?? 0
            const pct = (v / maxW) * 100
            return (
              <div key={name} className="weekday-row">
                <span className="weekday-name">{name}</span>
                <div className="sharebar">
                  <span style={{ width: `${pct}%`, background: 'var(--accent)' }} />
                </div>
                <span className="num muted small" style={{ width: 56 }} title={`${fmtInt(v)} responses`}>
                  {fmtCompact(v)}
                </span>
              </div>
            )
          })}
        </div>
      </Card>
    </div>
  )
}

function SubscriptionValueSection({ data }: { data: WrappedResponse }) {
  const lv = data.limits_value
  const hits = data.limit_hits ?? []
  const rows = lv?.rows ?? []

  return (
    <Card
      title="Plan Limits & Subscription Value"
      actions={
        rows.length > 0 ? (
          <Badge tone="info">API list-price $ per 1% of plan window</Badge>
        ) : undefined
      }
    >
      {rows.length === 0 ? (
        <div className="stack-sm">
          <p className="muted" style={{ margin: 0 }}>
            No multi-point plan-limit cycles have been recorded yet. AI Ledger automatically ingests Codex rollout limits, <code>~/.claude.json</code> cached utilization, CodexBar history, and Antigravity quota polls. To track Claude Code&apos;s 5-hour and weekly percentages live, install the non-intrusive statusline wrapper on your workstation:
          </p>
          <CodeBlock text="ai-ledger-collector statusline --install" />
          <div className="muted small">
            It records only percentage and reset timestamps to <code>~/.local/state/ai-ledger/limits.jsonl</code> and forwards stdin to your existing statusline command.
          </div>
        </div>
      ) : (
        <div className="stack">
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Provider</th>
                  <th>Plan</th>
                  <th>Window</th>
                  <th className="num">$ / 1%</th>
                  <th className="num">Full Window</th>
                  <th className="num hide-sm">Middle Half</th>
                  <th className="num hide-sm">Matched</th>
                  <th className="num">Hit 100%</th>
                  <th>Confidence</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r, idx) => {
                  const tone = r.confidence === 'high' ? 'ok' : r.confidence === 'medium' ? 'info' : r.confidence === 'low' ? 'warn' : 'neutral'
                  return (
                    <tr key={`${r.provider}-${r.window}-${r.limit}-${idx}`}>
                      <td>
                        <HarnessBadge harness={r.provider} />
                        {r.limit && r.limit !== r.provider && <span className="muted small" style={{ marginLeft: 6 }}>{r.limit}</span>}
                      </td>
                      <td className="mono small">{r.plan}</td>
                      <td className="mono small">{r.window}</td>
                      <td className="num strong">{r.usd_per_pct != null ? fmtUSD(r.usd_per_pct, 2) : '—'}</td>
                      <td className="num strong">{r.full_window_usd != null ? fmtUSD(r.full_window_usd, 0) : '—'}</td>
                      <td className="num hide-sm muted">
                        {r.spread && r.spread.length === 2 ? `${fmtUSD(r.spread[0], 2)}–${fmtUSD(r.spread[1], 2)}` : '—'}
                      </td>
                      <td className="num hide-sm muted">
                        {r.pct_matched} / {r.pct_moved} pts
                      </td>
                      <td className="num">
                        {r.hits.n} / {r.hits.of}
                        {r.hits.hours_to_reset != null && <span className="muted small"> ({r.hits.hours_to_reset}h)</span>}
                      </td>
                      <td>
                        <Badge tone={tone} title={r.why}>
                          {r.confidence}
                        </Badge>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>

          {rows.some((r) => (r.months?.length ?? 0) > 1 || (r.models?.length ?? 0) > 0) && (
            <div className="wrapped-two-col">
              {rows.some((r) => (r.models?.length ?? 0) > 0) && (
                <div className="stack-sm">
                  <div className="section-label">Per-Model Quota Burn ($ per 1%)</div>
                  {rows
                    .filter((r) => (r.models?.length ?? 0) > 0)
                    .map((r, i) => (
                      <div key={i} className="limit-detail-row">
                        <span className="small muted">{r.provider} {r.window}:</span>
                        <div className="chips">
                          {r.models!.map((m) => (
                            <span key={m.model} className="chip mono">
                              {m.model} <b>{fmtUSD(m.usd_per_pct, 2)}</b>
                            </span>
                          ))}
                        </div>
                      </div>
                    ))}
                </div>
              )}

              {rows.some((r) => (r.months?.length ?? 0) > 1) && (
                <div className="stack-sm">
                  <div className="section-label">Month-over-Month Allowance Drift</div>
                  {rows
                    .filter((r) => (r.months?.length ?? 0) > 1)
                    .map((r, i) => (
                      <div key={i} className="limit-detail-row">
                        <span className="small muted">{r.provider} {r.window}:</span>
                        <div className="chips">
                          {r.months!.map((mo) => (
                            <span key={mo.month} className="chip mono">
                              {mo.month}: <b>{fmtUSD(mo.usd_per_pct, 2)}</b>/1%
                            </span>
                          ))}
                        </div>
                      </div>
                    ))}
                </div>
              )}
            </div>
          )}

          {hits.length > 0 && (
            <div className="stack-sm">
              <div className="section-label">Recorded Limit Hits</div>
              <div className="chips">
                {hits.map((h, i) => (
                  <span key={i} className="chip">
                    <b>{h.provider}</b> ({h.window}): {h.hits} total · {h.hits_in_window} in range
                    {h.last ? ` · last ${h.last}` : ''}
                  </span>
                ))}
              </div>
            </div>
          )}

          {lv?.notes && lv.notes.length > 0 && (
            <div className="muted small">{lv.notes.join(' ')}</div>
          )}
        </div>
      )}
    </Card>
  )
}

export function ActivityHighlights({ data }: { data: WrappedResponse }) {
  if (data.events === 0) return null
  return (
    <div className="kpis analytics-kpis">
      <div className="kpi">
        <div className="kpi-label">Peak concurrency</div>
        <div className="kpi-value">{data.peak.agents || 1}× agents</div>
        <div className="kpi-sub">
          {data.peak.day ? `${data.peak.day} at ${fmtMinuteClock(data.peak.minute)}` : 'Single agent'} · avg daily peak {data.avg_daily_peak}×
        </div>
      </div>
      <div className="kpi">
        <div className="kpi-label">Active streak</div>
        <div className="kpi-value">{data.longest_streak}d streak</div>
        <div className="kpi-sub">
          {data.active_days} of {data.window_days} days active · {fmtCompact(data.all_time.tokens)} all-time
        </div>
      </div>
      <div className="kpi">
        <div className="kpi-label">Agent activity</div>
        <div className="kpi-value">{data.sub_share != null ? fmtPct(data.sub_share) : '0%'} subagents</div>
        <div className="kpi-sub">
          {fmtInt(data.model_switches)} model switches · {fmtInt(data.tool_calls)} tool calls
        </div>
      </div>
      <div className="kpi">
        <div className="kpi-label">Turn pace</div>
        <div className="kpi-value">{data.turns ? fmtSec(data.turns.median_s) : '—'}</div>
        <div className="kpi-sub">
          {data.turns
            ? `median · p90 ${fmtSec(data.turns.p90_s)} · ${data.turns.total_hours}h across ${fmtInt(data.turns.n)} turns`
            : `${fmtInt(data.events)} model responses`}
        </div>
      </div>
    </div>
  )
}

export default function OverviewAnalytics({
  data,
  onOpenWrapped,
}: {
  data: WrappedResponse
  onOpenWrapped: () => void
}) {
  if (data.events === 0) return null

  const turns = data.turns
  const maxTurnHist = Math.max(...(turns?.hist.all ?? []), 1)
  const hasLatency = Boolean(data.latency && data.latency.length > 0)

  return (
    <>
      <Card
        title="Concurrent Coding Agents"
        actions={
          <div className="toolbar">
            <span className="muted small">
              {data.daily[0]?.date ?? data.start} → {data.end} ({data.joy.length} days)
            </span>
            <button className="btn btn-sm" onClick={onOpenWrapped}>
              <Icon name="sparkles" size={14} />
              Share Card
            </button>
          </div>
        }
      >
        <InteractiveJoyplot data={data} />
      </Card>

      <RhythmCharts hours={data.hours} weekdays={data.weekdays} />

      <SubscriptionValueSection data={data} />

      <div className="wrapped-two-col">
        <Card title="Top Tools" pad={false}>
          {data.top_tools.length === 0 ? (
            <Empty title="No tool calls in this range" icon="tool" />
          ) : (
            <div className="table-wrap">
              <table className="table dense">
                <thead>
                  <tr>
                    <th>Tool</th>
                    <th className="num">Calls</th>
                    <th className="num">Errors</th>
                    <th className="num">Error %</th>
                  </tr>
                </thead>
                <tbody>
                  {data.top_tools.slice(0, 14).map((t) => (
                    <tr key={t.tool}>
                      <td className="mono ellipsis">{t.tool}</td>
                      <td className="num strong">{fmtInt(t.calls)}</td>
                      <td className="num muted">{fmtInt(t.errors)}</td>
                      <td className="num muted">{t.calls > 0 ? fmtPct(t.errors / t.calls) : '0%'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>

        {hasLatency ? (
          <Card title="Response Wait Latency" pad={false}>
            <div className="table-wrap">
              <table className="table dense">
                <thead>
                  <tr>
                    <th>Model</th>
                    <th>Effort</th>
                    <th className="num">Calls</th>
                    <th className="num">Median</th>
                    <th className="num">P90</th>
                  </tr>
                </thead>
                <tbody>
                  {data.latency!.map((r, i) => (
                    <tr key={`${r.model}-${r.effort}-${i}`}>
                      <td><ModelBadge model={r.model} /></td>
                      <td className="mono small muted">{r.effort || '—'}</td>
                      <td className="num">{fmtInt(r.n)}</td>
                      <td className="num strong">{fmtSec(r.median_s)}</td>
                      <td className="num muted">{fmtSec(r.p90_s)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Card>
        ) : (
          <Card title="Reasoning Effort Mix">
            {data.by_effort.length === 0 ? (
              <Empty title="No reasoning effort data in this range" icon="activity" />
            ) : (
              <div className="chips">
                {data.by_effort.map((e) => (
                  <span key={e.effort} className="chip">
                    <b>{e.effort}</b>: {fmtInt(e.events)} ({fmtUSD(e.cost, 0)})
                  </span>
                ))}
              </div>
            )}
          </Card>
        )}
      </div>

      {turns && (
        <Card
          title="Turn Duration Distribution"
          actions={
            <span className="muted small">
              {fmtInt(turns.n)} turns · median {fmtSec(turns.median_s)} · p90 {fmtSec(turns.p90_s)} · {turns.total_hours}h
            </span>
          }
        >
          <InteractiveHistogram
            className="turn-hist"
            description="Distribution of turn durations"
            idleDetail="Hover, tap, or focus a bar to see its turn count and share."
            bars={turns.hist.all.map((count, index) => {
              const label = TURN_BUCKET_LABELS[index]
              const share = fmtPct(count / turns.n, 1)
              return {
                label: label.replace('–', '–\u200b'),
                detail: `${label} · ${fmtInt(count)} ${count === 1 ? 'turn' : 'turns'} · ${share} of measured turns`,
                heightPct: Math.max(count > 0 ? 4 : 0, (count / maxTurnHist) * 100),
              }
            })}
          />
          {turns.by_model && turns.by_model.length > 0 && (
            <div className="table-wrap" style={{ marginTop: 14 }}>
              <table className="table dense">
                <thead>
                  <tr>
                    <th>Model</th>
                    <th className="num">Turns</th>
                    <th className="num">Median</th>
                    <th className="num">P90</th>
                    <th className="num">Hours</th>
                  </tr>
                </thead>
                <tbody>
                  {turns.by_model.map((m) => (
                    <tr key={m.model}>
                      <td><ModelBadge model={m.model} /></td>
                      <td className="num">{fmtInt(m.n)}</td>
                      <td className="num">{fmtSec(m.median_s)}</td>
                      <td className="num muted">{fmtSec(m.p90_s)}</td>
                      <td className="num strong">{m.hours}h</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      )}
    </>
  )
}
