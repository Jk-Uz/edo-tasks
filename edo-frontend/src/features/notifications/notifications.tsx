import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'

import { api, query } from '@/api/client'
import type { Notification } from '@/api/types'
import { Icon } from '@/components/icons'
import { Button, Card, PageHead, Pager, QueryState, formatDateTime } from '@/components/ui'

export function NotificationsPage() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [unread, setUnread] = useState(false)
  const [page, setPage] = useState(0)
  const [size, setSize] = useState(20)

  const list = useQuery({
    queryKey: ['notifications', 'list', unread, page, i18n.language, size],
    queryFn: () => api.page<Notification>('/notifications/' + query({ unread, page, size })),
    placeholderData: keepPreviousData,
  })
  const refresh = () => void qc.invalidateQueries({ queryKey: ['notifications'] })
  const read = useMutation({ mutationFn: (id: number) => api.post(`/notifications/${id}/read`), onSuccess: refresh })
  const readAll = useMutation({ mutationFn: () => api.post('/notifications/read-all'), onSuccess: refresh })

  return (
    <div className="stack">
      <PageHead
        title={t('ntf.title')}
        sub={t('ntf.subtitle')}
        img="list"
        actions={
          <>
            <label className={clsx('fchip', unread && 'on')}>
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
              <Icon name="status" />
              {t('ntf.readAll')}
            </Button>
          </>
        }
      />
      <Card>
        <QueryState loading={list.isLoading} error={list.error} empty={list.data?.items.length === 0} onRetry={() => void list.refetch()} />
        {!!list.data?.items.length && (
          <>
            <ul className="ntf">
              {list.data.items.map((n) => (
                <li key={n.id} className={clsx(!n.read && 'unread')}>
                  <span className="d" />
                  <span className="small muted w-32 flex-none">{formatDateTime(n.createdAt)}</span>
                  <span className="tx min-w-56 flex-1">{n.text}</span>
                  {n.taskId && (
                    <Link to={`/tasks/${n.taskId}`} onClick={() => !n.read && read.mutate(n.id)}>
                      {t('ntf.open')}
                    </Link>
                  )}
                </li>
              ))}
            </ul>
            <Pager
              page={page}
              size={size}
              total={list.data.total}
              onPage={setPage}
              onSize={(v) => {
                setSize(v)
                setPage(0)
              }}
            />
          </>
        )}
      </Card>
    </div>
  )
}
