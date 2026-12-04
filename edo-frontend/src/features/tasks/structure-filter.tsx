import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import type { Employee } from '@/api/types'
import { Icon } from '@/components/icons'
import { FilterSelect } from '@/components/ui'
import { type Org, type Unit, asTree, indent } from '@/features/admin/structure'

import { EmployeePicker } from './employee-picker'

type Set = (patch: Record<string, string>) => void

/** The executor filter (executorId in the address): a search field, or once chosen, the
 *  person's name in blue with «×». */
export function ExecutorFilter({ params, set }: { params: URLSearchParams; set: Set }) {
  const { t, i18n } = useTranslation()
  const executorId = params.get('executorId') ?? ''
  const executor = useQuery({ queryKey: ['employee', executorId, i18n.language], queryFn: () => api.get<Employee>(`/employees/${executorId}`), enabled: !!executorId })
  if (executorId)
    return (
      <span className="dd on chip">
        <Icon name="user" className="dd-i" />
        <span className="dd-v">{executor.data?.fullName ?? '…'}</span>
        <button type="button" className="dd-x" aria-label={`${t('app.clear')}: ${t('tasks.f.executor')}`} title={`${t('app.clear')}: ${t('tasks.f.executor')}`} onClick={() => set({ executorId: '' })}>
          ×
        </button>
      </span>
    )
  return (
    <span className="srch pk">
      <Icon name="user" />
      <EmployeePicker placeholder={t('tasks.f.executorHint')} onPick={(e) => set({ executorId: String(e.id) })} />
    </span>
  )
}

/** Executor and organisation/unit filters, kept in the address as executorId, org and unitId.
 *  Only for those who may read the structure (givers, heads, administrators). Choosing an
 *  organisation filters by its top unit at once; a narrower unit can be picked next. Used by
 *  the task list (FR-054) and the reports (FR-041). `executor` false leaves the executor out
 *  (the home page shows it beside its table). */
export function StructureFilter({ params, set, executor = true }: { params: URLSearchParams; set: Set; executor?: boolean }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const qc = useQueryClient()
  const orgId = params.get('org') ?? ''
  const orgs = useQuery({ queryKey: ['orgs', lang], queryFn: () => api.get<Org[]>('/organizations') })
  const unitsOf = (id: string) => ({ queryKey: ['units', id, lang], queryFn: async () => asTree(await api.get<Unit[]>(`/org-units?organizationId=${id}`)) })
  const units = useQuery({ ...unitsOf(orgId), enabled: !!orgId })

  return (
    <span className="fgrp">
      {executor && <ExecutorFilter params={params} set={set} />}
      <FilterSelect
        label={t('tasks.f.org')}
        icon="bank"
        value={orgId}
        onChange={async (id) => {
          if (!id) return set({ org: '', unitId: '' })
          const roots = (await qc.fetchQuery(unitsOf(id))).filter((u) => u.depth === 0)
          set({ org: id, unitId: roots.length === 1 ? String(roots[0]!.id) : '' })
        }}
        options={orgs.data?.map((o) => ({ value: o.id, label: o.shortLabel || o.label }))}
      />
      {orgId && units.data && (
        // The organisation's top unit stands for the whole organisation, so there is no "all" choice.
        <span className="dd on">
          <Icon name="unit" className="dd-i" />
          <select aria-label={t('tasks.f.unit')} title={t('tasks.f.unit')} className="max-w-[300px]" value={params.get('unitId') ?? ''} onChange={(e) => set({ unitId: e.target.value })}>
            {!params.get('unitId') && <option value="">{t('new.choose')}</option>}
            {units.data.map((u) => (
              <option key={u.id} value={u.id}>
                {indent(u.depth)}
                {u.label}
              </option>
            ))}
          </select>
          <Icon name="down" className="dd-c" />
        </span>
      )}
    </span>
  )
}
