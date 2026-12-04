import clsx from 'clsx'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'

import tilePicture from '@/assets/urban/sc-img-total.png'

/** The figures of the card row (FR-037). `rest` is in progress without a near or today
 *  deadline, so the five cards after «Всего» add up to it. */
export type Summary = { total: number; done: number; doneLate: number; inProgress: number; overdue: number; percent: number; near: number; today: number }

/** What a card filters by, in the task list's own terms. */
export type TileFilter = { status?: string; deadlineGroup?: string }

type Tile = { key: string; label: string; value: number; filter: TileFilter; color: string; bar: string }

export function tilesOf(s: Summary, t: (k: string) => string): Tile[] {
  const rest = Math.max(0, s.inProgress - s.near - s.today)
  return [
    { key: 'total', label: t('dash.total'), value: s.total, filter: {}, color: '#1e5bd0', bar: '#1446d8' },
    { key: 'done', label: t('dash.done'), value: s.done, filter: { status: 'DONE' }, color: '#109c58', bar: '#43a35f' },
    { key: 'rest', label: t('dash.rest'), value: rest, filter: { status: 'IN_PROGRESS', deadlineGroup: 'REST' }, color: '#4b8bf5', bar: '#4f86ee' },
    { key: 'near', label: t('dash.near'), value: s.near, filter: { deadlineGroup: 'NEAR' }, color: '#d89f37', bar: '#d6a73f' },
    { key: 'today', label: t('dash.today'), value: s.today, filter: { deadlineGroup: 'TODAY' }, color: '#e07b1a', bar: '#dd7a1c' },
    { key: 'overdue', label: t('dash.overdue'), value: s.overdue, filter: { status: 'OVERDUE' }, color: '#de3541', bar: '#d63e46' },
  ]
}

const same = (a: TileFilter, b: TileFilter) => (a.status ?? '') === (b.status ?? '') && (a.deadlineGroup ?? '') === (b.deadlineGroup ?? '')

/** The row of cards: coloured name, large number, picture, and a bar with the card's share of
 *  «Всего». On the home page each card opens the list (`href`); on the list it sets the
 *  filter (`onPick`) and the chosen card stays marked (`active`). */
export function StatTiles({
  summary,
  href,
  onPick,
  active,
  small,
}: {
  summary: Summary
  href?: (f: TileFilter) => string
  onPick?: (f: TileFilter) => void
  active?: TileFilter
  small?: boolean
}) {
  const { t } = useTranslation()
  const tiles = tilesOf(summary, t)
  const share = (v: number) => (summary.total ? (v / summary.total) * 100 : 0)
  const tile = (x: Tile) => {
    const on = !!active && (!!x.filter.status || !!x.filter.deadlineGroup) && same(x.filter, active)
    const body = (
      <>
        <span className="sc2-head" title={x.label}>
          {x.label}
        </span>
        <span className="sc2-body">
          <span>
            <b className="sc2-val">{x.value}</b>
          </span>
          <img className="sc2-pic2" src={tilePicture} alt="" aria-hidden="true" />
        </span>
        <span className="sc2-prog">
          <span className="sc2-bar" aria-hidden="true">
            <i style={{ width: `${share(x.value)}%` }} />
          </span>
          <span className="sc2-pct">{Math.round(share(x.value))}%</span>
        </span>
      </>
    )
    const style = { ['--c' as string]: x.color, ['--b' as string]: x.bar }
    if (href)
      return (
        <Link key={x.key} className="sc2-card" style={style} to={href(x.filter)}>
          {body}
        </Link>
      )
    return (
      <a
        key={x.key}
        className={clsx('sc2-card', on && 'on')}
        style={style}
        href="#"
        aria-pressed={on}
        onClick={(e) => {
          e.preventDefault()
          onPick?.(on ? {} : x.filter)
        }}
      >
        {body}
      </a>
    )
  }
  return (
    <div className={clsx('sc2-row', small && 'sm')}>
      {tile(tiles[0]!)}
      <span className="sc2-eq" aria-hidden="true">
        =
      </span>
      {tiles.slice(1).map(tile)}
    </div>
  )
}

const DONUT_C = 130
const DONUT_R = 84

