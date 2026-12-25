import { useEffect, useRef, useState } from 'react'
import { colorFor } from '../colors'
import { equivalents, fmtEnergy, fmtEnergyRange, homeShare } from '../energy'
import { fmtCompact, fmtInt, fmtPct, fmtUSD } from '../format'
import { usePersistentBool, usePersistentState } from '../hooks'
import type { WrappedResponse } from '../types'
import { Card, Icon, Segmented } from './ui'

export type ShareLayout = 'bento' | 'joyplot' | 'models' | 'rhythm' | 'energy'
export type ShareFormat = 'wide' | 'square' | 'story'
export type ShareTheme = 'sage' | 'midnight' | 'paper'

const SHARE_LAYOUTS: readonly ShareLayout[] = ['bento', 'joyplot', 'models', 'rhythm', 'energy']
const SHARE_FORMATS: readonly ShareFormat[] = ['wide', 'square', 'story']
const SHARE_THEMES: readonly ShareTheme[] = ['sage', 'midnight', 'paper']

// Logical canvas sizes tuned so typography and charts stay large and legible on mobile feeds.
// Exported at 2x DPR (e.g. 2400x1350, 1600x1600, 1280x1920 PNG).
const DIMENSIONS: Record<ShareFormat, { w: number; h: number; label: string }> = {
  wide: { w: 1200, h: 675, label: '16:9 Wide' },
  square: { w: 800, h: 800, label: '1:1 Square' },
  story: { w: 640, h: 960, label: '2:3 Vertical' },
}

interface Palette {
  bg: string
  bg2: string
  card: string
  border: string
  text: string
  text2: string
  muted: string
  accent: string
  accentSoft: string
  barBg: string
  joyFill: string
  joyStroke: string
}

const PALETTES: Record<ShareTheme, Palette> = {
  sage: {
    bg: '#1e242c',
    bg2: '#262e39',
    card: '#2a313d',
    border: '#3e4858',
    text: '#e6eee8',
    text2: '#b8c7be',
    muted: '#8da095',
    accent: '#98be9b',
    accentSoft: 'rgba(152, 190, 155, 0.16)',
    barBg: '#343d4b',
    joyFill: 'rgba(152, 190, 155, 0.24)',
    joyStroke: '#98be9b',
  },
  midnight: {
    bg: '#0b0e14',
    bg2: '#111622',
    card: '#141a26',
    border: '#252f42',
    text: '#f1f5f9',
    text2: '#cbd5e1',
    muted: '#8695ab',
    accent: '#34d399',
    accentSoft: 'rgba(52, 211, 153, 0.15)',
    barBg: '#1e2636',
    joyFill: 'rgba(52, 211, 153, 0.24)',
    joyStroke: '#34d399',
  },
  paper: {
    bg: '#f5f4ef',
    bg2: '#ecebe4',
    card: '#ffffff',
    border: '#d6d4cb',
    text: '#1c2420',
    text2: '#3f4c45',
    muted: '#66746c',
    accent: '#2f5d46',
    accentSoft: 'rgba(47, 93, 70, 0.11)',
    barBg: '#e7e6de',
    joyFill: 'rgba(47, 93, 70, 0.18)',
    joyStroke: '#2f5d46',
  },
}

const WEEKDAY_NAMES = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']
const SANS = 'Inter, ui-sans-serif, system-ui, -apple-system, sans-serif'
const MONO = 'ui-monospace, "SF Mono", Menlo, Consolas, monospace'

function roundRect(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, r: number) {
  const rr = Math.min(r, w / 2, h / 2)
  ctx.beginPath()
  ctx.moveTo(x + rr, y)
  ctx.arcTo(x + w, y, x + w, y + h, rr)
  ctx.arcTo(x + w, y + h, x, y + h, rr)
  ctx.arcTo(x, y + h, x, y, rr)
  ctx.arcTo(x, y, x + w, y, rr)
  ctx.closePath()
}

function fitText(ctx: CanvasRenderingContext2D, text: string, maxW: number): string {
  if (ctx.measureText(text).width <= maxW) return text
  let lo = 0
  let hi = text.length
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1
    if (ctx.measureText(text.slice(0, mid) + '…').width <= maxW) lo = mid
    else hi = mid - 1
  }
  return lo <= 1 ? '…' : text.slice(0, lo) + '…'
}

function fmtMinuteClock(minute: number): string {
  const h = Math.floor(minute / 60) % 24
  const m = minute % 60
  const ampm = h >= 12 ? 'PM' : 'AM'
  const h12 = h % 12 === 0 ? 12 : h % 12
  return `${h12}:${String(m).padStart(2, '0')} ${ampm}`
}

function fmtHourShort(h: number): string {
  if (h === 0) return '12a'
  if (h === 12) return '12p'
  return h < 12 ? `${h}a` : `${h - 12}p`
}

function codingPersona(hours: number[]): { badge: string; peakHour: number } {
  let peakHour = 0
  let peakVal = -1
  let night = 0
  let morning = 0
  let afternoon = 0
  let evening = 0
  for (let h = 0; h < 24; h++) {
    const v = hours[h] ?? 0
    if (v > peakVal) {
      peakVal = v
      peakHour = h
    }
    if (h >= 22 || h < 5) night += v
    else if (h < 12) morning += v
    else if (h < 17) afternoon += v
    else evening += v
  }
  const total = night + morning + afternoon + evening || 1
  if (night / total >= 0.25) return { badge: 'Night Owl', peakHour }
  if (morning / total >= 0.4) return { badge: 'Early Bird', peakHour }
  if (evening / total >= 0.35) return { badge: 'Evening Builder', peakHour }
  return { badge: 'Daytime Shipper', peakHour }
}

