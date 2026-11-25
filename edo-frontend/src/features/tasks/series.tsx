import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'

import { api, query } from '@/api/client'
import { Button, Card, ErrorNote, Field, Modal, Pill, QueryState, formatDate, textareaClass } from '@/components/ui'
import { DateInput } from '@/components/date-input'

type Series = {
  id: number
  status: 'ACTIVE' | 'STOPPED'
  recurrence: 'DAILY' | 'EVERY_N_DAYS' | 'WEEKLY' | 'MONTHLY'
  intervalDays: number | null
  weekday: number | null
  monthDay: number | null
  endDate: string | null
  summary: string
  giver: string
  executors: string
  instances: number
  lastTaskId: number | null
  lastNumber: string | null
  stoppedAt: string | null
}

/** The rule of a series in words: every 3 days, every week on Friday, every month on the 31st. */
function useRule() {
  const { t } = useTranslation()
  return (s: Series) => {
    switch (s.recurrence) {
      case 'EVERY_N_DAYS':
        return t('series.everyN', { count: s.intervalDays ?? 1 })
      case 'DAILY':
        return t('series.daily')
      case 'WEEKLY':
        return t('series.weekly', { day: t(`series.wd.${s.weekday}`) })
      default:
        return t('series.monthly', { day: s.monthDay })
    }
  }
}

type Dialog = { kind: 'end' | 'stop'; series: Series }

/** Recurring tasks (section 8.1): each series and its latest instance; the giver can set an
 *  end date or stop it. An instance's own work happens on its task card. */
export function SeriesPage() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const rule = useRule()
  const [status, setStatus] = useState<'ACTIVE' | 'STOPPED' | ''>('ACTIVE')
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const [endDate, setEndDate] = useState('')
  const [reason, setReason] = useState('')

  const list = useQuery({
    queryKey: ['series', status],
    queryFn: () => api.get<Series[]>('/series' + query({ status })),
    placeholderData: keepPreviousData,
  })
  const close = () => {
    setDialog(null)
    act.reset()
  }
  const act = useMutation({
    mutationFn: (d: Dialog & { clear?: boolean }) =>
      d.kind === 'stop'
        ? api.post(`/series/${d.series.id}/stop`, { reason })
        : api.patch(`/series/${d.series.id}`, { endDate: d.clear ? null : endDate || null }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['series'] })
      close()
    },
  })

  return (
    <Card title={t('series.title')}>
      <div className="mb-3 flex flex-wrap gap-1" role="tablist">
        {(['ACTIVE', 'STOPPED', ''] as const).map((s) => (
          <button
            key={s || 'all'}
            type="button"
            role="tab"
            aria-selected={status === s}
            className={`rounded-full px-4 py-1.5 text-sm font-medium ${status === s ? 'bg-primary text-white' : 'text-nav hover:bg-chip'}`}
            onClick={() => setStatus(s)}
          >
            {s ? t(`series.status.${s}`) : t('series.all')}
          </button>
        ))}
      </div>
      <QueryState loading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} />
      {list.data?.length === 0 && <p className="text-muted">{t('series.empty')}</p>}
      {!!list.data?.length && (
        <div className="overflow-x-auto">
          <table className="grid-table">
            <thead>
              <tr>
                <th>{t('series.summary')}</th>
                <th>{t('series.rule')}</th>
                <th>{t('series.executors')}</th>
                <th>{t('series.instances')}</th>
                <th>{t('series.last')}</th>
                <th>{t('series.end')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {list.data.map((s) => (
                <tr key={s.id}>
                  <td className="min-w-64">
                    <span className="line-clamp-2">{s.summary}</span>
                    <span className="text-xs text-muted">{s.giver}</span>
                  </td>
                  <td className="whitespace-nowrap">{rule(s)}</td>
                  <td>{s.executors}</td>
                  <td className="text-right tabular-nums">{s.instances}</td>
                  <td>
                    {s.lastTaskId && (
                      <Link to={`/tasks/${s.lastTaskId}`} className="font-medium text-accent hover:underline">
                        {s.lastNumber}
                      </Link>
                    )}
                  </td>
                  <td className="whitespace-nowrap">
                    {s.status === 'STOPPED' ? (
                      <Pill tone="neutral">{t('series.stoppedAt', { date: formatDate(s.stoppedAt) })}</Pill>
                    ) : s.endDate ? (
                      formatDate(s.endDate)
                    ) : (
                      <span className="text-muted">{t('series.noEnd')}</span>
                    )}
                  </td>
                  <td>
                    {s.status === 'ACTIVE' && (
                      <div className="flex flex-wrap gap-3">
                        <Button
                          variant="link"
                          onClick={() => {
                            setEndDate(s.endDate ?? '')
                            setDialog({ kind: 'end', series: s })
                          }}
                        >
                          {t('series.setEnd')}
                        </Button>
                        <Button
                          variant="link"
                          className="text-bad"
                          onClick={() => {
                            setReason('')
                            setDialog({ kind: 'stop', series: s })
                          }}
                        >
                          {t('series.stop')}
                        </Button>
                      </div>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {dialog && (
        <Modal
          wide
          title={`${dialog.kind === 'stop' ? t('series.stop') : t('series.setEnd')} — ${rule(dialog.series)}`}
          onClose={close}
          footer={
            <>
              <Button onClick={close}>{t('app.cancel')}</Button>
              {dialog.kind === 'end' && dialog.series.endDate && (
                <Button disabled={act.isPending} onClick={() => act.mutate({ ...dialog, clear: true })}>
                  {t('series.clearEnd')}
                </Button>
              )}
              <Button variant={dialog.kind === 'stop' ? 'danger' : 'primary'} disabled={act.isPending} onClick={() => act.mutate(dialog)}>
                {t('app.confirm')}
              </Button>
            </>
          }
        >
          <p className="line-clamp-3 text-sm text-nav">{dialog.series.summary}</p>
          {dialog.kind === 'end' ? (
            <>
              <p className="text-sm text-muted">{t('series.endNote')}</p>
              <Field label={t('series.end')}>
                <DateInput value={endDate} onChange={(value) => setEndDate(value)} />
              </Field>
            </>
          ) : (
            <>
              <p className="text-sm text-muted">{t('series.stopNote')}</p>
              <Field label={t('task.field.reason')}>
                <textarea className={textareaClass.replace('min-h-24', 'min-h-40')} value={reason} onChange={(e) => setReason(e.target.value)} autoFocus />
              </Field>
            </>
          )}
          <ErrorNote error={act.error} />
        </Modal>
      )}
    </Card>
  )
}
