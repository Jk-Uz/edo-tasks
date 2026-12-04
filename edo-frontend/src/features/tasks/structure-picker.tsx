import { useQuery, useQueryClient } from '@tanstack/react-query'
import { type CSSProperties, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import type { Employee } from '@/api/types'
import { Icon } from '@/components/icons'
import { ErrorNote, QueryState } from '@/components/ui'
import { type Org, type Unit, asTree } from '@/features/admin/structure'

const depthStyle = (d: number) => ({ '--d': d }) as CSSProperties
const initials = (name: string) =>
  name
    .split(/\s+/)
    .slice(0, 2)
    .map((w) => w[0] ?? '')
    .join('')
    .toUpperCase()

/** Choosing executors through the structure (FR-004): the organisation in a select, its units
 *  as a tree; an opened unit lists its own people, each added with «Добавить» and taken off
 *  again from the list. A unit can be taken whole, with everyone below it (BR-013). */
export function StructurePicker({ chosen, onAdd, onRemove }: { chosen: number[]; onAdd: (people: Employee[]) => void; onRemove: (ids: number[]) => void }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const qc = useQueryClient()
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
  // The top level starts open; deeper ones open on demand.
  const [closed, setClosed] = useState<Set<number>>(() => new Set())
  const [opened, setOpened] = useState<Set<number>>(() => new Set())
  const [note, setNote] = useState<{ text: string; added: number[] } | null>(null)
  const [addError, setAddError] = useState<unknown>(null)

  const tree = units.data ?? []
  const children = new Map<number, Unit[]>()
  for (const u of tree) if (u.parentId !== null) children.set(u.parentId, [...(children.get(u.parentId) ?? []), u])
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
  const byId = new Map(tree.map((u) => [u.id, u]))
  const visible = tree.filter((u) => {
    for (let p = u.parentId; p !== null; p = byId.get(p)?.parentId ?? null) {
      const parent = byId.get(p)
      if (parent && !isOpen(parent)) return false
    }
    return true
  })

  // The whole unit with its sub-units: everyone not yet in the list is added.
  const addUnit = async (u: Unit) => {
    setAddError(null)
    try {
      const people = await qc.fetchQuery({
        queryKey: ['unit-people', u.id, true, lang],
        queryFn: () => api.get<Employee[]>(`/org-units/${u.id}/employees?recursive=true`),
        staleTime: 60_000,
      })
      const fresh = people.filter((p) => !chosen.includes(p.id))
      onAdd(fresh)
      setNote({ text: t('new.pick.added', { unit: u.label, count: fresh.length, already: people.length - fresh.length }), added: fresh.map((p) => p.id) })
    } catch (e) {
      setAddError(e)
    }
  }

  return (
    <div className="spk">
      <select
        className="inp"
        aria-label={t('tasks.f.org')}
        title={t('tasks.f.org')}
        value={orgId ?? ''}
        onChange={(e) => {
          setOrgPick(Number(e.target.value))
          setClosed(new Set())
          setOpened(new Set())
          setNote(null)
        }}
      >
        {orgList.map((o, i) => (
          <option key={o.id} value={o.id}>
            {i + 1}. {o.label}
          </option>
        ))}
      </select>
      <QueryState loading={orgs.isLoading || units.isLoading} error={orgs.error ?? units.error} />
      {units.data && (
        <ul className="stree" aria-label={t('new.pick.units')}>
          {visible.map((u) => (
            <UnitRow
              key={u.id}
              unit={u}
              open={isOpen(u)}
              hasKids={children.has(u.id)}
              count={count(u)}
              chosen={chosen}
              onToggle={() => toggle(u)}
              onAddUnit={() => void addUnit(u)}
              onAdd={onAdd}
              onRemove={onRemove}
            />
          ))}
        </ul>
      )}
      {note && (
        <p className="spk-note" role="status">
          <Icon name="check" />
          <span>{note.text}</span>
          {note.added.length > 0 && (
            <button
              type="button"
              className="lnk sm ml-auto"
              onClick={() => {
                onRemove(note.added)
                setNote(null)
              }}
            >
              {t('new.pick.undo')}
            </button>
          )}
        </p>
      )}
      <ErrorNote error={addError} />
    </div>
  )
}

/** One unit of the tree; opened, it lists the unit's own people. */
function UnitRow({
  unit,
  open,
  hasKids,
  count,
  chosen,
  onToggle,
  onAddUnit,
  onAdd,
  onRemove,
}: {
  unit: Unit
  open: boolean
  hasKids: boolean
  count: number
  chosen: number[]
  onToggle: () => void
  onAddUnit: () => void
  onAdd: (people: Employee[]) => void
  onRemove: (ids: number[]) => void
}) {
  const { t, i18n } = useTranslation()
  const people = useQuery({
    queryKey: ['unit-people', unit.id, false, i18n.language],
    queryFn: () => api.get<Employee[]>(`/org-units/${unit.id}/employees?recursive=false`),
    enabled: open,
    staleTime: 60_000,
  })
  const toggles = hasKids || unit.actualCount > 0
  const d = unit.depth
  const inner = (
    <>
      <span className="st-ic">
        <Icon name="unit" />
      </span>
      <span className="st-n" title={unit.label}>
        {unit.label}
      </span>
      {count > 0 && <span className="st-cnt">{count}</span>}
    </>
  )

  return (
    <li>
      <div className="st-u" style={depthStyle(d)}>
        {toggles ? (
          <button type="button" className="st-tg" aria-expanded={open} onClick={onToggle}>
            <Icon name="down" className="st-chev" />
            {inner}
          </button>
        ) : (
          <span className="st-tg st-leaf">
            <span className="st-sp" />
            {inner}
          </span>
        )}
        {count > 0 && (
          <button type="button" className="st-all" aria-label={`${t('new.pick.addUnit')}: ${unit.label}`} onClick={onAddUnit}>
            {t('new.pick.addUnit')}
          </button>
        )}
      </div>
      {open && people.isLoading && (
        <p className="st-empty" style={depthStyle(d + 1)}>
          {t('app.loading')}
        </p>
      )}
      {open && people.error && (
        <div style={{ paddingLeft: `${(d + 1) * 22}px` }}>
          <ErrorNote error={people.error} />
        </div>
      )}
      {open &&
        people.data?.map((p) => {
          const on = chosen.includes(p.id)
          return (
            <div key={p.id} className="st-p" style={depthStyle(d + 1)}>
              <span className="st-av" aria-hidden="true">
                {initials(p.fullName)}
              </span>
              <span className="st-pn">
                <span>{p.fullName}</span>
                {p.positionName && <small>{p.positionName}</small>}
              </span>
              {on ? (
                <>
                  <span className="st-ok">
                    <Icon name="check" />
                    <span>{t('new.pick.inList')}</span>
                  </span>
                  <button type="button" className="ibtn del" aria-label={`${t('new.remove')}: ${p.fullName}`} title={t('new.remove')} onClick={() => onRemove([p.id])}>
                    <Icon name="close" />
                  </button>
                </>
              ) : (
                <button type="button" className="st-add" aria-label={`${t('new.pick.addOne')}: ${p.fullName}`} onClick={() => onAdd([p])}>
                  <span>{t('new.pick.addOne')}</span>
                  <Icon name="plus" />
                </button>
              )}
            </div>
          )
        })}
      {open && people.data?.length === 0 && !hasKids && (
        <p className="st-empty" style={depthStyle(d + 1)}>
          {t('new.pick.nobody')}
        </p>
      )}
    </li>
  )
}
