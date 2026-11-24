import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import type { Employee } from '@/api/types'
import { inputClass } from '@/components/ui'
import { type Org, type Unit, asTree, indent } from '@/features/admin/structure'

import { EmployeePicker } from './employee-picker'

/** Executor and organisation/unit filters, kept in the address as executorId, org and unitId.
 *  Only for those who may read the structure (givers, heads, administrators). Choosing an
 *  organisation filters by its top unit at once; a narrower unit can be picked next. Used by
 *  the task list (FR-054) and the dashboard and svod (FR-041). */
export function StructureFilter({ params, set }: { params: URLSearchParams; set: (patch: Record<string, string>) => void }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const qc = useQueryClient()
  const orgId = params.get('org') ?? ''
  const executorId = params.get('executorId') ?? ''
  const orgs = useQuery({ queryKey: ['orgs', lang], queryFn: () => api.get<Org[]>('/organizations') })
  const unitsOf = (id: string) => ({ queryKey: ['units', id, lang], queryFn: async () => asTree(await api.get<Unit[]>(`/org-units?organizationId=${id}`)) })
  const units = useQuery({ ...unitsOf(orgId), enabled: !!orgId })
  const executor = useQuery({ queryKey: ['employee', executorId, lang], queryFn: () => api.get<Employee>(`/employees/${executorId}`), enabled: !!executorId })

  return (
    <div className="flex flex-wrap items-center gap-2">
      {executorId ? (
        <span className="inline-flex h-8 items-center gap-2 rounded-control border border-line bg-white px-2 text-sm">
          {t('tasks.f.executor')}: {executor.data?.fullName ?? '…'}
          <button type="button" className="text-muted hover:text-bad" aria-label={t('tasks.f.remove')} onClick={() => set({ executorId: '' })}>
            ✕
          </button>
        </span>
      ) : (
        <div className="w-64">
          <EmployeePicker onPick={(e) => set({ executorId: String(e.id) })} />
        </div>
      )}
      <select
        className={inputClass + ' max-w-64'}
        aria-label={t('tasks.f.org')}
        value={orgId}
        onChange={async (e) => {
          const id = e.target.value
          if (!id) return set({ org: '', unitId: '' })
          const roots = (await qc.fetchQuery(unitsOf(id))).filter((u) => u.depth === 0)
          set({ org: id, unitId: roots.length === 1 ? String(roots[0]!.id) : '' })
        }}
      >
        <option value="">
          {t('tasks.f.org')}: {t('app.all')}
        </option>
        {orgs.data?.map((o) => (
          <option key={o.id} value={o.id}>
            {o.label}
          </option>
        ))}
      </select>
      {orgId && units.data && (
        // The organisation's top unit stands for the whole organisation, so there is no "all" choice.
        <select className={inputClass + ' max-w-80'} aria-label={t('tasks.f.unit')} value={params.get('unitId') ?? ''} onChange={(e) => set({ unitId: e.target.value })}>
          {!params.get('unitId') && <option value="">{t('new.choose')}</option>}
          {units.data.map((u) => (
            <option key={u.id} value={u.id}>
              {indent(u.depth)}
              {u.label}
            </option>
          ))}
        </select>
      )}
    </div>
  )
}
