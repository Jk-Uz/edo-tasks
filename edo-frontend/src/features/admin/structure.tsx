import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'

import { api } from '@/api/client'
import type { UserRole } from '@/api/types'
import { Button, Card, Field, Modal, Pill, QueryState, inputClass } from '@/components/ui'

import { ActivePill, Check, FormModal, NameFields, type Names, cleanNames } from './common'

/** A unit of the one two-level tree: depth 0 is a block, depth 1 a bo'lim (spec §4.3).
 *  actualCount is the number of people whose primary workplace is the unit. */
export type Unit = {
  id: number
  organizationId: number
  parentId: number | null
  name: Names
  label: string
  typeId: number
  headPositionId: number | null
  staffCount: number | null
  actualCount: number
  sortOrder: number
  active: boolean
  depth: number
}

/** Orders a flat unit list as a tree: each unit followed by its sub-units. */
export function asTree(units: Unit[]): Unit[] {
  const children = new Map<number | null, Unit[]>()
  for (const u of units) children.set(u.parentId, [...(children.get(u.parentId) ?? []), u])
  const ids = new Set(units.map((u) => u.id))
  const out: Unit[] = []
  const walk = (parent: number | null) => {
    for (const u of (children.get(parent) ?? []).sort((a, b) => a.sortOrder - b.sortOrder || a.id - b.id)) {
      out.push(u)
      walk(u.id)
    }
  }
  walk(null)
  // A unit whose parent is hidden (inactive) still has to be listed.
  for (const u of units) if (u.parentId !== null && !ids.has(u.parentId) && !out.includes(u)) out.push(u)
  return out
}

/** The structure tree. Administrators pass `all` to see inactive units too. */
export function unitsQuery(lang: string, all = false) {
  return {
    queryKey: [...(all ? ['admin'] : []), 'units', all, lang],
    queryFn: async () => asTree(await api.get<Unit[]>(all ? '/org-units?all=true' : '/org-units')),
  }
}

export function useUnits(lang: string) {
  return useQuery(unitsQuery(lang, true))
}

export const indent = (depth: number) => '    '.repeat(depth)

/** Units as select options: blocks in bold, bo'lims indented under them. Both can be chosen. */
export function UnitOptions({ units, keep }: { units: Unit[] | undefined; keep?: number | null }) {
  return (
    <>
      {units
        ?.filter((u) => u.active || u.id === keep)
        .map((u) => (
          <option key={u.id} value={u.id} style={u.depth === 0 ? { fontWeight: 600 } : undefined}>
            {indent(u.depth)}
            {u.label}
          </option>
        ))}
    </>
  )
}

type UnitDraft = { id?: number; parentId: number | null; name: Names; sortOrder: number; active: boolean }

