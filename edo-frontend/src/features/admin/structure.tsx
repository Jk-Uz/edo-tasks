import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type FormEvent, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import { Button, Card, ErrorNote, Field, Modal, Pill, QueryState, inputClass } from '@/components/ui'

import { ActivePill, Check, NameFields, type Names, Tabs, cleanNames } from './common'
import { StructureImportCard } from './structure-import'

type RefItem = { id: number; label: string }
export type Org = { id: number; code: string; name: Names; label: string; shortLabel?: string; typeId: number; parentId: number | null; curatorUnitId: number | null; inStaff: boolean; active: boolean }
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
export type Position = { id: number; code: string; name: Names; label: string; category: string; rank: number; defaultRole: string | null; active: boolean }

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

export function useOrgData(lang: string) {
  const orgs = useQuery({ queryKey: ['admin', 'orgs', lang], queryFn: () => api.get<Org[]>('/organizations') })
  const positions = useQuery({ queryKey: ['admin', 'positions', lang], queryFn: () => api.get<Position[]>('/positions?all=true') })
  return { orgs, positions }
}

export function useUnits(orgId: number | undefined, lang: string) {
  return useQuery({
    queryKey: ['admin', 'units', orgId, lang],
    queryFn: async () => asTree(await api.get<Unit[]>(`/org-units?organizationId=${orgId}&all=true`)),
    enabled: !!orgId,
  })
}

export const indent = (depth: number) => '    '.repeat(depth)

export function StructurePage() {
  const { t } = useTranslation()
  const [tab, setTab] = useState<'units' | 'organizations' | 'positions'>('units')
  return (
    <Card title={t('admin.section.structure')}>
      <StructureImportCard />
      <Tabs value={tab} onChange={setTab} items={(['units', 'organizations', 'positions'] as const).map((k) => ({ key: k, label: t(`admin.st.${k}`) }))} />
      {tab === 'units' && <Units />}
      {tab === 'organizations' && <Organizations />}
      {tab === 'positions' && <Positions />}
    </Card>
  )
}

function useRefs(list: string, lang: string) {
  return useQuery({ queryKey: ['admin', 'references', list, lang, 'active'], queryFn: () => api.get<RefItem[]>(`/references/${list}/`) })
}

function Footer({ onCancel, pending }: { onCancel: () => void; pending: boolean }) {
  const { t } = useTranslation()
  return (
    <div className="flex justify-end gap-2">
      <Button onClick={onCancel}>{t('app.cancel')}</Button>
      <Button type="submit" variant="primary" disabled={pending}>
        {t('app.save')}
      </Button>
    </div>
  )
}

// ---------- units ----------

type UnitDraft = { id?: number; parentId: number | null; name: Names; typeId: number | ''; headPositionId: number | ''; staffCount: string; sortOrder: number; active: boolean }