/** Ring chart of the cards (for people who see no overview table): a segment or a legend row,
 *  when pointed at, shows its own figure in the middle; a click opens its list. */
export function Donut({ summary, href }: { summary: Summary; href: (f: TileFilter) => string }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [hover, setHover] = useState<number | null>(null)
  const items = tilesOf(summary, t)
    .slice(1)
    .filter((x) => x.value > 0)
  const total = items.reduce((a, x) => a + x.value, 0)
  if (!total) return <p className="muted">{t('dash.noTasks')}</p>
  const gap = items.length > 1 ? 0.8 : 0
  const pt = (a: number) => {
    const r = ((a - 90) * Math.PI) / 180
    return [DONUT_C + DONUT_R * Math.cos(r), DONUT_C + DONUT_R * Math.sin(r)] as const
  }
  const pct = (v: number) => `${Math.round((v / total) * 100)}%`
  // Where each segment starts: the sum of the segments before it.
  const starts = items.map((_, i) => items.slice(0, i).reduce((a, y) => a + (y.value / total) * 360, 0))
  const segs = items.map((x, i) => {
    const sweep = (x.value / total) * 360
    const a0 = starts[i]!
    const [x1, y1] = pt(a0 + gap)
    const [x2, y2] = pt(a0 + sweep - gap)
    const [tx, ty] = pt(a0 + sweep / 2)
    const seg = { x, i, sweep, d: `M ${x1.toFixed(2)} ${y1.toFixed(2)} A ${DONUT_R} ${DONUT_R} 0 ${sweep - 2 * gap > 180 ? 1 : 0} 1 ${x2.toFixed(2)} ${y2.toFixed(2)}`, tx, ty }
    return seg
  })
  const cur = hover === null ? null : items[hover]
  const segProps = (i: number) => ({
    stroke: items[i]!.color,
    strokeWidth: hover === i ? 40 : 34,
    fill: 'none',
    className: 'dn-seg',
    style: { opacity: hover === null || hover === i ? 1 : 0.3, cursor: 'pointer' },
    onMouseEnter: () => setHover(i),
    onMouseLeave: () => setHover(null),
  })
  return (
    <>
      <div className="dn">
        <div className="dn-glow" aria-hidden="true" />
        <svg viewBox="22 22 216 216" role="img" aria-label={t('dash.total')}>
          <circle cx={DONUT_C} cy={DONUT_C} r={DONUT_R} fill="none" stroke="#e8ecf3" strokeWidth="34" opacity=".5" />
          {segs.map((s) =>
            items.length === 1 ? (
              <Link key={s.x.key} to={href(s.x.filter)}>
                <circle cx={DONUT_C} cy={DONUT_C} r={DONUT_R} {...segProps(s.i)} />
              </Link>
            ) : (
              <Link key={s.x.key} to={href(s.x.filter)}>
                <path d={s.d} {...segProps(s.i)} />
              </Link>
            ),
          )}
          {segs
            .filter((s) => s.x.value / total >= 0.05)
            .map((s) => (
              <text key={s.x.key} x={s.tx} y={s.ty + 4} textAnchor="middle" className="dn-pct">
                {pct(s.x.value)}
              </text>
            ))}
          <circle cx={DONUT_C} cy={DONUT_C} r="62" fill="#fff" className="dn-hole" />
          <text x={DONUT_C} y="122" textAnchor="middle" className="dn-l">
            {cur ? cur.label : t('dash.total')}
          </text>
          <text x={DONUT_C} y="152" textAnchor="middle" className="dn-v">
            {cur ? cur.value : total}
          </text>
          <text x={DONUT_C} y="172" textAnchor="middle" className="dn-p" style={cur ? { fill: cur.color } : undefined}>
            {cur ? pct(cur.value) : '100%'}
          </text>
        </svg>
      </div>
      <ul className="dn-leg">
        {items.map((x, i) => (
          <li key={x.key}>
            <button type="button" onClick={() => void navigate(href(x.filter))} onMouseEnter={() => setHover(i)} onMouseLeave={() => setHover(null)}>
              <i style={{ background: x.color }} />
              <span>{x.label}</span>
              <b>{x.value}</b>
              <em>{pct(x.value)}</em>
            </button>
          </li>
        ))}
      </ul>
    </>
  )
}
