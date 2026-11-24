import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'

import { api, query } from '@/api/client'
import type { Notification } from '@/api/types'
import { Button, Card, Pager, QueryState, formatDateTime } from '@/components/ui'

const SIZE = 20

export function NotificationsPage() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [unread, setUnread] = useState(false)
  const [page, setPage] = useState(0)

  const list = useQuery({
    queryKey: ['notifications', 'list', unread, page, i18n.language],
    queryFn: () => api.page<Notification>('/notifications/' + query({ unread, page, size: SIZE })),
    placeholderData: keepPreviousData,
  })
  const refresh = () => void qc.invalidateQueries({ queryKey: ['notifications'] })
  const read = useMutation({ mutationFn: (id: number) => api.post(`/notifications/${id}/read`), onSuccess: refresh })
  const readAll = useMutation({ mutationFn: () => api.post('/notifications/read-all'), onSuccess: refresh })

  return (
    <Card
      title={t('ntf.title')}
      actions={
        <>
          <label className="flex items-center gap-1.5">
            <input
              type="checkbox"
              checked={unread}
              onChange={(e) => {
                setUnread(e.target.checked)
                setPage(0)
              }}
            />
            {t('ntf.unreadOnly')}
          </label>
          <Button onClick={() => readAll.mutate()} disabled={readAll.isPending}>
            {t('ntf.readAll')}
          </Button>
        </>
      }
    >
      <QueryState loading={list.isLoading} error={list.error} empty={list.data?.items.length === 0} onRetry={() => void list.refetch()} />
      <ul className="flex flex-col">
        {list.data?.items.map((n) => (
          <li key={n.id} className={clsx('flex flex-wrap items-center gap-3 border-b border-line px-2 py-2.5 last:border-0', !n.read && 'bg-chip')}>
            <span className={clsx('h-2 w-2 shrink-0 rounded-full', n.read ? 'bg-transparent' : 'bg-primary')} aria-hidden />
            <span className="w-32 shrink-0 text-xs text-muted">{formatDateTime(n.createdAt)}</span>
            <span className={clsx('min-w-56 flex-1', !n.read && 'font-medium')}>{n.text}</span>
            {n.taskId && (
              <Link to={`/tasks/${n.taskId}`} className="text-accent hover:underline" onClick={() => !n.read && read.mutate(n.id)}>
                {t('ntf.open')}
              </Link>
            )}
          </li>
        ))}
      </ul>
      {!!list.data?.items.length && <Pager page={page} size={SIZE} total={list.data.total} onPage={setPage} />}
    </Card>
  )
}