function Units() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const { orgs, positions } = useOrgData(i18n.language)
  const types = useRefs('unit-types', i18n.language)
  const [orgId, setOrgId] = useState<number>()
  const org = orgId ?? orgs.data?.[0]?.id
  const units = useUnits(org, i18n.language)
  const [editing, setEditing] = useState<UnitDraft | null>(null)
  const [moving, setMoving] = useState<{ unit: Unit; parentId: number | null } | null>(null)

  const refresh = () => void qc.invalidateQueries({ queryKey: ['admin', 'units'] })
  const save = useMutation({
    mutationFn: (d: UnitDraft) => {
      const body = { name: cleanNames(d.name), typeId: d.typeId || undefined, headPositionId: d.headPositionId || 0, staffCount: d.staffCount === '' ? undefined : Number(d.staffCount), sortOrder: d.sortOrder, active: d.active }
      return d.id ? api.patch(`/org-units/${d.id}`, body) : api.post('/org-units', { ...body, organizationId: org, parentId: d.parentId ?? undefined })
    },
    onSuccess: () => {
      refresh()
      setEditing(null)
    },
  })
  const move = useMutation({
    mutationFn: (m: { unit: Unit; parentId: number | null }) => api.post(`/org-units/${m.unit.id}/move`, { parentId: m.parentId }),
    onSuccess: () => {
      refresh()
      setMoving(null)
    },
  })
  // A unit cannot go under itself or anything below it.
  const below = useMemo(() => {
    if (!moving || !units.data) return new Set<number>()
    const set = new Set<number>([moving.unit.id])
    for (const u of units.data) if (u.parentId !== null && set.has(u.parentId)) set.add(u.id)
    return set
  }, [moving, units.data])

  const blank = (parentId: number | null): UnitDraft => ({ parentId, name: {}, typeId: '', headPositionId: '', staffCount: '', sortOrder: 0, active: true })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (editing) save.mutate(editing)
  }

  return (
    <>
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <select className={inputClass + ' max-w-sm'} aria-label={t('admin.st.organization')} value={org ?? ''} onChange={(e) => setOrgId(Number(e.target.value))}>
          {orgs.data?.map((o) => (
            <option key={o.id} value={o.id}>
              {o.label}
            </option>
          ))}
        </select>
        <Button variant="primary" disabled={!org} onClick={() => setEditing(blank(null))}>
          {t('admin.add')}
        </Button>
      </div>
      <QueryState loading={orgs.isLoading || units.isLoading} error={orgs.error ?? units.error} empty={units.data?.length === 0 || orgs.data?.length === 0} />
      {!!units.data?.length && (
        <div className="overflow-x-auto">
          <table className="grid-table">
            <thead>
              <tr>
                <th>{t('admin.name')}</th>
                <th>{t('admin.st.staff')}</th>
                <th>{t('admin.st.actual')}</th>
                <th>{t('admin.state')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {units.data.map((u) => (
                <tr key={u.id}>
                  <td>
                    {indent(u.depth)}
                    {u.depth > 0 && <span className="text-muted">└ </span>}
                    {u.label}
                  </td>
                  <td>{u.staffCount}</td>
                  <td>
                    {u.actualCount}
                    {/* Above the planned number is a warning, not an error (BR-081). */}
                    {u.staffCount !== null && u.actualCount > u.staffCount && (
                      <span className="ml-2">
                        <Pill tone="warn">{t('admin.st.overStaff')}</Pill>
                      </span>
                    )}
                  </td>
                  <td>
                    <ActivePill active={u.active} />
                  </td>
                  <td>
                    <div className="flex flex-wrap gap-3">
                      <Button variant="link" onClick={() => setEditing(blank(u.id))}>
                        + {t('admin.add')}
                      </Button>
                      <Button variant="link" onClick={() => setEditing({ id: u.id, parentId: u.parentId, name: u.name, typeId: u.typeId, headPositionId: u.headPositionId ?? '', staffCount: u.staffCount === null ? '' : String(u.staffCount), sortOrder: u.sortOrder, active: u.active })}>
                        {t('admin.edit')}
                      </Button>
                      <Button variant="link" onClick={() => setMoving({ unit: u, parentId: u.parentId })}>
                        {t('admin.st.move')}
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {editing && (
        <Modal title={`${t('admin.st.units')} — ${editing.id ? t('admin.edit') : t('admin.add')}`} onClose={() => setEditing(null)}>
          <form onSubmit={submit} className="flex flex-col gap-3">
            {!editing.id && (
              <Field label={t('admin.st.parent')}>
                <input className={inputClass} readOnly value={units.data?.find((u) => u.id === editing.parentId)?.label ?? t('admin.st.top')} />
              </Field>
            )}
            <NameFields label={t('admin.name')} value={editing.name} onChange={(name) => setEditing({ ...editing, name })} />
            <div className="grid gap-2 md:grid-cols-2">
              <Field label={t('admin.st.type')}>
                <select className={inputClass} required value={editing.typeId} onChange={(e) => setEditing({ ...editing, typeId: Number(e.target.value) })}>
                  <option value="">{t('new.choose')}</option>
                  {types.data?.map((x) => (
                    <option key={x.id} value={x.id}>
                      {x.label}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label={t('admin.st.headPosition')}>
                <select className={inputClass} value={editing.headPositionId} onChange={(e) => setEditing({ ...editing, headPositionId: e.target.value ? Number(e.target.value) : '' })}>
                  <option value="">{t('admin.st.none')}</option>
                  {positions.data?.filter((p) => p.active).map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.label}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label={t('admin.st.staff')}>
                <input type="number" min={0} className={inputClass} value={editing.staffCount} onChange={(e) => setEditing({ ...editing, staffCount: e.target.value })} />
              </Field>
              <Field label={t('admin.order')}>
                <input type="number" className={inputClass} value={editing.sortOrder} onChange={(e) => setEditing({ ...editing, sortOrder: Number(e.target.value) })} />
              </Field>
            </div>
            {editing.id && <Check label={t('admin.active')} checked={editing.active} onChange={(active) => setEditing({ ...editing, active })} />}
            <ErrorNote error={save.error} />
            <Footer onCancel={() => setEditing(null)} pending={save.isPending} />
          </form>
        </Modal>
      )}

      {moving && (
        <Modal
          title={`${t('admin.st.move')} — ${moving.unit.label}`}
          onClose={() => setMoving(null)}
          footer={
            <>
              <Button onClick={() => setMoving(null)}>{t('app.cancel')}</Button>
              <Button variant="primary" disabled={move.isPending} onClick={() => move.mutate(moving)}>
                {t('app.confirm')}
              </Button>
            </>
          }
        >
          <Field label={t('admin.st.moveTo')}>
            <select className={inputClass} value={moving.parentId ?? ''} onChange={(e) => setMoving({ ...moving, parentId: e.target.value ? Number(e.target.value) : null })}>
              <option value="">{t('admin.st.top')}</option>
              {units.data?.filter((u) => u.active && !below.has(u.id)).map((u) => (
                <option key={u.id} value={u.id}>
                  {indent(u.depth)}
                  {u.label}
                </option>
              ))}
            </select>
          </Field>
          <ErrorNote error={move.error} />
        </Modal>
      )}
    </>
  )
}

// ---------- organisations ----------

type OrgDraft = { id?: number; code: string; name: Names; typeId: number | ''; parentId: number | null; curatorUnitId: number | ''; inStaff: boolean; active: boolean }

function Organizations() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const { orgs } = useOrgData(i18n.language)
  const types = useRefs('org-types', i18n.language)
  const root = orgs.data?.find((o) => o.parentId === null)
  const rootUnits = useUnits(root?.id, i18n.language)
  const [editing, setEditing] = useState<OrgDraft | null>(null)

  const save = useMutation({
    mutationFn: (d: OrgDraft) => {
      const body = { name: cleanNames(d.name), typeId: d.typeId || undefined, curatorUnitId: d.curatorUnitId || undefined, inStaff: d.inStaff, active: d.active }
      return d.id ? api.patch(`/organizations/${d.id}`, body) : api.post('/organizations', { ...body, code: d.code, parentId: d.parentId ?? undefined })
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['admin', 'orgs'] })
      setEditing(null)
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (editing) save.mutate(editing)
  }
  const isRoot = (d: OrgDraft) => (d.id ? d.id === root?.id : !root)

  return (
    <>
      <div className="mb-3">
        {/* The first organisation is the main one; every later one is subordinate to it. */}
        <Button variant="primary" onClick={() => setEditing({ code: '', name: {}, typeId: '', parentId: root?.id ?? null, curatorUnitId: '', inStaff: !root, active: true })}>
          {t('admin.add')}
        </Button>
      </div>
      <QueryState loading={orgs.isLoading} error={orgs.error} empty={orgs.data?.length === 0} />
      {!!orgs.data?.length && (
        <table className="grid-table">
          <thead>
            <tr>
              <th>{t('admin.code')}</th>
              <th>{t('admin.name')}</th>
              <th>{t('admin.st.curator')}</th>
              <th>{t('admin.state')}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {orgs.data.map((o) => (
              <tr key={o.id}>
                <td className="font-medium">{o.code}</td>
                <td>
                  {o.label}
                  {o.parentId === null && (
                    <span className="ml-2">
                      <Pill tone="info">{t('admin.st.main')}</Pill>
                    </span>
                  )}
                </td>
                <td>{rootUnits.data?.find((u) => u.id === o.curatorUnitId)?.label}</td>
                <td>
                  <ActivePill active={o.active} />
                </td>
                <td>
                  <Button variant="link" onClick={() => setEditing({ ...o, curatorUnitId: o.curatorUnitId ?? '' })}>
                    {t('admin.edit')}
                  </Button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {editing && (
        <Modal title={`${t('admin.st.organizations')} — ${editing.id ? editing.code : t('admin.add')}`} onClose={() => setEditing(null)}>
          <form onSubmit={submit} className="flex flex-col gap-3">
            <div className="grid gap-2 md:grid-cols-2">
              <Field label={t('admin.code')}>
                <input className={inputClass} value={editing.code} disabled={!!editing.id} required onChange={(e) => setEditing({ ...editing, code: e.target.value })} />
              </Field>
              <Field label={t('admin.st.type')}>
                <select className={inputClass} required value={editing.typeId} onChange={(e) => setEditing({ ...editing, typeId: Number(e.target.value) })}>
                  <option value="">{t('new.choose')}</option>
                  {types.data?.map((x) => (
                    <option key={x.id} value={x.id}>
                      {x.label}
                    </option>
                  ))}
                </select>
              </Field>
            </div>
            <NameFields label={t('admin.name')} value={editing.name} onChange={(name) => setEditing({ ...editing, name })} />
            {!isRoot(editing) && (
              <Field label={t('admin.st.curator')}>
                <select className={inputClass} required value={editing.curatorUnitId} onChange={(e) => setEditing({ ...editing, curatorUnitId: Number(e.target.value) })}>
                  <option value="">{t('new.choose')}</option>
                  {rootUnits.data?.filter((u) => u.active).map((u) => (
                    <option key={u.id} value={u.id}>
                      {indent(u.depth)}
                      {u.label}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            <Check label={t('admin.st.inStaff')} checked={editing.inStaff} onChange={(inStaff) => setEditing({ ...editing, inStaff })} />
            {editing.id && !isRoot(editing) && <Check label={t('admin.active')} checked={editing.active} onChange={(active) => setEditing({ ...editing, active })} />}
            <ErrorNote error={save.error} />
            <Footer onCancel={() => setEditing(null)} pending={save.isPending} />
          </form>
        </Modal>
      )}
    </>
  )
}

// ---------- positions ----------

type PositionDraft = { id?: number; code: string; name: Names; category: string; rank: number; defaultRole: string; active: boolean }

function Positions() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const { positions } = useOrgData(i18n.language)
  const [editing, setEditing] = useState<PositionDraft | null>(null)
  const refresh = () => void qc.invalidateQueries({ queryKey: ['admin', 'positions'] })
  const save = useMutation({
    mutationFn: (d: PositionDraft) => {
      const body = { name: cleanNames(d.name), category: d.category, rank: d.rank, defaultRole: d.defaultRole, active: d.active }
      return d.id ? api.patch(`/positions/${d.id}`, body) : api.post('/positions', { ...body, code: d.code })
    },
    onSuccess: () => {
      refresh()
      setEditing(null)
    },
  })
  const remove = useMutation({ mutationFn: (id: number) => api.del(`/positions/${id}`), onSuccess: refresh })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (editing) save.mutate(editing)
  }

  return (
    <>
      <div className="mb-3">
        <Button variant="primary" onClick={() => setEditing({ code: '', name: {}, category: 'SPECIALIST', rank: 5, defaultRole: 'EXECUTOR', active: true })}>
          {t('admin.add')}
        </Button>
      </div>
      <QueryState loading={positions.isLoading} error={positions.error} empty={positions.data?.length === 0} />
      <ErrorNote error={remove.error} />
      {!!positions.data?.length && (
        <table className="grid-table">
          <thead>
            <tr>
              <th>{t('admin.code')}</th>
              <th>{t('admin.name')}</th>
              <th>{t('admin.st.category')}</th>
              <th>{t('admin.st.defaultRole')}</th>
              <th>{t('admin.state')}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {positions.data.map((p) => (
              <tr key={p.id}>
                <td className="font-medium">{p.code}</td>
                <td>{p.label}</td>
                <td>{t(`admin.st.categories.${p.category}`)}</td>
                <td>{p.defaultRole ? t(`role.${p.defaultRole}`) : ''}</td>
                <td>
                  <ActivePill active={p.active} />
                </td>
                <td>
                  <div className="flex gap-3">
                    <Button variant="link" onClick={() => setEditing({ ...p, defaultRole: p.defaultRole ?? '' })}>
                      {t('admin.edit')}
                    </Button>
                    <Button variant="link" disabled={remove.isPending} onClick={() => window.confirm(t('admin.confirmDelete')) && remove.mutate(p.id)}>
                      {t('admin.delete')}
                    </Button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {editing && (
        <Modal title={`${t('admin.st.positions')} — ${editing.id ? editing.code : t('admin.add')}`} onClose={() => setEditing(null)}>
          <form onSubmit={submit} className="flex flex-col gap-3">
            <Field label={t('admin.code')}>
              <input className={inputClass} value={editing.code} disabled={!!editing.id} required onChange={(e) => setEditing({ ...editing, code: e.target.value })} />
            </Field>
            <NameFields label={t('admin.name')} value={editing.name} onChange={(name) => setEditing({ ...editing, name })} />
            <div className="grid gap-2 md:grid-cols-3">
              <Field label={t('admin.st.category')}>
                <select className={inputClass} value={editing.category} onChange={(e) => setEditing({ ...editing, category: e.target.value })}>
                  {['HEAD', 'SPECIALIST', 'ASSISTANT'].map((c) => (
                    <option key={c} value={c}>
                      {t(`admin.st.categories.${c}`)}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label={t('admin.st.rank')}>
                <input type="number" className={inputClass} value={editing.rank} onChange={(e) => setEditing({ ...editing, rank: Number(e.target.value) })} />
              </Field>
              <Field label={t('admin.st.defaultRole')}>
                <select className={inputClass} value={editing.defaultRole} onChange={(e) => setEditing({ ...editing, defaultRole: e.target.value })}>
                  <option value="">{t('admin.st.none')}</option>
                  {['GIVER', 'EXECUTOR', 'HEAD', 'ADMIN'].map((r) => (
                    <option key={r} value={r}>
                      {t(`role.${r}`)}
                    </option>
                  ))}
                </select>
              </Field>
            </div>
            {editing.id && <Check label={t('admin.active')} checked={editing.active} onChange={(active) => setEditing({ ...editing, active })} />}
            <ErrorNote error={save.error} />
            <Footer onCancel={() => setEditing(null)} pending={save.isPending} />
          </form>
        </Modal>
      )}
    </>
  )
}
