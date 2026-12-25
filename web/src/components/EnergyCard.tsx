import { CO2_SOURCE, co2Kg, equivalents, fmtApprox, fmtEnergy, fmtEnergyRange } from '../energy'
import type { EnergyEstimate } from '../types'
import { Card, Icon } from './ui'

export default function EnergyCard({ energy, onOpenSettings }: { energy: EnergyEstimate; onOpenSettings: () => void }) {
  if (energy.energy_wh <= 0) return null
  return (
    <Card
      title="Energy equivalents"
      actions={
        <button className="btn btn-sm btn-ghost" onClick={onOpenSettings}>
          <Icon name="sliders" size={14} /> Energy factors
        </button>
      }
    >
      <p className="muted" style={{ margin: '0 0 12px' }}>
        About <b>{fmtEnergy(energy.energy_wh)}</b> of data center electricity, or roughly the same energy as any one of these:
      </p>
      <ul className="equiv-grid">
        {equivalents(energy.energy_wh).map((e) => (
          <li key={e.key}>
            <b>{e.value}</b>
            <a href={e.source} target="_blank" rel="noreferrer" title={e.detail}>
              {e.label}
            </a>
          </li>
        ))}
      </ul>
      <p className="muted small" style={{ margin: '12px 0 0' }}>
        The plausible range is {fmtEnergyRange(energy)}. Providers do not publish energy per token, so this is an order-of-magnitude estimate. At the{' '}
        <a href={CO2_SOURCE} target="_blank" rel="noreferrer">US grid average</a>, the central estimate is about {fmtApprox(co2Kg(energy.energy_wh))} kg of CO₂.
        Model training and your own devices are not included.
      </p>
    </Card>
  )
}