function drawJoyplot(
  ctx: CanvasRenderingContext2D,
  data: WrappedResponse,
  x: number,
  y: number,
  w: number,
  h: number,
  pal: Palette,
  compact: boolean,
) {
  const rows = data.joy ?? []
  if (rows.length === 0) return

  let maxV = 0.5
  for (const row of rows) {
    for (const v of row) {
      if (v > maxV) maxV = v
    }
  }

  const labelW = compact ? 66 : 78
  const plotX = x + labelW
  const plotW = w - labelW - 6
  const topPad = 24
  const bottomPad = 28
  const availH = Math.max(48, h - topPad - bottomPad)
  const stepY = rows.length > 1 ? availH / (rows.length - 1) : availH
  const amp = Math.min(stepY * 2.5, availH * 0.24)

  const axisY = y + h - bottomPad

  ctx.save()
  ctx.strokeStyle = pal.border
  ctx.globalAlpha = 0.5
  ctx.lineWidth = 1
  for (const hr of [0, 6, 12, 18, 24]) {
    const gx = plotX + (hr / 24) * plotW
    ctx.beginPath()
    ctx.moveTo(gx, y + 4)
    ctx.lineTo(gx, axisY)
    ctx.stroke()
  }
  ctx.strokeStyle = pal.muted
  for (let hr = 0; hr <= 24; hr++) {
    const gx = plotX + (hr / 24) * plotW
    const isMajor = hr % 6 === 0
    ctx.globalAlpha = isMajor ? 0.7 : 0.45
    ctx.beginPath()
    ctx.moveTo(gx, axisY)
    ctx.lineTo(gx, axisY + (isMajor ? 6 : 3.5))
    ctx.stroke()
  }
  ctx.restore()

  const labelEvery = rows.length > 22 ? 6 : rows.length > 12 ? 4 : 2

  for (let di = 0; di < rows.length; di++) {
    const row = rows[di]
    const baseY = y + topPad + di * stepY
    const bins = row.length || 1

    const traceWave = () => {
      ctx.beginPath()
      ctx.moveTo(plotX, baseY)
      for (let bi = 0; bi < bins; bi++) {
        const px = plotX + (bi / (bins - 1 || 1)) * plotW
        const py = baseY - (row[bi] / maxV) * amp
        ctx.lineTo(px, py)
      }
      ctx.lineTo(plotX + plotW, baseY)
      ctx.closePath()
    }

    traceWave()
    ctx.fillStyle = pal.card
    ctx.fill()

    traceWave()
    ctx.fillStyle = pal.joyFill
    ctx.fill()

    ctx.beginPath()
    for (let bi = 0; bi < bins; bi++) {
      const px = plotX + (bi / (bins - 1 || 1)) * plotW
      const py = baseY - (row[bi] / maxV) * amp
      if (bi === 0) ctx.moveTo(px, py)
      else ctx.lineTo(px, py)
    }
    ctx.strokeStyle = pal.joyStroke
    ctx.lineWidth = di === rows.length - 1 ? 2.4 : 1.65
    ctx.globalAlpha = 0.58 + 0.42 * (di / Math.max(1, rows.length - 1))
    ctx.stroke()
    ctx.globalAlpha = 1

    if (di % labelEvery === 0 || di === rows.length - 1) {
      const rawLbl = data.days[di] ?? ''
      // Strip weekday prefix on compact cards ("Thu Nov 19" -> "Nov 19") so labels stay crisp and large
      const shortLbl = compact && rawLbl.split(' ').length === 3 ? rawLbl.split(' ').slice(1).join(' ') : rawLbl
      ctx.fillStyle = pal.muted
      ctx.font = `600 ${compact ? 13 : 12.5}px ${SANS}`
      ctx.textAlign = 'right'
      ctx.textBaseline = 'middle'
      ctx.fillText(shortLbl, plotX - 10, baseY)
    }
  }

  ctx.fillStyle = pal.muted
  ctx.font = `600 ${compact ? 13 : 12.5}px ${SANS}`
  ctx.textAlign = 'center'
  ctx.textBaseline = 'top'
  for (const [hr, lbl] of [
    [0, '12am'],
    [6, '6am'],
    [12, '12pm'],
    [18, '6pm'],
    [24, '12am'],
  ] as const) {
    const gx = plotX + (hr / 24) * plotW
    ctx.fillText(lbl, gx, y + h - bottomPad + 9)
  }
}

