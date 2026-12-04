import clsx from 'clsx'
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'

import { api, query } from '@/api/client'
import { Button, Card, ErrorNote, Field, Modal, PageHead, Pill, QueryState, formatDate, textareaClass } from '@/components/ui'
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
    <div className="stack">
      <PageHead title={t('series.title')} sub={t('series.sub')} img="list" />
      <Card>
        <div className="tabs" role="tablist">
          {(['ACTIVE', 'STOPPED', ''] as const).map((s) => (
            <button key={s || 'all'} type="button" role="tab" aria-selected={status === s} className={clsx(status === s && 'on')} onClick={() => setStatus(s)}>
              {s ? t(`series.status.${s}`) : t('series.all')}
            </button>
          ))}
        </div>
        <QueryState loading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} />
        {list.data?.length === 0 && <p className="muted">{t('series.empty')}</p>}
        {!!list.data?.length && (
          <div className="ox">
            <table className="gt">
              <thead>
                <tr>
                  <th className="g">{t('series.summary')}</th>
                  <th className="g">{t('series.rule')}</th>
                  <th className="b">{t('series.executors')}</th>
                  <th className="b">{t('series.instances')}</th>
                  <th className="b">{t('series.last')}</th>
                  <th className="b">{t('series.end')}</th>
                  <th className="b" />
                </tr>
              </thead>
              <tbody>
                {list.data.map((s) => (
                  <tr key={s.id}>
                    <td style={{ minWidth: 256 }}>
                      <span className="clamp2">{s.summary}</span>
                      <span className="small muted">{s.giver}</span>
                    </td>
                    <td style={{ whiteSpace: 'nowrap' }}>{rule(s)}</td>
                    <td>{s.executors}</td>
                    <td className="num">{s.instances}</td>
                    <td>
                      {s.lastTaskId && (
                        <Link to={`/tasks/${s.lastTaskId}`} style={{ fontWeight: 500 }}>
                          {s.lastNumber}
                        </Link>
                      )}
                    </td>
                    <td style={{ whiteSpace: 'nowrap' }}>
                      {s.status === 'STOPPED' ? (
                        <Pill tone="neutral">{t('series.stoppedAt', { date: formatDate(s.stoppedAt) })}</Pill>
                      ) : s.endDate ? (
                        formatDate(s.endDate)
                      ) : (
                        <span className="muted">{t('series.noEnd')}</span>
                      )}
                    </td>
                    <td>
                      {s.status === 'ACTIVE' && (
                        <div className="row" style={{ gap: 12 }}>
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
                            className="bad"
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
      </Card>

      {dialog && (
        <Modal
          wide={dialog.kind === 'stop'}
          title={`${dialog.kind === 'stop' ? t('series.stopTitle') : t('series.setEnd')} — ${rule(dialog.series)}`}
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
          <p className="sm clamp2" style={{ color: 'var(--nav)' }}>
            {dialog.series.summary}
          </p>
          {dialog.kind === 'end' ? (
            <>
              <p className="sm muted">{t('series.endNote')}</p>
              <Field label={t('series.end')}>
                <DateInput value={endDate} aria-label={t('series.end')} onChange={(value) => setEndDate(value)} />
              </Field>
            </>
          ) : (
            <>
              <p className="sm muted">{t('series.stopNote')}</p>
              <Field label={t('task.field.reason')}>
                <textarea className={textareaClass} value={reason} onChange={(e) => setReason(e.target.value)} autoFocus />
              </Field>
            </>
          )}
          <ErrorNote error={act.error} />
        </Modal>
      )}
    </div>
  )
}