/** The structure: one tree of blocks and their bo'lims (spec §4.3). */
export function StructurePage() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const units = useUnits(i18n.language)
  const [editing, setEditing] = useState<UnitDraft | null>(null)
  const [moving, setMoving] = useState<{ unit: Unit; parentId: number | '' } | null>(null)
  const [members, setMembers] = useState<Unit | null>(null)

  const refresh = () => void qc.invalidateQueries({ queryKey: ['admin', 'units'] })
  const save = useMutation({
    mutationFn: (d: UnitDraft) => {
      const body = { name: cleanNames(d.name), sortOrder: d.sortOrder }
      return d.id ? api.patch(`/org-units/${d.id}`, { ...body, active: d.active }) : api.post('/org-units', { ...body, parentId: d.parentId })
    },
    onSuccess: () => {
      refresh()
      setEditing(null)
    },
  })
  const move = useMutation({
    mutationFn: (m: { unit: Unit; parentId: number | '' }) => api.post(`/org-units/${m.unit.id}/move`, { parentId: m.parentId }),
    onSuccess: () => {
      refresh()
      setMoving(null)
    },
  })

  const blank = (parentId: number | null): UnitDraft => ({ parentId, name: {}, sortOrder: 0, active: true })
  const blocks = units.data?.filter((u) => u.depth === 0) ?? []

  return (
    <Card
      title={t('admin.section.structure')}
      actions={
        <Button variant="primary" onClick={() => setEditing(blank(null))}>
          {t('admin.st.addBlock')}
        </Button>
      }
    >
      <QueryState loading={units.isLoading} error={units.error} empty={units.data?.length === 0} onRetry={() => void units.refetch()} />
      {!!units.data?.length && (
        <div className="ox">
          <table className="gt">
            <thead>
              <tr>
                <th>{t('admin.name')}</th>
                <th>{t('admin.order')}</th>
                <th>{t('admin.st.members')}</th>
                <th>{t('admin.state')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {units.data.map((u) => {
                const block = u.depth === 0
                return (
                  <tr key={u.id}>
                    <td className={clsx('whitespace-pre', block && 'font-semibold')}>
                      {indent(u.depth)}
                      <Button variant="link" onClick={() => setMembers(u)}>
                        {u.label}
                      </Button>
                    </td>
                    <td className="num">{u.sortOrder}</td>
                    <td className="num">{u.actualCount}</td>
                    <td>
                      <ActivePill active={u.active} />
                    </td>
                    <td>
                      <div className="row gap-3">
                        {block && u.active && (
                          <Button variant="link" onClick={() => setEditing(blank(u.id))}>
                            + {t('admin.st.addDept')}
                          </Button>
                        )}
                        <Button variant="link" onClick={() => setEditing({ id: u.id, parentId: u.parentId, name: u.name, sortOrder: u.sortOrder, active: u.active })}>
                          {t('admin.edit')}
                        </Button>
                        {/* Only a bo'lim moves, and only into another block: the tree stays two levels. */}
                        {!block && (
                          <Button variant="link" onClick={() => setMoving({ unit: u, parentId: '' })}>
                            {t('admin.st.move')}
                          </Button>
                        )}
                      </div>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}

      {editing && (
        <FormModal
          title={`${t(editing.parentId === null ? 'admin.st.block' : 'admin.st.dept')} — ${editing.id ? t('admin.edit') : t('admin.add')}`}
          onClose={() => setEditing(null)}
          onSubmit={() => save.mutate(editing)}
          pending={save.isPending}
          error={save.error}
        >
          {editing.parentId !== null && (
            <Field label={t('admin.st.block')}>
              <input className={inputClass} readOnly value={units.data?.find((u) => u.id === editing.parentId)?.label ?? ''} />
            </Field>
          )}
          <NameFields label={t('admin.name')} value={editing.name} onChange={(name) => setEditing({ ...editing, name })} />
          <Field label={t('admin.order')}>
            <input type="number" className={inputClass} value={editing.sortOrder} onChange={(e) => setEditing({ ...editing, sortOrder: Number(e.target.value) })} />
          </Field>
          {editing.id && <Check label={t('admin.active')} checked={editing.active} onChange={(active) => setEditing({ ...editing, active })} />}
        </FormModal>
      )}

      {moving && (
        <FormModal
          title={`${t('admin.st.move')} — ${moving.unit.label}`}
          onClose={() => setMoving(null)}
          onSubmit={() => move.mutate(moving)}
          pending={move.isPending}
          error={move.error}
          submitLabel={t('app.confirm')}
        >
          <Field label={t('admin.st.moveTo')}>
            <select className={inputClass} required value={moving.parentId} onChange={(e) => setMoving({ ...moving, parentId: e.target.value ? Number(e.target.value) : '' })}>
              <option value="">{t('new.choose')}</option>
              {blocks
                .filter((b) => b.active && b.id !== moving.unit.parentId)
                .map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.label}
                  </option>
                ))}
            </select>
          </Field>
        </FormModal>
      )}

      {members && <Members unit={members} onClose={() => setMembers(null)} />}
    </Card>
  )
}

type Member = { id: number; fullName: string; userRoles?: UserRole[]; phone?: string | null }

/** The people whose primary workplace is the unit itself. */
function Members({ unit, onClose }: { unit: Unit; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  const people = useQuery({
    queryKey: ['admin', 'unit-members', unit.id, i18n.language],
    queryFn: () => api.get<Member[]>(`/org-units/${unit.id}/employees?recursive=false`),
  })
  return (
    <Modal title={`${unit.label} — ${t('admin.st.members')}`} onClose={onClose} footer={<Button onClick={onClose}>{t('app.close')}</Button>}>
      <QueryState loading={people.isLoading} error={people.error} empty={people.data?.length === 0} onRetry={() => void people.refetch()} />
      {!!people.data?.length && (
        <div className="ox">
          <table className="gt">
            <tbody>
              {people.data.map((p) => (
                <tr key={p.id}>
                  <td>
                    <Link to={`/admin/employees/${p.id}`} className="t-acc font-medium">
                      {p.fullName}
                    </Link>
                  </td>
                  <td>
                    {p.userRoles?.map((r) => (
                      <Pill key={r} tone="neutral">
                        {t(`userRole.${r}`)}
                      </Pill>
                    ))}
                  </td>
                  <td className="num">{p.phone}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Modal>
  )
}