function drawShareCanvas(
  canvas: HTMLCanvasElement,
  data: WrappedResponse,
  layout: ShareLayout,
  format: ShareFormat,
  theme: ShareTheme,
  showCost: boolean,
  handle: string,
) {
  const { w, h } = DIMENSIONS[format]
  const dpr = 2
  canvas.width = w * dpr
  canvas.height = h * dpr
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  ctx.scale(dpr, dpr)

  const pal = PALETTES[theme]
  const isStory = format === 'story'
  const isSquare = format === 'square'
  const compact = isStory || isSquare
  const pad = format === 'wide' ? 40 : isSquare ? 34 : 30
  const gap = format === 'wide' ? 16 : 14

  // Background gradient
  const grad = ctx.createLinearGradient(0, 0, w, h)
  grad.addColorStop(0, pal.bg)
  grad.addColorStop(1, pal.bg2)
  ctx.fillStyle = grad
  ctx.fillRect(0, 0, w, h)

  // Decorative glow
  const glow = ctx.createRadialGradient(w * 0.88, h * 0.08, 10, w * 0.88, h * 0.08, w * 0.5)
  glow.addColorStop(0, pal.accentSoft)
  glow.addColorStop(1, 'transparent')
  ctx.fillStyle = glow
  ctx.fillRect(0, 0, w, h)

  // Header
  const titleText = handle.trim() ? `${handle.trim()} · AI Wrapped` : 'AI Ledger Wrapped'
  const periodText = data.start && data.end ? `${data.start} → ${data.end} (${data.window_days}d)` : 'Usage Summary'
  const persona = codingPersona(data.hours)
  const pillText = `${persona.badge} · Peak ${fmtHourShort(persona.peakHour)}`

  const markSz = compact ? 38 : 36
  roundRect(ctx, pad, pad, markSz, markSz, 10)
  ctx.fillStyle = pal.accent
  ctx.fill()
  ctx.fillStyle = pal.bg
  ctx.font = `800 ${compact ? 21 : 19}px ${SANS}`
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  ctx.fillText('L', pad + markSz / 2, pad + markSz / 2 + 1)

  ctx.font = `600 ${compact ? 13.5 : 13.5}px ${SANS}`
  const pillW = ctx.measureText(pillText).width + 26
  const pillH = 30

  ctx.textAlign = 'left'
  ctx.textBaseline = 'top'
  ctx.fillStyle = pal.text
  ctx.font = `700 ${compact ? 26 : 28}px ${SANS}`
  const maxTitleW = isStory ? w - pad * 2 - markSz - 14 : w - pad * 2 - markSz - pillW - 28
  ctx.fillText(fitText(ctx, titleText, maxTitleW), pad + markSz + 14, pad - 2)

  ctx.fillStyle = pal.muted
  ctx.font = `500 ${compact ? 14 : 14.5}px ${SANS}`
  ctx.fillText(periodText, pad + markSz + 14, pad + 30)

  let bodyTop = pad + 66
  if (isStory) {
    const py = pad + 56
    roundRect(ctx, pad, py, pillW, pillH, 15)
    ctx.fillStyle = pal.accentSoft
    ctx.fill()
    ctx.strokeStyle = pal.accent
    ctx.lineWidth = 1.2
    ctx.stroke()
    ctx.fillStyle = pal.accent
    ctx.font = `600 13.5px ${SANS}`
    ctx.textAlign = 'center'
    ctx.textBaseline = 'middle'
    ctx.fillText(pillText, pad + pillW / 2, py + pillH / 2)
    bodyTop = py + pillH + 16
  } else {
    const py = pad + 4
    roundRect(ctx, w - pad - pillW, py, pillW, pillH, 15)
    ctx.fillStyle = pal.accentSoft
    ctx.fill()
    ctx.strokeStyle = pal.accent
    ctx.lineWidth = 1.2
    ctx.stroke()
    ctx.fillStyle = pal.accent
    ctx.font = `600 13.5px ${SANS}`
    ctx.textAlign = 'center'
    ctx.textBaseline = 'middle'
    ctx.fillText(pillText, w - pad - pillW / 2, py + pillH / 2)
  }

  const footerH = 32
  const bodyH = h - bodyTop - pad - footerH
  const bodyW = w - pad * 2

  const drawBox = (x: number, y: number, bw: number, bh: number) => {
    roundRect(ctx, x, y, bw, bh, 16)
    ctx.fillStyle = pal.card
    ctx.fill()
    ctx.strokeStyle = pal.border
    ctx.lineWidth = 1
    ctx.stroke()
  }

  const drawMetricTile = (
    x: number,
    y: number,
    bw: number,
    bh: number,
    label: string,
    val: string,
    sub: string,
    accentVal = false,
  ) => {
    drawBox(x, y, bw, bh)
    const tx = x + 18
    const maxW = bw - 36
    ctx.textAlign = 'left'
    ctx.textBaseline = 'top'
    ctx.fillStyle = pal.muted
    ctx.font = `700 ${compact ? 12.5 : 12.5}px ${SANS}`
    ctx.fillText(fitText(ctx, label.toUpperCase(), maxW), tx, y + 15)

    const valSize = bh >= 112 ? 38 : 34
    ctx.fillStyle = accentVal ? pal.accent : pal.text
    ctx.font = `800 ${valSize}px ${SANS}`
    ctx.fillText(fitText(ctx, val, maxW), tx, y + 36)

    ctx.fillStyle = pal.text2
    ctx.font = `500 ${compact ? 14 : 13.5}px ${SANS}`
    ctx.fillText(fitText(ctx, sub, maxW), tx, y + (bh >= 112 ? 84 : 78))
  }

  const cacheText = data.cache_share != null ? fmtPct(data.cache_share) : '—'
  const costVal = showCost ? fmtUSD(data.cost, 0) : `${fmtInt(data.events)}`
  const costLbl = showCost ? 'API List Value' : 'Model Responses'
  const costSub = showCost
    ? `${fmtInt(data.events)} calls · ${fmtInt(data.sessions)} sessions`
    : `${fmtInt(data.sessions)} sessions · ${fmtInt(data.tool_calls)} tools`

  if (layout === 'bento') {
    const kpiCols = format === 'wide' ? 4 : 2
    const kpiRows = format === 'wide' ? 1 : 2
    const kpiH = format === 'wide' ? 108 : isSquare ? 108 : 114
    const kpiW = (bodyW - gap * (kpiCols - 1)) / kpiCols

    const tiles = [
      { l: 'Total Tokens', v: fmtCompact(data.tokens.total), s: `${fmtCompact(data.tokens.output)} out · ${fmtCompact(data.tokens.reasoning)} think`, a: true },
      { l: costLbl, v: costVal, s: costSub, a: false },
      { l: 'Peak Agents', v: `${data.peak.agents || 1}×`, s: data.peak.day ? `${data.peak.day} · ${fmtMinuteClock(data.peak.minute)}` : `Avg peak ${data.avg_daily_peak}×/day`, a: false },
      { l: 'Cache Hit Rate', v: cacheText, s: `${data.active_days} active days · ${data.longest_streak}d streak`, a: false },
    ]
    tiles.forEach((t, i) => {
      const col = i % kpiCols
      const row = Math.floor(i / kpiCols)
      drawMetricTile(pad + col * (kpiW + gap), bodyTop + row * (kpiH + gap), kpiW, kpiH, t.l, t.v, t.s, t.a)
    })

    const lowerY = bodyTop + kpiRows * kpiH + kpiRows * gap
    const lowerH = bodyH - (kpiRows * kpiH + kpiRows * gap)

    if (format === 'wide') {
      const leftW = bodyW * 0.56
      const rightW = bodyW - leftW - gap
      drawBox(pad, lowerY, leftW, lowerH)
      ctx.textAlign = 'left'
      ctx.textBaseline = 'top'
      ctx.fillStyle = pal.text
      ctx.font = `700 16px ${SANS}`
      ctx.fillText('Concurrent Coding Agents (5-min ridgeline)', pad + 18, lowerY + 16)
      drawJoyplot(ctx, data, pad + 14, lowerY + 42, leftW - 28, lowerH - 52, pal, false)

      drawBox(pad + leftW + gap, lowerY, rightW, lowerH)
      drawModelList(ctx, data, pad + leftW + gap + 18, lowerY + 16, rightW - 36, lowerH - 32, pal, showCost, 6, false)
    } else {
      const topH = lowerH * (isStory ? 0.48 : 0.49)
      const botH = lowerH - topH - gap
      drawBox(pad, lowerY, bodyW, topH)
      ctx.textAlign = 'left'
      ctx.textBaseline = 'top'
      ctx.fillStyle = pal.text
      ctx.font = `700 16.5px ${SANS}`
      ctx.fillText('Concurrent Coding Agents', pad + 18, lowerY + 15)
      drawJoyplot(ctx, data, pad + 12, lowerY + 42, bodyW - 24, topH - 50, pal, true)

      drawBox(pad, lowerY + topH + gap, bodyW, botH)
      drawModelList(ctx, data, pad + 18, lowerY + topH + gap + 15, bodyW - 36, botH - 30, pal, showCost, isStory ? 5 : 4, true)
    }
  } else if (layout === 'joyplot') {
    const stripH = isStory ? 112 : 108
    let plotY = bodyTop + stripH + gap
    if (isStory) {
      const tw = (bodyW - gap) / 2
      drawMetricTile(pad, bodyTop, tw, stripH, 'Peak Agents', `${data.peak.agents || 1}×`, data.peak.day ? `${data.peak.day} · ${fmtMinuteClock(data.peak.minute)}` : 'Max active agents', true)
      drawMetricTile(pad + tw + gap, bodyTop, tw, stripH, 'Total Tokens', fmtCompact(data.tokens.total), showCost ? `${fmtUSD(data.cost, 0)} list value · ${cacheText}` : `${fmtInt(data.sessions)} sessions · ${data.active_days}d`, false)
    } else {
      const tw = (bodyW - gap * 2) / 3
      drawMetricTile(pad, bodyTop, tw, stripH, 'Peak Agents', `${data.peak.agents || 1}×`, data.peak.day ? `${data.peak.day} · ${fmtMinuteClock(data.peak.minute)}` : 'Max active agents', true)
      drawMetricTile(pad + tw + gap, bodyTop, tw, stripH, 'Total Tokens', fmtCompact(data.tokens.total), `${fmtInt(data.sessions)} sessions · ${data.active_days}d active`, false)
      drawMetricTile(pad + (tw + gap) * 2, bodyTop, tw, stripH, showCost ? 'API List Value' : 'Avg Daily Peak', showCost ? fmtUSD(data.cost, 0) : `${data.avg_daily_peak}×`, showCost ? `Avg peak ${data.avg_daily_peak}× · ${cacheText} cached` : `${cacheText} cache hit rate`, false)
    }

    const plotH = bodyH - (plotY - bodyTop)
    drawBox(pad, plotY, bodyW, plotH)
    ctx.textAlign = 'left'
    ctx.textBaseline = 'top'
    ctx.fillStyle = pal.text
    ctx.font = `700 ${compact ? 17 : 16.5}px ${SANS}`
    ctx.fillText(`Agent Concurrency Over ${data.days.length} Days`, pad + 20, plotY + 16)
    drawJoyplot(ctx, data, pad + 14, plotY + 46, bodyW - 28, plotH - 56, pal, compact)
  } else if (layout === 'models') {
    const topH = isStory ? 112 : 108
    const topModel = data.by_model[0]?.model ?? '—'
    if (isStory) {
      const tw = (bodyW - gap) / 2
      drawMetricTile(pad, bodyTop, tw, topH, 'Top Model', topModel, `${fmtCompact(data.by_model[0]?.tokens ?? 0)} tokens`, true)
      drawMetricTile(pad + tw + gap, bodyTop, tw, topH, costLbl, costVal, `${cacheText} cache · ${fmtInt(data.model_switches)} switches`, false)
    } else {
      const tw = (bodyW - gap * 2) / 3
      drawMetricTile(pad, bodyTop, tw, topH, 'Top Model', topModel, `${fmtCompact(data.by_model[0]?.tokens ?? 0)} tokens`, true)
      drawMetricTile(pad + tw + gap, bodyTop, tw, topH, costLbl, costVal, costSub, false)
      drawMetricTile(pad + (tw + gap) * 2, bodyTop, tw, topH, 'Cache Hit Share', cacheText, `${fmtInt(data.model_switches)} model switches`, false)
    }

    const mainY = bodyTop + topH + gap
    const mainH = bodyH - topH - gap
    if (format === 'wide') {
      const leftW = bodyW * 0.62
      const rightW = bodyW - leftW - gap
      drawBox(pad, mainY, leftW, mainH)
      drawModelList(ctx, data, pad + 20, mainY + 18, leftW - 40, mainH - 36, pal, showCost, 7, false)

      drawBox(pad + leftW + gap, mainY, rightW, mainH)
      drawHarnessAndTools(ctx, data, pad + leftW + gap + 20, mainY + 18, rightW - 40, mainH - 36, pal, false)
    } else {
      const mH = mainH * 0.56
      const bH = mainH - mH - gap
      drawBox(pad, mainY, bodyW, mH)
      drawModelList(ctx, data, pad + 18, mainY + 16, bodyW - 36, mH - 32, pal, showCost, isStory ? 6 : 5, true)
      drawBox(pad, mainY + mH + gap, bodyW, bH)
      drawHarnessAndTools(ctx, data, pad + 18, mainY + mH + gap + 16, bodyW - 36, bH - 32, pal, true)
    }
  } else if (layout === 'energy') {
    const topH = isStory ? 112 : 108
    const wh = data.energy.energy_wh
    const tiles = [
      { l: 'Estimated Energy', v: `~${fmtEnergy(wh)}`, s: fmtEnergyRange(data.energy) },
      { l: 'Vs. a US Home', v: fmtPct(homeShare(wh, data.window_days), 0), s: `of its electricity over ${data.window_days}d` },
      { l: 'Total Tokens', v: fmtCompact(data.tokens.total), s: `${cacheText} cache hit rate` },
    ].slice(0, isStory ? 2 : 3)
    const tw = (bodyW - gap * (tiles.length - 1)) / tiles.length
    tiles.forEach((t, i) => drawMetricTile(pad + i * (tw + gap), bodyTop, tw, topH, t.l, t.v, t.s, i === 0))

    const listY = bodyTop + topH + gap
    const listH = bodyH - topH - gap
    drawBox(pad, listY, bodyW, listH)
    drawEquivalents(ctx, wh, pad + 22, listY + 18, bodyW - 44, listH - 36, pal)
  } else {
    // rhythm layout
    const topH = isStory ? 112 : 108
    const medTurn = data.turns ? formatSec(data.turns.median_s) : '—'
    if (isStory) {
      const tw = (bodyW - gap) / 2
      drawMetricTile(pad, bodyTop, tw, topH, 'Coding Streak', `${data.longest_streak} days`, `${data.active_days} of ${data.window_days} days active`, true)
      drawMetricTile(pad + tw + gap, bodyTop, tw, topH, 'Median Turn', medTurn, data.turns ? `${fmtInt(data.turns.n)} turns · ${data.turns.total_hours}h` : `${fmtInt(data.sessions)} sessions`, false)
    } else {
      const tw = (bodyW - gap * 2) / 3
      drawMetricTile(pad, bodyTop, tw, topH, 'Coding Streak', `${data.longest_streak} days`, `${data.active_days} of ${data.window_days} days active`, true)
      drawMetricTile(pad + tw + gap, bodyTop, tw, topH, 'Median Turn', medTurn, data.turns ? `${fmtInt(data.turns.n)} turns · ${data.turns.total_hours}h total` : `${fmtInt(data.sessions)} sessions`, false)
      drawMetricTile(pad + (tw + gap) * 2, bodyTop, tw, topH, 'Peak Hour', fmtHourShort(persona.peakHour), `${persona.badge} · ${fmtInt(data.events)} calls`, false)
    }

    const chartY = bodyTop + topH + gap
    const chartH = bodyH - topH - gap
    if (format === 'wide') {
      const hrW = bodyW * 0.62
      const wdW = bodyW - hrW - gap
      drawBox(pad, chartY, hrW, chartH)
      drawHourlyBars(ctx, data.hours, pad + 20, chartY + 18, hrW - 40, chartH - 36, pal, false)
      drawBox(pad + hrW + gap, chartY, wdW, chartH)
      drawWeekdayBars(ctx, data.weekdays, pad + hrW + gap + 20, chartY + 18, wdW - 40, chartH - 36, pal, false)
    } else {
      const hrH = chartH * 0.48
      const wdH = chartH - hrH - gap
      drawBox(pad, chartY, bodyW, hrH)
      drawHourlyBars(ctx, data.hours, pad + 18, chartY + 16, bodyW - 36, hrH - 32, pal, true)
      drawBox(pad, chartY + hrH + gap, bodyW, wdH)
      drawWeekdayBars(ctx, data.weekdays, pad + 18, chartY + hrH + gap + 16, bodyW - 36, wdH - 32, pal, true)
    }
  }

  // Footer
  ctx.textAlign = 'left'
  ctx.textBaseline = 'bottom'
  ctx.fillStyle = pal.muted
  ctx.font = `500 ${compact ? 13 : 13.5}px ${SANS}`
  ctx.fillText(isStory ? 'AI Ledger · 100% local' : 'Generated locally by AI Ledger · 100% private', pad, h - pad + 10)
  ctx.textAlign = 'right'
  ctx.fillText(`All-time: ${fmtCompact(data.all_time.tokens)} tokens`, w - pad, h - pad + 10)
}

