import { useQuery } from '@tanstack/react-query'
import { type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router'

import { api } from '@/api/client'
import type { TaskForm } from '@/api/types'
import { DateRange } from '@/components/date-input'
import { Icon } from '@/components/icons'
import { FilterSelect } from '@/components/ui'
import { hasRole, useMe } from '@/features/auth/auth'
import { StructureFilter } from '@/features/tasks/structure-filter'

// The filters every figure on the page shares; they live in the address.
// executorId and unitId narrow every figure (FR-041); org only remembers which organisation's
// units the unit list shows.
export const FILTER_KEYS = ['sentFrom', 'sentTo', 'docType', 'taskType', 'form', 'executorId', 'org', 'unitId'] as const

/** The shared filters as a query string fragment (without the leading "?"). */
export function useSharedFilters() {
  const [params, setParams] = useSearchParams()
  const shared = new URLSearchParams()
  for (const k of FILTER_KEYS) {
    const v = params.get(k)
    if (v) shared.set(k, v)
  }
  const setMany = (patch: Record<string, string>) => {
    const next = new URLSearchParams(params)
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v)
      else next.delete(k)
    }
    setParams(next, { replace: true })
  }
  const set = (k: string, v: string) => setMany({ [k]: v })
  const reset = () => setParams(new URLSearchParams(), { replace: true })
  return { params, shared: shared.toString(), set, setMany, reset }
}

/** Joins query fragments, leaving out empty ones. */
export const qs = (...parts: string[]) => parts.filter(Boolean).join('&')

const ymd = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`

/** This year, quarter, month or day, as a sent-date range. */
function periodRange(k: 'year' | 'quarter' | 'month' | 'day'): [string, string] {
  const today = new Date()
  const y = today.getFullYear()
  const m = today.getMonth()
  if (k === 'year') return [ymd(new Date(y, 0, 1)), ymd(new Date(y, 11, 31))]
  if (k === 'quarter') {
    const q = Math.floor(m / 3) * 3
    return [ymd(new Date(y, q, 1)), ymd(new Date(y, q + 3, 0))]
  }
  if (k === 'month') return [ymd(new Date(y, m, 1)), ymd(new Date(y, m + 1, 0))]
  return [ymd(today), ymd(today)]
}

/** «Год / Квартал / Месяц / День»: one click sets the period, a second click clears it. */
function PeriodTabs({ from, to, onChange }: { from: string; to: string; onChange: (from: string, to: string) => void }) {
  const { t } = useTranslation()
  return (
    <div className="seg per" role="group" aria-label={t('dash.period')}>
      {(['year', 'quarter', 'month', 'day'] as const).map((k) => {
        const [a, b] = periodRange(k)
        const on = from === a && to === b
        return (
          <button key={k} type="button" aria-pressed={on} onClick={() => (on ? onChange('', '') : onChange(a, b))}>
            {t(`dash.periods.${k}`)}
          </button>
        )
      })}
    </div>
  )
}

/** Period and classification, in one bar above everything they affect. `structure` false
 *  leaves out the organisation and unit (the home page shows the executor beside its table). */
export function SharedFilterBar({ extra, structure = true }: { extra?: ReactNode; structure?: boolean }) {
  const { t, i18n } = useTranslation()
  const { params, set, setMany, reset } = useSharedFilters()
  const me = useMe()
  const form = useQuery({ queryKey: ['task-form', i18n.language], queryFn: () => api.get<TaskForm>('/task-form') })
  const select = (key: string, label: string, icon: 'file' | 'type' | 'form', items?: { id: number; label: string }[]) => (
    <FilterSelect label={label} icon={icon} value={params.get(key) ?? ''} onChange={(v) => set(key, v)} options={items?.map((i) => ({ value: i.id, label: i.label }))} />
  )
  const from = params.get('sentFrom') ?? ''
  const to = params.get('sentTo') ?? ''
  const setPeriod = (a: string, b: string) => setMany({ sentFrom: a, sentTo: b })
  const any = [...params.keys()].some((k) => (FILTER_KEYS as readonly string[]).includes(k) || k === 'status')
  return (
    <div className="fbar" role="search">
      <div className="frow">
        <PeriodTabs from={from} to={to} onChange={setPeriod} />
        <DateRange label={t('dash.period')} from={from} to={to} onChange={setPeriod} />
        <span className="fsep" aria-hidden="true" />
        {select('docType', t('task.docType'), 'file', form.data?.docTypes)}
        {select('taskType', t('task.taskType'), 'type', form.data?.taskTypes)}
        {select('form', t('task.form'), 'form', form.data?.taskForms)}
        {extra}
        {structure && hasRole(me.data, 'GIVER', 'HEAD') && <StructureFilter params={params} set={setMany} />}
        {any && (
          <button type="button" className="freset fr-ic" data-tip aria-label={t('dash.reset')} title={t('dash.reset')} onClick={reset}>
            <Icon name="reset" />
          </button>
        )}
      </div>
    </div>
  )
}
