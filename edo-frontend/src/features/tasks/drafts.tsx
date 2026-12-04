import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'

import { api } from '@/api/client'
import type { TaskForm } from '@/api/types'
import { Icon } from '@/components/icons'
import { Crumbs, ErrorNote, PageHead, Pill, QueryState, formatDate, formatDateTime } from '@/components/ui'

import { ConfirmDeleteDraft, type Draft } from './new-task'

/** A task giver's own drafts: unfinished tasks only they can see (BR-034). */
export function DraftsPage() {
  const { t } = useTranslation()
  return (
    <div className="stack">
      <Crumbs to="/tasks" label={t('nav.tasks')} current={t('drafts.title')} />
      <PageHead
        title={t('drafts.title')}
        sub={t('drafts.notTask')}
        img="list"
        actions={
          <Link to="/tasks?new=1" className="btn primary">
            <Icon name="plus" />
            {t('nav.newTask')}
          </Link>
        }
      />
      <DraftsTable />
    </div>
  )
}

/** The drafts as the prototype's table (draftsTable): a row opens the draft in the form;
 *  the pencil does the same, the bin deletes it after a confirmation. */
export function DraftsTable() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const drafts = useQuery({ queryKey: ['drafts'], queryFn: () => api.get<Draft[]>('/task-drafts') })
  const form = useQuery({ queryKey: ['task-form', i18n.language], queryFn: () => api.get<TaskForm>('/task-form') })
  const [ask, setAsk] = useState<number | null>(null)
  const remove = useMutation({
    mutationFn: (id: number) => api.del(`/task-drafts/${id}`),
    onSuccess: () => {
      setAsk(null)
      void qc.invalidateQueries({ queryKey: ['drafts'] })
    },
    onError: () => setAsk(null),
  })
  const label = (list: { id: number; label: string }[] | undefined, id?: number) => list?.find((x) => x.id === id)?.label

  if (!drafts.data) return <QueryState loading={drafts.isLoading} error={drafts.error} onRetry={() => void drafts.refetch()} />

  return (
    <section className="card tcard tfg">
      <ErrorNote error={remove.error} />
      <div className="ox">
        <table className="gt">
          <thead>
            <tr>
              <th className="c-no">№</th>
              <th className="g c-num">{t('tasks.col.number')}</th>
              <th className="g c-txt">{t('tasks.col.summary')}</th>
              <th className="g c-form">{t('tasks.col.form')}</th>
              <th className="g c-cls">{t('tasks.col.type')}</th>
              <th className="b c-ex">{t('tasks.col.executors')}</th>
              <th className="b c-due">{t('tasks.col.due')}</th>
              <th className="b c-due">{t('drafts.updated')}</th>
              <th className="b c-org">{t('drafts.actions')}</th>
            </tr>
          </thead>
          <tbody>
            {drafts.data.length === 0 && (
              <tr>
                <td colSpan={9} className="c muted" style={{ padding: 28 }}>
                  {t('drafts.emptyHint')}
                </td>
              </tr>
            )}
            {drafts.data.map((d, i) => {
              const p = d.payload
              const open = () => void navigate(`/tasks?draft=${d.id}`)
              const cls = [label(form.data?.docTypes, p.docTypeId), label(form.data?.taskTypes, p.taskTypeId)].filter(Boolean).join(' · ')
              const executors = p._executors?.map((e) => e.fullName).join(', ')
              return (
                <tr key={d.id} className="click" tabIndex={0} onClick={open} onKeyDown={(e) => e.key === 'Enter' && e.target === e.currentTarget && open()}>
                  <td className="num muted c">{i + 1}</td>
                  <td className="c" style={{ whiteSpace: 'nowrap' }}>
                    <Pill tone="warn">{t('drafts.editing')}</Pill>
                  </td>
                  <td style={{ minWidth: 256 }}>
                    {p.text?.trim() ? <span className="clamp2">{p.text}</span> : <span className="muted">{t('drafts.untitled')}</span>}
                    {!!p._files?.length && (
                      <span className="small muted" style={{ display: 'flex', alignItems: 'center', gap: 4, marginTop: 2 }}>
                        <Icon name="clip" />
                        {t('drafts.files', { count: p._files.length })}
                      </span>
                    )}
                  </td>
                  <td className="c">{label(form.data?.taskForms, p.formId) || <span className="muted">—</span>}</td>
                  <td className="td-cls">{cls || '—'}</td>
                  <td>{executors || <span className="muted">—</span>}</td>
                  <td className="c">
                    {p.dueDate ? (
                      formatDate(p.dueDate)
                    ) : p.recurrence && p.recurrence !== 'ONCE' ? (
                      t(`recurrence.${p.recurrence}`)
                    ) : (
                      <span className="muted">—</span>
                    )}
                  </td>
                  <td className="c" style={{ whiteSpace: 'nowrap' }}>
                    {formatDateTime(d.updatedAt)}
                  </td>
                  <td onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
                    <div className="drf-acts">
                      <button type="button" className="ibtn" aria-label={t('drafts.continue')} title={t('drafts.continue')} onClick={open}>
                        <Icon name="edit" />
                      </button>
                      <button type="button" className="ibtn del" aria-label={t('drafts.delete')} title={t('drafts.delete')} disabled={remove.isPending} onClick={() => setAsk(d.id)}>
                        <Icon name="trash" />
                      </button>
                    </div>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      {ask !== null && <ConfirmDeleteDraft busy={remove.isPending} onCancel={() => setAsk(null)} onConfirm={() => remove.mutate(ask)} />}
    </section>
  )
}