function drawEquivalents(ctx: CanvasRenderingContext2D, wh: number, x: number, y: number, w: number, h: number, pal: Palette) {
  ctx.textAlign = 'left'
  ctx.textBaseline = 'top'
  ctx.fillStyle = pal.text
  ctx.font = `700 16.5px ${SANS}`
  ctx.fillText('Roughly the Same Energy As', x, y)

  const items = equivalents(wh)
  const top = y + 36
  const rowH = (h - 36) / Math.max(items.length, 1)
  const valueSize = Math.min(32, rowH * 0.62)
  ctx.font = `800 ${valueSize}px ${SANS}`
  const valueW = Math.max(0, ...items.map((e) => ctx.measureText(e.value).width))
  items.forEach((e, i) => {
    const cy = top + (i + 0.5) * rowH
    ctx.textBaseline = 'middle'
    ctx.textAlign = 'right'
    ctx.fillStyle = pal.accent
    ctx.font = `800 ${valueSize}px ${SANS}`
    ctx.fillText(e.value, x + valueW, cy)
    ctx.textAlign = 'left'
    ctx.fillStyle = pal.text2
    ctx.font = `500 17px ${SANS}`
    ctx.fillText(fitText(ctx, e.label, w - valueW - 16), x + valueW + 16, cy)
  })
}

