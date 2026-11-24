import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api, query } from '@/api/client'
import { Card, Pager, QueryState, formatDateTime, inputClass } from '@/components/ui'

type Line = {
  id: number
  at: string
  actor: string | null
  action: string
  objectType: string | null
  objectId: string | null
  details: Record<string, unknown>
  ip: string | null
}

const SIZE = 50

/** The audit log (section 12.2), newest first. Read-only: the log can never be changed. */
export function AuditPage() {
  const { t } = useTranslation()
  const [action, setAction] = useState('')
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [page, setPage] = useState(0)

  const actions = useQuery({ queryKey: ['admin', 'audit', 'actions'], queryFn: () => api.get<string[]>('/audit-log/actions') })
  const list = useQuery({
    queryKey: ['admin', 'audit', action, from, to, page],
    queryFn: () => api.page<Line>('/audit-log' + query({ action, from, to, page, size: SIZE })),
    placeholderData: keepPreviousData,
  })
  const reset = <T,>(set: (v: T) => void) => (v: T) => {
    set(v)
    setPage(0)
  }

  return (
    <Card title={t('admin.section.audit')}>
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <select className={inputClass + ' max-w-64'} aria-label={t('admin.audit.action')} value={action} onChange={(e) => reset(setAction)(e.target.value)}>
          <option value="">{t('admin.audit.allActions')}</option>
          {actions.data?.map((a) => (
            <option key={a} value={a}>
              {a}
            </option>
          ))}
        </select>
        <input type="date" className={inputClass + ' max-w-40'} aria-label={t('dash.from')} value={from} onChange={(e) => reset(setFrom)(e.target.value)} />
        <span className="text-muted">—</span>
        <input type="date" className={inputClass + ' max-w-40'} aria-label={t('dash.to')} value={to} onChange={(e) => reset(setTo)(e.target.value)} />
      </div>
      <QueryState loading={list.isLoading} error={list.error} empty={list.data?.items.length === 0} onRetry={() => void list.refetch()} />
      {!!list.data?.items.length && (
        <>
          <div className="overflow-x-auto">
            <table className="grid-table">
              <thead>
                <tr>
                  <th>{t('admin.audit.at')}</th>
                  <th>{t('admin.audit.actor')}</th>
                  <th>{t('admin.audit.action')}</th>
                  <th>{t('admin.audit.object')}</th>
                  <th>{t('admin.audit.ip')}</th>
                  <th>{t('admin.audit.details')}</th>
                </tr>
              </thead>
              <tbody>
                {list.data.items.map((l) => (
                  <tr key={l.id}>
                    <td className="whitespace-nowrap">{formatDateTime(l.at)}</td>
                    <td>{l.actor ?? <span className="text-muted">{t('admin.audit.system')}</span>}</td>
                    <td className="font-medium whitespace-nowrap">{l.action}</td>
                    <td className="text-muted">{[l.objectType, l.objectId].filter(Boolean).join(' #')}</td>
                    <td className="text-muted">{l.ip}</td>
                    <td className="max-w-md font-mono text-xs break-all text-muted">{Object.keys(l.details ?? {}).length ? JSON.stringify(l.details) : ''}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <Pager page={page} size={SIZE} total={list.data.total} onPage={setPage} />
        </>
      )}
    </Card>
  )
}
