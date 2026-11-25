import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'

import { api } from '@/api/client'
import type { TaskForm } from '@/api/types'
import { Button, Card, ErrorNote, QueryState, formatDate, formatDateTime } from '@/components/ui'

import type { Draft } from './new-task'

/** A task giver's own drafts: unfinished tasks only they can see (BR-034). */
export function DraftsPage() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const drafts = useQuery({ queryKey: ['drafts'], queryFn: () => api.get<Draft[]>('/task-drafts') })
  const form = useQuery({ queryKey: ['task-form', i18n.language], queryFn: () => api.get<TaskForm>('/task-form') })
  const remove = useMutation({ mutationFn: (id: number) => api.del(`/task-drafts/${id}`), onSuccess: () => void qc.invalidateQueries({ queryKey: ['drafts'] }) })
  const docType = (id?: number) => form.data?.docTypes.find((d) => d.id === id)?.label

  return (
    <Card
      title={t('drafts.title')}
      actions={
        <Link to="/tasks?new=1" className="inline-flex h-8 items-center rounded-control bg-primary-dark px-3 text-sm text-white hover:bg-primary">
          {t('nav.newTask')}
        </Link>
      }
    >
      <p className="mb-3 text-sm text-muted">{t('drafts.notTask')}</p>
      <QueryState loading={drafts.isLoading} error={drafts.error} onRetry={() => void drafts.refetch()} />
      {drafts.data?.length === 0 && <p className="text-muted">{t('drafts.empty')}</p>}
      <ErrorNote error={remove.error} />
      {!!drafts.data?.length && (
        <div className="overflow-x-auto">
          <table className="grid-table">
            <thead>
              <tr>
                <th>{t('drafts.updated')}</th>
                <th>{t('tasks.col.summary')}</th>
                <th>{t('task.docType')}</th>
                <th>{t('tasks.col.executors')}</th>
                <th>{t('tasks.col.due')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {drafts.data.map((d) => {
                const p = d.payload
                const open = () => void navigate(`/tasks?draft=${d.id}`)
                return (
                  <tr key={d.id} className="clickable" tabIndex={0} onClick={open} onKeyDown={(e) => e.key === 'Enter' && open()}>
                    <td className="whitespace-nowrap">{formatDateTime(d.updatedAt)}</td>
                    <td className="min-w-64">
                      {p.text?.trim() ? <span className="line-clamp-2">{p.text}</span> : <span className="text-muted">{t('drafts.untitled')}</span>}
                      {!!p._files?.length && <span className="block text-xs text-muted">📎 {t('drafts.files', { count: p._files.length })}</span>}
                    </td>
                    <td>{docType(p.docTypeId)}</td>
                    <td>{p._executors?.map((e) => e.fullName).join(', ')}</td>
                    <td>{formatDate(p.dueDate)}</td>
                    <td onClick={(e) => e.stopPropagation()}>
                      <div className="flex gap-3">
                        <Button variant="link" onClick={open}>
                          {t('drafts.open')}
                        </Button>
                        <Button variant="link" disabled={remove.isPending} onClick={() => window.confirm(t('drafts.confirmDelete')) && remove.mutate(d.id)}>
                          {t('admin.delete')}
                        </Button>
                      </div>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  )
}