function drawModelList(
  ctx: CanvasRenderingContext2D,
  data: WrappedResponse,
  x: number,
  y: number,
  w: number,
  h: number,
  pal: Palette,
  showCost: boolean,
  maxItems: number,
  compact: boolean,
) {
  ctx.textAlign = 'left'
  ctx.textBaseline = 'top'
  ctx.fillStyle = pal.text
  ctx.font = `700 ${compact ? 16.5 : 16}px ${SANS}`
  ctx.fillText('Top Models', x, y)

  const items = data.by_model.slice(0, maxItems)
  if (items.length === 0) return
  const maxMetric = Math.max(...items.map((m) => (showCost && data.cost > 0 ? m.cost : m.tokens)), 1)
  const listTop = y + 32
  const rowH = Math.min(58, Math.max(40, (h - 32) / items.length))

  items.forEach((m, idx) => {
    const ry = listTop + idx * rowH
    const c = colorFor(m.model, idx)
    const val = showCost && data.cost > 0 ? m.cost : m.tokens
    const pct = Math.max(0.04, val / maxMetric)

    ctx.fillStyle = c
    ctx.beginPath()
    ctx.arc(x + 6, ry + 10, 5, 0, Math.PI * 2)
    ctx.fill()

    ctx.textAlign = 'right'
    ctx.fillStyle = pal.text2
    ctx.font = `600 ${compact ? 14.5 : 14}px ${SANS}`
    const rightTxt = showCost && data.cost > 0 ? `${fmtUSD(m.cost, 0)} · ${fmtCompact(m.tokens)}` : `${fmtCompact(m.tokens)} tok`
    const rightW = ctx.measureText(rightTxt).width
    ctx.fillText(rightTxt, x + w, ry + 2)

    ctx.fillStyle = pal.text
    ctx.font = `600 ${compact ? 14.5 : 14}px ${MONO}`
    ctx.textAlign = 'left'
    ctx.fillText(fitText(ctx, m.model, w - rightW - 30), x + 18, ry + 2)

    const barY = ry + 25
    const barH = compact ? 9 : 8
    roundRect(ctx, x + 18, barY, w - 18, barH, 4.5)
    ctx.fillStyle = pal.barBg
    ctx.fill()
    roundRect(ctx, x + 18, barY, (w - 18) * pct, barH, 4.5)
    ctx.fillStyle = c
    ctx.fill()
  })
}

