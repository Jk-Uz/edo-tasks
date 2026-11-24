import { keepPreviousData, useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import { Card, Field, QueryState, inputClass } from '@/components/ui'

import { SharedFilterBar, qs, useSharedFilters } from './dashboard'

const GROUPS = ['unit', 'executor', 'organization', 'docType', 'taskType', 'form', 'status', 'month'] as const

type Counts = { total: number; done: number; doneLate: number; inProgress: number; overdue: number; percent: number }
type Svod = { groupNames: string[]; rows: (Counts & { keys: string[]; subtotal: boolean })[]; total: Counts; filters: string }

/** The svod for the Chairman (BR-062): grouped counts on screen, and the same as an A4-ready Excel file. */
export function SvodPage() {
  const { t, i18n } = useTranslation()
  const { params, shared, set } = useSharedFilters()
  const g1 = params.get('g1') ?? 'unit'
  const g2 = params.get('g2') ?? ''
  const status = params.get('status') ?? ''
  const query = qs(shared, status && `status=${status}`, `groupBy=${[g1, g2].filter(Boolean).join(',')}`)

  const svod = useQuery({
    queryKey: ['svod', query, i18n.language],
    queryFn: () => api.get<Svod>(`/reports/svod?${query}`),
    placeholderData: keepPreviousData,
  })

  const groupSelect = (key: string, value: string, allowNone: boolean, exclude: string) => (
    <select className={inputClass} value={value} onChange={(e) => set(key, e.target.value)}>
      {allowNone && <option value="">{t('svod.none')}</option>}
      {GROUPS.filter((g) => g !== exclude).map((g) => (
        <option key={g} value={g}>
          {t(`svod.group.${g}`)}
        </option>
      ))}
    </select>
  )
  const n = (v: number) => <td className="text-right tabular-nums">{v}</td>

  return (
    <div className="flex flex-col gap-4">
      <SharedFilterBar
        extra={
          <select className={inputClass + ' max-w-52'} aria-label={t('tasks.col.status')} value={status} onChange={(e) => set('status', e.target.value)}>
            <option value="">
              {t('tasks.col.status')}: {t('app.all')}
            </option>
            {(['IN_PROGRESS', 'OVERDUE', 'DONE'] as const).map((s) => (
              <option key={s} value={s}>
                {t(`status.${s}`)}
              </option>
            ))}
          </select>
        }
      />
      <Card
        title={t('svod.title')}
        actions={
          // A page navigation: the browser downloads the file with the session cookie.
          <a href={`/api/v1/reports/svod.xlsx?${qs(query, `lang=${i18n.language}`)}`} className="inline-flex h-8 items-center rounded-control bg-primary-dark px-3 text-sm text-white hover:bg-primary">
            {t('svod.download')}
          </a>
        }
      >
        <div className="mb-3 grid max-w-xl gap-3 md:grid-cols-2">
          <Field label={t('svod.group1')}>{groupSelect('g1', g1, false, g2)}</Field>
          <Field label={t('svod.group2')}>{groupSelect('g2', g2, true, g1)}</Field>
        </div>
        {svod.data && <p className="mb-3 text-sm text-muted">{t('svod.conditions', { text: svod.data.filters })}</p>}
        <QueryState loading={svod.isLoading} error={svod.error} onRetry={() => void svod.refetch()} />
        {svod.data && (
          <div className={clsx('overflow-x-auto', svod.isFetching && 'opacity-60')}>
            <table className="grid-table">
              <thead>
                <tr>
                  {svod.data.groupNames.map((g) => (
                    <th key={g}>{g}</th>
                  ))}
                  <th>{t('svod.total')}</th>
                  <th>{t('svod.done')}</th>
                  <th>{t('svod.late')}</th>
                  <th>{t('svod.inProgress')}</th>
                  <th>{t('svod.overdue')}</th>
                  <th>{t('svod.percent')}</th>
                </tr>
              </thead>
              <tbody>
                {svod.data.rows.map((r, i) => (
                  <tr key={i} className={clsx(r.subtotal && 'font-semibold [&>td]:!bg-th-grey')}>
                    {r.subtotal ? (
                      <td colSpan={svod.data.groupNames.length}>
                        {r.keys[0]} — {t('svod.subtotal')}
                      </td>
                    ) : (
                      r.keys.map((k, j) => <td key={j}>{k}</td>)
                    )}
                    {n(r.total)}
                    {n(r.done)}
                    {n(r.doneLate)}
                    {n(r.inProgress)}
                    {n(r.overdue)}
                    <td className="text-right tabular-nums">{r.percent.toFixed(1)}</td>
                  </tr>
                ))}
                <tr className="font-semibold [&>td]:!bg-total">
                  <td colSpan={svod.data.groupNames.length}>{t('svod.grand')}</td>
                  {n(svod.data.total.total)}
                  {n(svod.data.total.done)}
                  {n(svod.data.total.doneLate)}
                  {n(svod.data.total.inProgress)}
                  {n(svod.data.total.overdue)}
                  <td className="text-right tabular-nums">{svod.data.total.percent.toFixed(1)}</td>
                </tr>
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </div>
  )
}
