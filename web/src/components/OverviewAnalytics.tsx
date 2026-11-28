import { useMemo, useState } from 'react'
import { fmtCompact, fmtInt, fmtPct, fmtUSD } from '../format'
import type { WrappedResponse } from '../types'
import { Badge, Card, CodeBlock, Empty, HarnessBadge, Icon, ModelBadge } from './ui'

const WEEKDAYS = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']
const TURN_BUCKET_LABELS = ['<30s', '30s–1m', '1–2m', '2–5m', '5–10m', '10–15m', '15–30m', '30–60m', '>1h']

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

function InteractiveJoyplot({ data }: { data: WrappedResponse }) {
  const [hoverDay, setHoverDay] = useState<number | null>(null)
  const rows = data.joy ?? []
  const maxV = useMemo(() => {
    let m = 0.5
    for (const row of rows) {
      for (const v of row) {
        if (v > m) m = v
      }
    }
    return m
  }, [rows])

  if (rows.length === 0) {
    return <Empty title="No concurrency data in this range" icon="activity" />
  }

  const width = 920
  const labelW = 76
  const rightPad = 14
  const plotW = width - labelW - rightPad
  const rowStep = rows.length > 20 ? 14 : rows.length > 10 ? 18 : 24
  const topPad = 30
  const bottomPad = 28
  const amp = Math.min(rowStep * 2.4, 44)
  const height = topPad + Math.max(0, rows.length - 1) * rowStep + bottomPad

  const labelEvery = rows.length > 20 ? 4 : rows.length > 10 ? 2 : 1
  const hovered = hoverDay != null ? data.daily[hoverDay] : null
  const hoveredPeak = hoverDay != null ? data.daily_peak[hoverDay] : null

  return (
    <div className="joyplot-wrap">
      <div className="joyplot-meta">
        {hovered ? (
          <span>
            <b>{hovered.label}</b> · Peak <b>{hoveredPeak?.toFixed(1)}×</b> agents · {fmtInt(hovered.events)} responses · {fmtCompact(hovered.tokens)} tokens · {fmtUSD(hovered.cost, 2)}
          </span>
        ) : (
          <span className="muted">
            Hover a day to inspect its peak concurrency, responses, and list-price cost. Each line tracks overlapping active sessions in 5-minute windows.
          </span>
        )}
      </div>
      <svg viewBox={`0 0 ${width} ${height}`} className="joyplot-svg" role="img" aria-label="Agent concurrency ridgeline">
        {[0, 6, 12, 18, 24].map((hr) => {
          const gx = labelW + (hr / 24) * plotW
          return (
            <g key={hr}>
              <line x1={gx} y1={8} x2={gx} y2={height - bottomPad + 4} className="joy-grid" />
              <text x={gx} y={height - 8} textAnchor="middle" className="joy-axis">
                {hr === 0 || hr === 24 ? '12am' : hr === 12 ? '12pm' : hr < 12 ? `${hr}am` : `${hr - 12}pm`}
              </text>
            </g>
          )
        })}

        {rows.map((row, di) => {
          const baseY = topPad + di * rowStep
          const bins = row.length || 1
          const pts: string[] = []
          for (let bi = 0; bi < bins; bi++) {
            const px = labelW + (bi / (bins - 1 || 1)) * plotW
            const py = baseY - (row[bi] / maxV) * amp
            pts.push(`${px.toFixed(1)},${py.toFixed(1)}`)
          }
          const linePath = `M ${pts.join(' L ')}`
          const areaPath = `M ${labelW},${baseY} L ${pts.join(' L ')} L ${labelW + plotW},${baseY} Z`
          const active = hoverDay === di
          return (
            <g
              key={di}
              className={`joy-row ${active ? 'active' : ''}`}
              onMouseEnter={() => setHoverDay(di)}
              onMouseLeave={() => setHoverDay(null)}
            >
              <path d={areaPath} className="joy-mask" />
              <path d={areaPath} className="joy-fill" />
              <path d={linePath} className="joy-stroke" />
              {(di % labelEvery === 0 || di === rows.length - 1 || active) && (
                <text x={labelW - 10} y={baseY + 3} textAnchor="end" className="joy-label">
                  {data.days[di]}
                </text>
              )}
            </g>
          )
        })}
      </svg>
    </div>
  )
}

function RhythmCharts({ hours, weekdays }: { hours: number[]; weekdays: number[] }) {
  const maxH = Math.max(...hours, 1)
  const maxW = Math.max(...weekdays, 1)
  return (
    <div className="wrapped-two-col">
      <Card title="Activity by Hour of Day (Local)">
        <div className="bar-hist">
          {hours.map((v, hr) => {
            const pct = (v / maxH) * 100
            const label = hr === 0 ? '12a' : hr === 12 ? '12p' : hr < 12 ? `${hr}a` : `${hr - 12}p`
            return (
              <div key={hr} className="bar-hist-col" title={`${label}: ${fmtInt(v)} responses`}>
                <div className="bar-hist-track">
                  <span className={`bar-hist-fill ${v === maxH && v > 0 ? 'peak' : ''}`} style={{ height: `${Math.max(v > 0 ? 4 : 0, pct)}%` }} />
                </div>
                <span className="bar-hist-lbl">{hr % 3 === 0 ? label : ''}</span>
              </div>
            )
          })}
        </div>
      </Card>

      <Card title="Activity by Day of Week">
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
                <span className="num muted small" style={{ width: 56 }}>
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

  const maxTurnHist = Math.max(...(data.turns?.hist.all ?? [1]), 1)
  const hasLatency = Boolean(data.latency && data.latency.length > 0)
  const hasTurns = Boolean(data.turns)

  return (
    <>
      <Card
        title="Concurrent Coding Agents"
        actions={
          <div className="toolbar">
            <span className="muted small">
              {data.start} → {data.end} ({data.days.length}d ridgeline)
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

      {hasTurns && data.turns && (
        <Card
          title="Turn Duration Distribution"
          actions={
            <span className="muted small">
              {fmtInt(data.turns.n)} turns · median {fmtSec(data.turns.median_s)} · p90 {fmtSec(data.turns.p90_s)} · {data.turns.total_hours}h
            </span>
          }
        >
          <div className="bar-hist turn-hist">
            {data.turns.hist.all.map((cnt, idx) => (
              <div key={idx} className="bar-hist-col" title={`${TURN_BUCKET_LABELS[idx]}: ${fmtInt(cnt)} turns`}>
                <div className="bar-hist-track">
                  <span className="bar-hist-fill" style={{ height: `${Math.max(cnt > 0 ? 4 : 0, (cnt / maxTurnHist) * 100)}%` }} />
                </div>
                <span className="bar-hist-lbl">{TURN_BUCKET_LABELS[idx]}</span>
              </div>
            ))}
          </div>
          {data.turns.by_model && data.turns.by_model.length > 0 && (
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
                  {data.turns.by_model.map((m) => (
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