function drawHarnessAndTools(
  ctx: CanvasRenderingContext2D,
  data: WrappedResponse,
  x: number,
  y: number,
  w: number,
  h: number,
  pal: Palette,
  sideBySide: boolean,
) {
  const drawHarnesses = (hx: number, hy: number, hw: number) => {
    ctx.textAlign = 'left'
    ctx.textBaseline = 'top'
    ctx.fillStyle = pal.text
    ctx.font = `700 16px ${SANS}`
    ctx.fillText('Harnesses', hx, hy)

    const harnesses = data.by_harness.slice(0, 5)
    const totalEv = harnesses.reduce((a, b) => a + b.events, 0) || 1
    let curY = hy + 32
    harnesses.forEach((hr, i) => {
      const c = colorFor(hr.harness, i)
      ctx.fillStyle = c
      ctx.beginPath()
      ctx.arc(hx + 6, curY + 9, 5, 0, Math.PI * 2)
      ctx.fill()

      ctx.fillStyle = pal.text
      ctx.font = `600 14.5px ${SANS}`
      ctx.textAlign = 'left'
      ctx.fillText(fitText(ctx, hr.harness, hw - 64), hx + 18, curY + 1)

      ctx.fillStyle = pal.muted
      ctx.textAlign = 'right'
      ctx.fillText(`${Math.round((hr.events / totalEv) * 100)}%`, hx + hw, curY + 1)
      curY += 30
    })
    return curY
  }

  const drawTools = (tx: number, ty: number, tw: number, maxH: number) => {
    ctx.textAlign = 'left'
    ctx.textBaseline = 'top'
    ctx.fillStyle = pal.text
    ctx.font = `700 16px ${SANS}`
    ctx.fillText('Most Used Tools', tx, ty)
    let curY = ty + 32
    const maxRows = Math.max(3, Math.floor((maxH - 32) / 28))
    data.top_tools.slice(0, maxRows).forEach((t) => {
      ctx.fillStyle = pal.text2
      ctx.font = `500 14px ${MONO}`
      ctx.textAlign = 'left'
      ctx.fillText(fitText(ctx, t.tool, tw - 66), tx, curY)
      ctx.textAlign = 'right'
      ctx.fillStyle = pal.muted
      ctx.font = `600 14px ${SANS}`
      ctx.fillText(fmtInt(t.calls), tx + tw, curY)
      curY += 28
    })
  }

  if (sideBySide) {
    const colW = (w - 28) / 2
    drawHarnesses(x, y, colW)
    if (data.top_tools.length > 0) {
      drawTools(x + colW + 28, y, colW, h)
    }
    return
  }

  const afterH = drawHarnesses(x, y, w)
  if (data.top_tools.length > 0 && afterH + 64 < y + h) {
    drawTools(x, afterH + 14, w, y + h - (afterH + 14))
  }
}

