import { useEffect, useState, type FormEvent } from 'react'
import { api } from '../api'
import type { EnergyFactors, EnergySettings, EnergySettingsResponse } from '../types'
import { Badge, Card, ErrorBox, Icon, Spinner } from './ui'

const FACTORS: { key: keyof EnergyFactors; label: string; basis: string }[] = [
  { key: 'input_per_m', label: 'Fresh input', basis: 'Couch; low from GPU measurements of open models' },
  { key: 'cache_write_per_m', label: 'Cache write', basis: 'Couch; low is the same as fresh input' },
  { key: 'cached_input_per_m', label: 'Cache read', basis: 'GPU measurements of cached context; high is 10% of fresh input' },
  { key: 'output_per_m', label: 'Output', basis: 'Couch; low from Epoch AI' },
]
const BOUNDS = [
  { key: 'low', label: 'Low' },
  { key: 'central', label: 'Central' },
  { key: 'high', label: 'High' },
] as const
const SCALES = [
  { key: 'medium_scale', label: 'Medium models', hint: 'Sonnet, Terra' },
  { key: 'small_scale', label: 'Small models', hint: 'Haiku, Luna, mini, nano, flash, lite' },
] as const

const SOURCES = [
  { label: 'Simon Couch on Claude Code', href: 'https://simonpcouch.com/blog/2026-01-20-cc-impact/' },
  { label: 'Epoch AI on ChatGPT', href: 'https://epoch.ai/gradient-updates/how-much-energy-does-chatgpt-use' },
  { label: 'Energy of cached context', href: 'https://arxiv.org/abs/2612.20495' },
  { label: 'Energy per token in coding agents', href: 'https://arxiv.org/abs/2605.27787' },
  { label: 'Google on Gemini prompts', href: 'https://arxiv.org/abs/2508.15734' },
]

type Draft = Record<string, string>

function toDraft(s: EnergySettings): Draft {
  const d: Draft = {}
  for (const b of BOUNDS) for (const f of FACTORS) d[`${b.key}.${f.key}`] = String(s[b.key][f.key])
  for (const s2 of SCALES) d[s2.key] = String(s[s2.key])
  return d
}

function fromDraft(d: Draft): EnergySettings | null {
  const num = (k: string) => (d[k].trim() === '' ? NaN : Number(d[k]))
  const factors = (b: string): EnergyFactors => ({
    input_per_m: num(`${b}.input_per_m`),
    cache_write_per_m: num(`${b}.cache_write_per_m`),
    cached_input_per_m: num(`${b}.cached_input_per_m`),
    output_per_m: num(`${b}.output_per_m`),
  })
  if (Object.keys(d).some((k) => !Number.isFinite(num(k)))) return null
  return { low: factors('low'), central: factors('central'), high: factors('high'), medium_scale: num('medium_scale'), small_scale: num('small_scale') }
}

export default function EnergySettingsCard({
  refreshKey,
  onSaved,
  onToast,
  errorMessage,
}: {
  refreshKey: number
  onSaved: () => void
  onToast: (msg: string, tone?: 'ok' | 'err') => void
  errorMessage: (e: unknown) => string
}) {
  const [data, setData] = useState<EnergySettingsResponse | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const accept = (res: EnergySettingsResponse) => {
    setData(res)
    setDraft(toDraft(res.settings))
    setError('')
  }

  // Live refreshes must not discard edits, so the draft is only replaced while it is unchanged.
  useEffect(() => {
    const ctl = new AbortController()
    api
      .get<EnergySettingsResponse>('/api/energy', undefined, ctl.signal)
      .then((res) => {
        setDraft((cur) => (cur && data && JSON.stringify(cur) !== JSON.stringify(toDraft(data.settings)) ? cur : toDraft(res.settings)))
        setData(res)
        setError('')
      })
      .catch((e) => {
        if (!ctl.signal.aborted) setError(errorMessage(e))
      })
    return () => ctl.abort()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refreshKey])

  const run = async (action: () => Promise<EnergySettingsResponse>, done: string) => {
    setBusy(true)
    try {
      accept(await action())
      onToast(done)
      onSaved()
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  const save = (e: FormEvent) => {
    e.preventDefault()
    const settings = draft && fromDraft(draft)
    if (!settings) {
      setError('Every factor must be a number.')
      return
    }
    void run(() => api.adminPut('/api/admin/energy', settings), 'Saved energy factors')
  }

  const input = (key: string, label: string) => (
    <input
      className="input full mono"
      type="number"
      step="any"
      min="0"
      aria-label={label}
      value={draft?.[key] ?? ''}
      onChange={(e) => setDraft((d) => (d ? { ...d, [key]: e.target.value } : d))}
    />
  )
  const dirty = !!data && !!draft && JSON.stringify(draft) !== JSON.stringify(toDraft(data.settings))

  return (
    <Card title="Energy factors (Wh per 1M tokens)" actions={data?.customized ? <Badge tone="info">Customized</Badge> : undefined}>
      <p className="muted" style={{ marginTop: 0, marginBottom: 12 }}>
        Providers do not publish energy per token, so these factors combine published estimates with measurements of open models. They apply to large models from every provider, and include data center overhead. Changes apply to your full history immediately.
      </p>
      {error && <ErrorBox error={error} />}
      {!draft ? (
        !error && <Spinner />
      ) : (
        <form onSubmit={save}>
          <div className="table-wrap">
            <table className="table dense energy-factors">
              <thead>
                <tr>
                  <th>Token type</th>
                  {BOUNDS.map((b) => <th key={b.key}>{b.label}</th>)}
                  <th className="hide-md">Basis of the defaults</th>
                </tr>
              </thead>
              <tbody>
                {FACTORS.map((f) => (
                  <tr key={f.key}>
                    <td>{f.label}</td>
                    {BOUNDS.map((b) => <td key={b.key}>{input(`${b.key}.${f.key}`, `${f.label}, ${b.label.toLowerCase()}`)}</td>)}
                    <td className="muted small hide-md">{f.basis}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="rate-grid">
            {SCALES.map((s) => (
              <div key={s.key}>
                <span className="field-label">{s.label} <span className="muted">(× large; {s.hint})</span></span>
                {input(s.key, `${s.label} scale`)}
              </div>
            ))}
          </div>
          <div className="toolbar" style={{ marginTop: 14 }}>
            <button type="submit" className="btn btn-primary" disabled={busy || !dirty}>Save factors</button>
            <button
              type="button"
              className="btn"
              disabled={busy || !data?.customized}
              onClick={() => void run(() => api.adminDelete('/api/admin/energy'), 'Restored default energy factors')}
            >
              <Icon name="rotate-ccw" size={14} /> Restore defaults
            </button>
          </div>
        </form>
      )}
      <p className="muted small" style={{ marginTop: 12, marginBottom: 0 }}>
        Sources:{' '}
        {SOURCES.map((s, i) => (
          <span key={s.href}>
            {i > 0 && ' · '}
            <a href={s.href} target="_blank" rel="noreferrer">{s.label}</a>
          </span>
        ))}
      </p>
    </Card>
  )
}
