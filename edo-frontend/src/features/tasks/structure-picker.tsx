import { useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import type { Employee } from '@/api/types'
import { Button, QueryState } from '@/components/ui'
import { type Org, type Unit, asTree } from '@/features/admin/structure'

/** Choosing executors through the structure (FR-004): organisations as tabs, the unit tree
 *  on the left, the chosen unit's people on the right. A tick adds a person to the task and
 *  an untick takes them off, so the picker always shows the list as it is. A unit can be
 *  taken whole, with everyone below it (BR-013). */
export function StructurePicker({ chosen, onAdd, onRemove }: { chosen: number[]; onAdd: (people: Employee[]) => void; onRemove: (ids: number[]) => void }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const orgs = useQuery({ queryKey: ['orgs', lang], queryFn: () => api.get<Org[]>('/organizations') })
  const [orgPick, setOrgPick] = useState<number>()
  // The main organisation first, then the subordinate ones.
  const orgList = [...(orgs.data ?? [])].filter((o) => o.active).sort((a, b) => Number(a.parentId !== null) - Number(b.parentId !== null))
  const orgId = orgPick ?? orgList[0]?.id
  const units = useQuery({
    queryKey: ['units', String(orgId), lang],
    queryFn: async () => asTree(await api.get<Unit[]>(`/org-units?organizationId=${orgId}`)),
    enabled: !!orgId,
  })
  const [unitPick, setUnitPick] = useState<number | null>(null)
  const tree = units.data ?? []
  const unitId = unitPick !== null && tree.some((u) => u.id === unitPick) ? unitPick : (tree[0]?.id ?? null)

  return (
    <div className="overflow-hidden rounded-card border border-line bg-white">
      {/* Organisations */}
      <div className="flex flex-wrap gap-1 border-b border-line bg-chip px-2 py-2" role="tablist" aria-label={t('tasks.f.org')}>
        {orgList.map((o) => (
          <button
            key={o.id}
            type="button"
            role="tab"
            aria-selected={o.id === orgId}
            title={o.label}
            className={clsx('rounded-full px-3 py-1 text-sm', o.id === orgId ? 'bg-primary text-white' : 'text-nav hover:bg-white')}
            onClick={() => {
              setOrgPick(o.id)
              setUnitPick(null)
            }}
          >
            {o.shortLabel || o.label}
          </button>
        ))}
      </div>
      <div className="grid grid-cols-1 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <UnitTree units={tree} loading={units.isLoading} selected={unitId} onSelect={setUnitPick} />
        <div className="border-t border-line md:border-t-0 md:border-l">
          {unitId !== null ? (
            <UnitPeople key={unitId} unit={tree.find((u) => u.id === unitId)!} hasBelow={tree.some((u) => u.parentId === unitId)} chosen={chosen} onAdd={onAdd} onRemove={onRemove} />
          ) : (
            <p className="p-4 text-sm text-muted">{t('app.empty')}</p>
          )}
        </div>
      </div>
    </div>
  )
}

/** The units of one organisation as a tree; each shows how many people it has, sub-units included. */
function UnitTree({ units, loading, selected, onSelect }: { units: Unit[]; loading: boolean; selected: number | null; onSelect: (id: number) => void }) {
  const { t } = useTranslation()
  // The top two levels start open; deeper ones open on demand.
  const [closed, setClosed] = useState<Set<number>>(() => new Set())
  const [opened, setOpened] = useState<Set<number>>(() => new Set())
  if (loading) return <QueryState loading error={null} />

  const children = new Map<number, Unit[]>()
  for (const u of units) if (u.parentId !== null) children.set(u.parentId, [...(children.get(u.parentId) ?? []), u])
  const total = new Map<number, number>()
  const count = (u: Unit): number => {
    const known = total.get(u.id)
    if (known !== undefined) return known
    const n = u.actualCount + (children.get(u.id) ?? []).reduce((s, c) => s + count(c), 0)
    total.set(u.id, n)
    return n
  }
  const isOpen = (u: Unit) => (u.depth < 1 ? !closed.has(u.id) : opened.has(u.id))
  const toggle = (u: Unit) => {
    const flip = (s: Set<number>) => {
      const next = new Set(s)
      if (next.has(u.id)) next.delete(u.id)
      else next.add(u.id)
      return next
    }
    if (u.depth < 1) setClosed(flip)
    else setOpened(flip)
  }
  // Shown: units whose every ancestor is open.
  const byId = new Map(units.map((u) => [u.id, u]))
  const visible = units.filter((u) => {
    for (let p = u.parentId; p !== null; p = byId.get(p)?.parentId ?? null) {
      const parent = byId.get(p)
      if (parent && !isOpen(parent)) return false
    }
    return true
  })

  return (
    <ul className="max-h-[26rem] overflow-y-auto py-1 text-sm" role="tree" aria-label={t('new.pick.units')}>
      {visible.map((u) => {
        const kids = children.has(u.id)
        const on = u.id === selected
        return (
          <li key={u.id} role="treeitem" aria-selected={on} aria-expanded={kids ? isOpen(u) : undefined}>
            <div className={clsx('flex items-center gap-1 pr-3', on ? 'bg-selected' : 'hover:bg-chip')} style={{ paddingLeft: `${0.5 + u.depth * 1.1}rem` }}>
              <button
                type="button"
                className={clsx('grid h-7 w-6 shrink-0 place-items-center text-muted', !kids && 'invisible')}
                aria-label={isOpen(u) ? t('new.pick.collapse') : t('new.pick.expand')}
                onClick={() => toggle(u)}
              >
                <svg width="10" height="10" viewBox="0 0 10 10" className={clsx('transition-transform', isOpen(u) && 'rotate-90')} aria-hidden>
                  <path d="M3 1.5 7 5 3 8.5" fill="none" stroke="currentColor" strokeWidth="1.5" />
                </svg>
              </button>
              <button type="button" className={clsx('min-w-0 flex-1 truncate py-1.5 text-left', on ? 'font-medium text-primary' : 'text-ink')} title={u.label} onClick={() => onSelect(u.id)}>
                {u.label}
              </button>
              <span className={clsx('shrink-0 rounded-full px-1.5 text-xs tabular-nums', on ? 'bg-primary text-white' : 'bg-th-grey text-muted')}>{count(u)}</span>
            </div>
          </li>
        )
      })}
    </ul>
  )
}

/** The chosen unit's people, each with a tick; optionally everyone in its sub-units too. */
function UnitPeople({
  unit,
  hasBelow,
  chosen,
  onAdd,
  onRemove,
}: {
  unit: Unit
  hasBelow: boolean
  chosen: number[]
  onAdd: (people: Employee[]) => void
  onRemove: (ids: number[]) => void
}) {
  const { t, i18n } = useTranslation()
  const [below, setBelow] = useState(false)
  const list = useQuery({
    queryKey: ['unit-people', unit.id, below, i18n.language],
    queryFn: () => api.get<Employee[]>(`/org-units/${unit.id}/employees?recursive=${below}`),
    staleTime: 60_000,
  })
  const people = list.data ?? []
  const fresh = people.filter((p) => !chosen.includes(p.id))
  const allIn = people.length > 0 && fresh.length === 0

  return (
    <div className="flex h-full flex-col">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b border-line px-3 py-2">
        {/* On a narrow screen the button moves below the unit's name. */}
        <div className="min-w-48 flex-1">
          <p className="truncate font-medium" title={unit.label}>
            {unit.label}
          </p>
          {hasBelow && (
            <label className="flex items-center gap-1.5 text-xs text-muted">
              <input type="checkbox" checked={below} onChange={(e) => setBelow(e.target.checked)} />
              {t('new.pick.withBelow')}
            </label>
          )}
        </div>
        {people.length > 0 &&
          (allIn ? (
            <Button onClick={() => onRemove(people.map((p) => p.id))}>{t('new.pick.removeAll', { count: people.length })}</Button>
          ) : (
            <Button variant="primary" onClick={() => onAdd(fresh)}>
              {t('new.pick.addAll', { count: fresh.length })}
            </Button>
          ))}
      </div>
      <QueryState loading={list.isLoading} error={list.error} />
      {list.data && people.length === 0 && <p className="p-4 text-sm text-muted">{below ? t('new.pick.nobodyBelow') : t('new.pick.nobody')}</p>}
      <ul className="max-h-[22rem] overflow-y-auto">
        {people.map((p) => {
          const on = chosen.includes(p.id)
          return (
            <li key={p.id}>
              <label className={clsx('flex cursor-pointer items-start gap-2.5 border-b border-line px-3 py-2 last:border-0', on ? 'bg-selected' : 'hover:bg-chip')}>
                <input type="checkbox" className="mt-1" checked={on} onChange={(e) => (e.target.checked ? onAdd([p]) : onRemove([p.id]))} />
                <span className="min-w-0 flex-1">
                  <span className="block text-sm">{p.fullName}</span>
                  <span className="block truncate text-xs text-muted">{[p.positionName, below && p.unitName !== unit.label ? p.unitName : null].filter(Boolean).join(' · ')}</span>
                </span>
              </label>
            </li>
          )
        })}
      </ul>
    </div>
  )
}