function drawHourlyBars(
  ctx: CanvasRenderingContext2D,
  hours: number[],
  x: number,
  y: number,
  w: number,
  h: number,
  pal: Palette,
  compact: boolean,
) {
  ctx.textAlign = 'left'
  ctx.textBaseline = 'top'
  ctx.fillStyle = pal.text
  ctx.font = `700 ${compact ? 16.5 : 16}px ${SANS}`
  ctx.fillText('Activity by Hour of Day (Local)', x, y)

  const maxH = Math.max(...hours, 1)
  const plotY = y + 36
  const plotH = Math.max(48, h - 66)
  const gap = compact ? 4 : 5
  const barW = (w - gap * 23) / 24

  for (let hr = 0; hr < 24; hr++) {
    const v = hours[hr] ?? 0
    const bh = Math.max(3, (v / maxH) * plotH)
    const bx = x + hr * (barW + gap)
    const by = plotY + plotH - bh
    roundRect(ctx, bx, by, barW, bh, 4)
    ctx.fillStyle = v === maxH && v > 0 ? pal.accent : pal.joyStroke
    ctx.globalAlpha = v === maxH ? 1 : 0.48 + 0.44 * (v / maxH)
    ctx.fill()
    ctx.globalAlpha = 1

    if (hr % (compact ? 4 : 3) === 0) {
      ctx.fillStyle = pal.muted
      ctx.font = `600 12.5px ${SANS}`
      ctx.textAlign = 'center'
      ctx.fillText(fmtHourShort(hr), bx + barW / 2, plotY + plotH + 9)
    }
  }
}

function drawWeekdayBars(
  ctx: CanvasRenderingContext2D,
  weekdays: number[],
  x: number,
  y: number,
  w: number,
  h: number,
  pal: Palette,
  compact: boolean,
) {
  ctx.textAlign = 'left'
  ctx.textBaseline = 'top'
  ctx.fillStyle = pal.text
  ctx.font = `700 ${compact ? 16.5 : 16}px ${SANS}`
  ctx.fillText('By Day of Week', x, y)

  const maxW = Math.max(...weekdays, 1)
  const topY = y + 38
  const rowH = Math.min(48, Math.max(28, (h - 42) / 7))
  for (let i = 0; i < 7; i++) {
    const v = weekdays[i] ?? 0
    const ry = topY + i * rowH
    ctx.fillStyle = pal.text2
    ctx.font = `600 14.5px ${SANS}`
    ctx.textAlign = 'left'
    ctx.fillText(WEEKDAY_NAMES[i], x, ry + 2)

    const barX = x + 48
    const barW = w - 114
    const barH = 12
    roundRect(ctx, barX, ry + 5, barW, barH, 6)
    ctx.fillStyle = pal.barBg
    ctx.fill()
    roundRect(ctx, barX, ry + 5, Math.max(5, barW * (v / maxW)), barH, 6)
    ctx.fillStyle = pal.accent
    ctx.globalAlpha = 0.55 + 0.45 * (v / maxW)
    ctx.fill()
    ctx.globalAlpha = 1

    ctx.fillStyle = pal.muted
    ctx.font = `600 13.5px ${SANS}`
    ctx.textAlign = 'right'
    ctx.fillText(fmtCompact(v), x + w, ry + 2)
  }
}

