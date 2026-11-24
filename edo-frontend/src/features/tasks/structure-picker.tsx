import { useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import type { Employee } from '@/api/types'
import { Button, ErrorNote, inputClass } from '@/components/ui'
import { type Org, type Unit, asTree } from '@/features/admin/structure'

/** Choosing executors through the structure: organisation → unit → person (FR-004).
 *  A unit can be added whole — everyone active in it and below it (BR-013) — and the
 *  list stays editable before sending. People already chosen are marked, not offered again. */
export function StructurePicker({ chosen, onAdd }: { chosen: number[]; onAdd: (people: Employee[]) => void }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const qc = useQueryClient()
  const orgs = useQuery({ queryKey: ['orgs', lang], queryFn: () => api.get<Org[]>('/organizations') })
  const [orgPick, setOrgPick] = useState<number>()
  const orgId = orgPick ?? orgs.data?.find((o) => o.parentId === null)?.id
  const units = useQuery({
    queryKey: ['units', String(orgId), lang],
    queryFn: async () => asTree(await api.get<Unit[]>(`/org-units?organizationId=${orgId}`)),
    enabled: !!orgId,
  })
  const [open, setOpen] = useState<Set<number>>(new Set())
  const [busy, setBusy] = useState<number | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [note, setNote] = useState<string | null>(null)

  const people = (unitId: number, recursive: boolean) =>
    qc.fetchQuery({
      queryKey: ['unit-people', unitId, recursive, lang],
      queryFn: () => api.get<Employee[]>(`/org-units/${unitId}/employees?recursive=${recursive}`),
      staleTime: 60_000,
    })
  const addUnit = async (u: Unit) => {
    setBusy(u.id)
    setError(null)
    try {
      const list = await people(u.id, true)
      const fresh = list.filter((e) => !chosen.includes(e.id))
      onAdd(fresh)
      setNote(t('new.pick.added', { count: fresh.length, unit: u.label, already: list.length - fresh.length }))
    } catch (e) {
      setError(e)
    } finally {
      setBusy(null)
    }
  }
  const toggle = (id: number) =>
    setOpen((s) => {
      const next = new Set(s)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })

  // A unit's children are shown only while every ancestor is open.
  const visible = (units.data ?? []).filter((u) => {
    let p = u.parentId
    while (p !== null) {
      if (!open.has(p)) return false
      p = units.data!.find((x) => x.id === p)?.parentId ?? null
    }
    return true
  })
  const hasChildren = (id: number) => units.data?.some((u) => u.parentId === id)

  return (
    <div className="flex flex-col gap-2 rounded-control border border-line p-3">
      <select className={inputClass + ' max-w-md'} aria-label={t('tasks.f.org')} value={orgId ?? ''} onChange={(e) => { setOrgPick(Number(e.target.value)); setOpen(new Set()) }}>
        {orgs.data?.map((o) => (
          <option key={o.id} value={o.id}>
            {o.label}
          </option>
        ))}
      </select>
      <ul className="max-h-96 overflow-y-auto text-sm" aria-label={t('new.pick.units')}>
        {visible.map((u) => (
          <li key={u.id} className="border-b border-line last:border-0">
            <div className="flex items-center gap-2 py-1" style={{ paddingLeft: `${u.depth * 1.25}rem` }}>
              <button
                type="button"
                className={clsx('w-5 text-muted', !hasChildren(u.id) && !open.has(u.id) && 'opacity-60')}
                aria-expanded={open.has(u.id)}
                aria-label={open.has(u.id) ? t('new.pick.collapse') : t('new.pick.expand')}
                onClick={() => toggle(u.id)}
              >
                {open.has(u.id) ? '▾' : '▸'}
              </button>
              <span className="flex-1">{u.label}</span>
              <Button variant="link" disabled={busy === u.id} onClick={() => void addUnit(u)}>
                {t('new.pick.addUnit')}
              </Button>
            </div>
            {open.has(u.id) && <UnitPeople unitId={u.id} depth={u.depth} chosen={chosen} onAdd={(e) => onAdd([e])} />}
          </li>
        ))}
      </ul>
      {note && <p className="text-sm text-ok">{note}</p>}
      <ErrorNote error={error} />
    </div>
  )
}

/** The people working directly in one unit, each with its own Add. */
function UnitPeople({ unitId, depth, chosen, onAdd }: { unitId: number; depth: number; chosen: number[]; onAdd: (e: Employee) => void }) {
  const { t, i18n } = useTranslation()
  const list = useQuery({
    queryKey: ['unit-people', unitId, false, i18n.language],
    queryFn: () => api.get<Employee[]>(`/org-units/${unitId}/employees?recursive=false`),
    staleTime: 60_000,
  })
  if (list.isLoading) return <p className="py-1 text-muted" style={{ paddingLeft: `${depth * 1.25 + 1.75}rem` }}>{t('app.loading')}</p>
  if (!list.data?.length) return <p className="py-1 text-muted" style={{ paddingLeft: `${depth * 1.25 + 1.75}rem` }}>{t('new.pick.nobody')}</p>
  return (
    <ul>
      {list.data.map((e) => {
        const taken = chosen.includes(e.id)
        return (
          <li key={e.id} className="flex items-center gap-2 py-0.5" style={{ paddingLeft: `${depth * 1.25 + 1.75}rem` }}>
            <span className="flex-1">
              {e.fullName}
              {e.positionName && <span className="ml-2 text-xs text-muted">{e.positionName}</span>}
            </span>
            {taken ? (
              <span className="text-xs text-muted">✓ {t('new.pick.inList')}</span>
            ) : (
              <Button variant="link" onClick={() => onAdd(e)}>
                {t('new.pick.add')}
              </Button>
            )}
          </li>
        )
      })}
    </ul>
  )
}
