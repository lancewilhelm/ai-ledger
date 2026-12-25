import type { EnergyEstimate } from './types'

/** One everyday use of energy, and how many of them equal a given amount of energy. */
export interface Equivalent {
  key: string
  value: string
  label: string
  detail: string
  source: string
}

interface Comparison {
  key: string
  whPerUnit: number
  one: string
  many: string
  detail: string
  source: string
}

const HOME_DAY_WH = (865e3 * 12) / 365

const COMPARISONS: readonly Comparison[] = [
  {
    key: 'home',
    whPerUnit: HOME_DAY_WH,
    one: 'day of electricity for a US home',
    many: 'days of electricity for a US home',
    detail: 'The average US residential customer used 865 kWh a month in 2024 (EIA).',
    source: 'https://www.eia.gov/todayinenergy/detail.php?id=65244',
  },
  {
    key: 'ev',
    whPerUnit: 1000 / 3.6,
    one: 'mile in an electric car',
    many: 'miles in an electric car',
    detail: '3.60 miles per kWh, the average for US electric cars that EPA uses.',
    source: 'https://www.epa.gov/energy/greenhouse-gas-equivalencies-calculator-calculations-and-references',
  },
  {
    key: 'dryer',
    whPerUnit: 3800,
    one: 'load in an electric clothes dryer',
    many: 'loads in an electric clothes dryer',
    detail: '3.8 kWh of drying energy per load (Lawrence Berkeley National Laboratory). Newer dryers use less.',
    source: 'https://hes-documentation.lbl.gov/calculation-methodology/calculation-of-energy-consumption/appliances/clothes-dryer-energy-consumption/drying-energy',
  },
  {
    key: 'phone',
    whPerUnit: 19,
    one: 'smartphone charge',
    many: 'smartphone charges',
    detail: '0.019 kWh per charge (EPA).',
    source: 'https://www.epa.gov/energy/greenhouse-gas-equivalencies-calculator-calculations-and-references',
  },
  {
    key: 'gasoline',
    whPerUnit: 33700,
    one: 'gallon of gasoline, burned',
    many: 'gallons of gasoline, burned',
    detail: '33.7 kWh of heat per gallon (EPA). This compares energy content, not the fuel that a power plant needs.',
    source: 'https://www.fueleconomy.gov/feg/Find.do?action=sbs&id=49743',
  },
  {
    key: 'prompt',
    whPerUnit: 0.24,
    one: 'median Gemini chat prompt',
    many: 'median Gemini chat prompts',
    detail: '0.24 Wh for the median Gemini Apps text prompt in May 2025 (Google).',
    source: 'https://arxiv.org/abs/2508.15734',
  },
]

/** kg of CO2 per kWh of electricity used, US average with line losses (EPA, eGRID 2022). */
const CO2_KG_PER_KWH = 0.394
export const CO2_SOURCE = 'https://www.epa.gov/energy/greenhouse-gas-equivalencies-calculator-calculations-and-references'

export function co2Kg(wh: number): number {
  return (wh / 1000) * CO2_KG_PER_KWH
}

/** Rounds to about two or three digits, because the estimates are not more precise than that. */
export function fmtApprox(v: number): string {
  if (v >= 1e6) return `${Number((v / 1e6).toPrecision(2))} million`
  const digits = v >= 100 ? 3 : 2
  return Number(v.toPrecision(digits)).toLocaleString('en-US', { maximumFractionDigits: 3 })
}

export function fmtEnergy(wh: number | undefined | null): string {
  const v = wh ?? 0
  if (v >= 999.5e3) return `${fmtApprox(v / 1e6)} MWh`
  if (v >= 999.5) return `${fmtApprox(v / 1000)} kWh`
  return `${fmtApprox(v)} Wh`
}

export function fmtEnergyRange(e: EnergyEstimate): string {
  return `${fmtEnergy(e.energy_low_wh)} to ${fmtEnergy(e.energy_high_wh)}`
}

/** Everyday equivalents of an amount of energy. Comparisons that round to almost nothing are left out. */
export function equivalents(wh: number): Equivalent[] {
  return COMPARISONS.flatMap((c) => {
    const n = wh / c.whPerUnit
    if (n < 0.1) return []
    const value = fmtApprox(n)
    return [{ key: c.key, value, label: value === '1' ? c.one : c.many, detail: c.detail, source: c.source }]
  })
}

/** Energy over a window, as a share of what an average US home uses in the same number of days. */
export function homeShare(wh: number, days: number): number {
  return days > 0 ? wh / (HOME_DAY_WH * days) : 0
}
