import { useMemo } from 'react'
import { api, filterParams, tzOffsetMinutes } from '../api'
import { useApp } from '../context'
import { useAsync, usePersistentBool, usePersistentState } from '../hooks'
import { fmtCompact, fmtInt, fmtPct, fmtUSD } from '../format'
import { equivalents, fmtEnergy, fmtEnergyRange } from '../energy'
import type { WrappedResponse } from '../types'
import { Card, Empty, ErrorBox, Icon, Spinner } from '../components/ui'
import WrappedShareCard from '../components/WrappedShareCard'
import { fmtMinuteClock, fmtSec } from '../components/OverviewAnalytics'

function buildMarkdownRecap(data: WrappedResponse, showCost: boolean, handle: string): string {
  const title = handle.trim() ? `${handle.trim()} · AI Wrapped` : 'AI Ledger Wrapped'
  const period = data.start && data.end ? `${data.start} → ${data.end} (${data.window_days}d)` : 'Usage Summary'

  const lines: string[] = [
    `### ${title} (${period})`,
    '',
    `- **Tokens:** ${fmtCompact(data.tokens.total)} (${fmtCompact(data.tokens.output)} output · ${fmtCompact(data.tokens.reasoning)} thinking)`,
  ]

  if (showCost) {
    lines.push(`- **API List Value:** ${fmtUSD(data.cost, 0)} across ${fmtInt(data.events)} responses and ${fmtInt(data.sessions)} sessions`)
  } else {
    lines.push(`- **Activity:** ${fmtInt(data.events)} responses · ${fmtInt(data.sessions)} sessions · ${fmtInt(data.tool_calls)} tool calls`)
  }

  lines.push(
    `- **Peak Concurrency:** ${data.peak.agents || 1}× agents${data.peak.day ? ` (${data.peak.day} at ${fmtMinuteClock(data.peak.minute)})` : ''} · avg daily peak ${data.avg_daily_peak}×`,
    `- **Cadence:** ${data.active_days}/${data.window_days} active days · ${data.longest_streak}d longest streak${data.cache_share != null ? ` · ${fmtPct(data.cache_share)} cache hit` : ''}`,
  )

  if (data.energy.energy_wh > 0) {
    const like = equivalents(data.energy.energy_wh)
      .slice(0, 2)
      .map((e) => `${e.value} ${e.label}`)
      .join(' or ')
    lines.push(`- **Estimated Energy:** ~${fmtEnergy(data.energy.energy_wh)} (${fmtEnergyRange(data.energy)})${like ? ` · about ${like}` : ''}`)
  }

  if (data.turns) {
    lines.push(`- **Turns:** ${fmtInt(data.turns.n)} turns · median ${fmtSec(data.turns.median_s)} · p90 ${fmtSec(data.turns.p90_s)} · ${data.turns.total_hours}h total`)
  }

  if (data.by_model.length > 0) {
    lines.push('', '**Top Models:**')
    for (const m of data.by_model.slice(0, 5)) {
      const detail = showCost && data.cost > 0 ? `${fmtUSD(m.cost, 0)} · ${fmtCompact(m.tokens)} tok` : `${fmtCompact(m.tokens)} tok · ${fmtInt(m.events)} calls`
      lines.push(`- \`${m.model}\`: ${detail}`)
    }
  }

  if (data.top_tools.length > 0) {
    const tools = data.top_tools
      .slice(0, 5)
      .map((t) => `\`${t.tool}\` (${fmtInt(t.calls)})`)
      .join(', ')
    lines.push('', `**Top Tools:** ${tools}`)
  }

  lines.push('', `_Generated locally by AI Ledger · All-time: ${fmtCompact(data.all_time.tokens)} tokens_`)
  return lines.join('\n')
}

export default function WrappedPage() {
  const { filters, refreshKey, toast, navigate } = useApp()
  const [showCost, setShowCost] = usePersistentBool('ail-wrapped-show-cost', true)
  const [handle, setHandle] = usePersistentState<string>('ail-wrapped-handle', '')
  const fkey = JSON.stringify(filters)

  const res = useAsync<WrappedResponse>(
    () => api.getCached('/api/wrapped', filterParams(filters, { tz_offset: tzOffsetMinutes() }), refreshKey),
    [fkey, refreshKey],
  )

  const markdown = useMemo(
    () => (res.data && res.data.events > 0 ? buildMarkdownRecap(res.data, showCost, handle) : ''),
    [res.data, showCost, handle],
  )

  if (res.error && !res.data) return <ErrorBox error={res.error} onRetry={res.reload} />
  if (!res.data) return <Spinner label="Preparing Wrapped cards & exports…" />

  const d = res.data
  if (d.events === 0) {
    return (
      <Card>
        <Empty title="No usage in this date range" icon="sparkles">
          Adjust the range or filters above to generate shareable Wrapped cards and exports.
        </Empty>
      </Card>
    )
  }

  const copyMarkdown = async () => {
    try {
      await navigator.clipboard.writeText(markdown)
      toast('Copied Markdown recap to clipboard')
    } catch {
      toast('Clipboard copy failed', 'err')
    }
  }

  const downloadFile = (content: string, filename: string, mime: string, label: string) => {
    const blob = new Blob([content], { type: mime })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = filename
    a.click()
    URL.revokeObjectURL(url)
    toast(label)
  }

  const downloadMarkdown = () => {
    downloadFile(markdown + '\n', `ai-ledger-wrapped-${d.end || 'summary'}.md`, 'text/markdown;charset=utf-8', 'Downloaded Wrapped Markdown recap')
  }

  const downloadJSON = () => {
    const payload = showCost
      ? d
      : {
          ...d,
          cost: undefined,
          daily: d.daily.map(({ cost: _c, ...rest }) => rest),
          by_model: d.by_model.map(({ cost: _c, ...rest }) => rest),
          by_harness: d.by_harness.map(({ cost: _c, ...rest }) => rest),
          by_effort: d.by_effort.map(({ cost: _c, ...rest }) => rest),
          by_model_effort: d.by_model_effort.map(({ cost: _c, ...rest }) => rest),
          all_time: { ...d.all_time, cost: undefined },
        }
    downloadFile(
      JSON.stringify(payload, null, 2) + '\n',
      `ai-ledger-wrapped-${d.end || 'summary'}.json`,
      'application/json;charset=utf-8',
      'Downloaded privacy-safe Wrapped JSON',
    )
  }

  return (
    <div className={`stack ${res.loading ? 'is-loading' : ''}`}>
      <WrappedShareCard
        data={d}
        onToast={toast}
        showCost={showCost}
        onShowCostChange={setShowCost}
        handle={handle}
        onHandleChange={setHandle}
      />

      <Card
        title="Exportable Text & Data"
        actions={
          <div className="toolbar">
            <button className="btn btn-sm" onClick={copyMarkdown}>
              <Icon name="copy" size={14} />
              Copy Markdown
            </button>
            <button className="btn btn-sm" onClick={downloadMarkdown}>
              <Icon name="download" size={14} />
              Download .md
            </button>
            <button className="btn btn-sm" onClick={downloadJSON}>
              <Icon name="download" size={14} />
              Download JSON
            </button>
            <button className="btn btn-sm btn-ghost" onClick={() => navigate('overview')}>
              <Icon name="grid" size={14} />
              Full stats in Overview
            </button>
          </div>
        }
      >
        <pre className="code export-preview">{markdown}</pre>
        <div className="muted small" style={{ marginTop: 10 }}>
          Both the Markdown recap and JSON snapshot contain aggregated metrics only — no project names, device names, file paths, or conversation text.
        </div>
      </Card>
    </div>
  )
}