function formatSec(s: number): string {
  if (s < 60) return `${s.toFixed(0)}s`
  const m = Math.floor(s / 60)
  const rem = Math.round(s % 60)
  if (m < 60) return `${m}m ${rem}s`
  return `${Math.floor(m / 60)}h ${m % 60}m`
}

export default function WrappedShareCard({
  data,
  onToast,
  showCost: controlledShowCost,
  onShowCostChange,
  handle: controlledHandle,
  onHandleChange,
}: {
  data: WrappedResponse
  onToast: (msg: string, tone?: 'ok' | 'err') => void
  showCost?: boolean
  onShowCostChange?: (v: boolean) => void
  handle?: string
  onHandleChange?: (v: string) => void
}) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const [layout, setLayout] = usePersistentState<ShareLayout>('ail-wrapped-layout', 'bento', SHARE_LAYOUTS)
  const [format, setFormat] = usePersistentState<ShareFormat>('ail-wrapped-format', 'wide', SHARE_FORMATS)
  const [theme, setTheme] = usePersistentState<ShareTheme>('ail-wrapped-theme', 'sage', SHARE_THEMES)
  const [internalShowCost, setInternalShowCost] = usePersistentBool('ail-wrapped-show-cost', true)
  const [internalHandle, setInternalHandle] = usePersistentState<string>('ail-wrapped-handle', '')
  const [copying, setCopying] = useState(false)

  const showCost = controlledShowCost ?? internalShowCost
  const setShowCost = onShowCostChange ?? setInternalShowCost
  const handle = controlledHandle ?? internalHandle
  const setHandle = onHandleChange ?? setInternalHandle

  useEffect(() => {
    const c = canvasRef.current
    if (!c) return
    drawShareCanvas(c, data, layout, format, theme, showCost, handle)
  }, [data, layout, format, theme, showCost, handle])

  const downloadPNG = () => {
    const c = canvasRef.current
    if (!c) return
    const a = document.createElement('a')
    a.href = c.toDataURL('image/png')
    a.download = `ai-ledger-wrapped-${layout}-${format}-${data.end || 'summary'}.png`
    a.click()
    onToast('Downloaded Wrapped PNG card')
  }

  const copyPNG = async () => {
    const c = canvasRef.current
    if (!c) return
    setCopying(true)
    try {
      const blob = await new Promise<Blob | null>((resolve) => c.toBlob(resolve, 'image/png'))
      if (!blob || typeof ClipboardItem === 'undefined' || !navigator.clipboard?.write) {
        downloadPNG()
        return
      }
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })])
      onToast('Copied PNG image to clipboard')
    } catch {
      onToast('Clipboard image copy unavailable; downloaded PNG instead', 'err')
      downloadPNG()
    } finally {
      setCopying(false)
    }
  }

  return (
    <Card
      title="Social Share Card Studio"
      actions={
        <div className="toolbar">
          <button className="btn btn-sm" onClick={copyPNG} disabled={copying}>
            <Icon name="copy" size={14} />
            {copying ? 'Copying…' : 'Copy PNG'}
          </button>
          <button className="btn btn-sm btn-primary" onClick={downloadPNG}>
            <Icon name="download" size={14} />
            Download PNG
          </button>
        </div>
      }
    >
      <div className="share-controls">
        <Segmented
          size="sm"
          value={layout}
          onChange={setLayout}
          options={[
            { value: 'bento', label: 'Bento' },
            { value: 'joyplot', label: 'Joyplot' },
            { value: 'models', label: 'Models' },
            { value: 'rhythm', label: 'Rhythm' },
            { value: 'energy', label: 'Energy' },
          ]}
        />
        <Segmented
          size="sm"
          value={format}
          onChange={setFormat}
          options={[
            { value: 'wide', label: DIMENSIONS.wide.label },
            { value: 'square', label: DIMENSIONS.square.label },
            { value: 'story', label: DIMENSIONS.story.label },
          ]}
        />
        <Segmented
          size="sm"
          value={theme}
          onChange={setTheme}
          options={[
            { value: 'sage', label: 'Sage Nord' },
            { value: 'midnight', label: 'Midnight' },
            { value: 'paper', label: 'Editorial' },
          ]}
        />
        <input
          className="input share-handle-input"
          placeholder="Optional @handle or title"
          value={handle}
          onChange={(e) => setHandle(e.target.value)}
          maxLength={32}
        />
        <label className="checkbox">
          <input type="checkbox" checked={showCost} onChange={(e) => setShowCost(e.target.checked)} />
          <span>Show API list value ($)</span>
        </label>
      </div>

      <div className={`share-preview-stage format-${format}`}>
        <canvas ref={canvasRef} className="share-canvas" />
      </div>
      <div className="muted small" style={{ marginTop: 10 }}>
        Rendered locally in your browser at 2× retina resolution. Project names, device names, file paths, and prompt text are never included on share cards.
      </div>
    </Card>
  )
}
