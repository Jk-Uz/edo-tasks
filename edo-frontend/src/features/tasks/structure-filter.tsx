import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import type { Employee } from '@/api/types'
import { Icon } from '@/components/icons'
import { FilterSelect } from '@/components/ui'
import { indent, unitsQuery } from '@/features/admin/structure'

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

/** Executor and unit filters, kept in the address as executorId and unitId. Only for those who
 *  may read the structure (givers, heads, administrators). The unit is a block or a bo'lim of
 *  the one tree; a block takes in its bo'lims. Used by the task list (FR-054) and the reports
 *  (FR-041). `executor` false leaves the executor out (the home page shows it beside its table). */
export function StructureFilter({ params, set, executor = true }: { params: URLSearchParams; set: Set; executor?: boolean }) {
  const { t, i18n } = useTranslation()
  const units = useQuery(unitsQuery(i18n.language))

  return (
    <span className="fgrp">
      {executor && <ExecutorFilter params={params} set={set} />}
      <FilterSelect
        label={t('tasks.f.unit')}
        icon="unit"
        className="max-w-[300px]"
        value={params.get('unitId') ?? ''}
        onChange={(id) => set({ unitId: id })}
        options={units.data?.map((u) => ({ value: u.id, label: indent(u.depth) + u.label }))}
      />
    </span>
  )
}
