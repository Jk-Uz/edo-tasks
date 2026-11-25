import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useParams } from 'react-router'

import { ApiError, api } from '@/api/client'
import type { Employee, Entry, FileRef, HistoryLine, TaskCard, TaskExecutor } from '@/api/types'
import { FileLinks, FilePicker, useUploads } from '@/components/files'
import { TextWithImagesView, imagesIn } from '@/components/text-with-images'
import { Button, Card, ErrorNote, Field, Modal, Pill, QueryState, formatDate, formatDateTime, inputClass, textareaClass } from '@/components/ui'
import { DateInput } from '@/components/date-input'

import { type CustomFieldDef, customValueText } from './custom-fields'
import { EmployeePicker } from './employee-picker'
import { DueCell, ExecutorStatusPill, StatusPill } from './shared'

/** What a dialog needs to perform one action. */
type Dialog = {
  action: string
  executor?: TaskExecutor
  fields: ('text' | 'comment' | 'reason' | 'dueDate' | 'number' | 'employee' | 'stopSeries' | 'updateSeries' | 'approve' | 'files')[]
  path: string
  method?: 'POST' | 'PATCH'
  note?: string
}

export function TaskCardPage() {
  const { id } = useParams()
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [tab, setTab] = useState<'entries' | 'history'>('entries')
  const [dialog, setDialog] = useState<Dialog | null>(null)

  const key = ['task', id, i18n.language]
  const card = useQuery({ queryKey: key, queryFn: () => api.get<TaskCard>(`/tasks/${id}`) })
  const entries = useQuery({ queryKey: ['task', id, 'entries'], queryFn: () => api.get<Entry[]>(`/tasks/${id}/entries`), enabled: !!card.data })
  // Definitions of the installation's own fields, to label the values the task carries.
  const defs = useQuery({ queryKey: ['custom-fields', 'all'], queryFn: () => api.get<CustomFieldDef[]>('/custom-fields/'), staleTime: 300_000 })
  const history = useQuery({
    queryKey: ['task', id, 'history'],
    queryFn: () => api.get<HistoryLine[]>(`/tasks/${id}/history`),
    enabled: !!card.data && tab === 'history',
  })

  // Every action answers with the updated card; the lists that depend on it are fetched again.
  const done = (updated: TaskCard) => {
    qc.setQueryData(key, updated)
    void qc.invalidateQueries({ queryKey: ['task', id, 'entries'] })
    void qc.invalidateQueries({ queryKey: ['task', id, 'history'] })
    void qc.invalidateQueries({ queryKey: ['tasks'] })
    void qc.invalidateQueries({ queryKey: ['notifications'] })
    setDialog(null)
  }
  const withdraw = useMutation({ mutationFn: (entryId: number) => api.del<TaskCard>(`/tasks/${id}/entries/${entryId}`), onSuccess: done })
  // A co-executor takes back one of their own files; it stays in the history (BR-027).
  const withdrawFile = useMutation({ mutationFn: (fileId: number) => api.del<TaskCard>(`/tasks/${id}/files/${fileId}`), onSuccess: done })

  if (!card.data) return <QueryState loading={card.isLoading} error={card.error} onRetry={() => void card.refetch()} />
  const c = card.data
  const base = `/tasks/${c.id}`
  const recurring = c.seriesId !== null

  // The backend says which actions are open to this person right now; a button exists only for those.
  const taskDialogs: Record<string, Dialog> = {
    submitResult: { action: 'submitResult', fields: recurring ? ['text', 'files', 'stopSeries'] : ['text', 'files'], path: `${base}/result` },
    addEntry: { action: 'addEntry', fields: ['text', 'files'], path: `${base}/entries` },
    changeDueDate: { action: 'changeDueDate', fields: ['dueDate', 'reason'], path: `${base}/due-date`, method: 'PATCH' },
    changeNumber: { action: 'changeNumber', fields: ['number', 'reason'], path: `${base}/number`, method: 'PATCH' },
    addExecutor: { action: 'addExecutor', fields: recurring ? ['employee', 'reason', 'updateSeries'] : ['employee', 'reason'], path: `${base}/executors` },
    reopen: { action: 'reopen', fields: ['reason'], path: `${base}/reopen` },
    // 1-tur: the task is taken off control as a whole — its main executor's result is accepted.
    release: { action: 'release', fields: [], path: `${base}/release`, note: t('task.confirmReleaseTask') },
  }
  const executorDialog = (action: string, x: TaskExecutor): Dialog => {
    const path = `${base}/executors/${x.id}/`
    switch (action) {
      case 'release':
        return { action, executor: x, fields: [], path: path + 'release', note: t('task.confirmRelease', { name: x.fullName }) }
      case 'return':
        return { action, executor: x, fields: ['comment'], path: path + 'return' }
      case 'replace':
        return { action, executor: x, fields: recurring ? ['employee', 'reason', 'updateSeries'] : ['employee', 'reason'], path: path + 'replace' }
      case 'makeMain':
        return { action, executor: x, fields: recurring ? ['reason', 'updateSeries'] : ['reason'], path: path + 'make-main', note: t('task.makeMainNote', { name: x.fullName }) }
      default:
        return { action: 'seriesDecision', executor: x, fields: ['approve', 'comment'], path: path + 'series-decision' }
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <div className="flex flex-wrap items-center gap-3">
          <Link to="/tasks" className="text-accent hover:underline">
            ← {t('app.back')}
          </Link>
          <h1 className="text-xl font-semibold">{c.number}</h1>
          <StatusPill status={c.status} late={c.completedLate} />
          <DueCell dueDate={c.dueDate} daysLeft={c.daysLeft} group={c.deadlineGroup} done={c.status === 'DONE'} />
          <div className="ml-auto flex flex-wrap gap-2">
            {c.actions.map((a) => {
              const d = taskDialogs[a]
              return (
                d && (
                  <Button key={a} variant={a === 'submitResult' || a === 'release' ? 'primary' : 'default'} onClick={() => setDialog(d)}>
                    {t(`task.action.${a}`)}
                  </Button>
                )
              )
            })}
          </div>
        </div>
        {c.needsReassign && <p className="mt-3 rounded-control bg-warn-bg px-3 py-2 text-warn">{t('task.needsReassign')}</p>}
        {c.closedByMain && c.status !== 'DONE' && <p className="mt-3 rounded-control bg-chip px-3 py-2 text-nav">{t('task.closedByMain')}</p>}
      </Card>

      <div className="grid gap-4 lg:grid-cols-3">
        <Card title={t('task.content')} className="lg:col-span-2">
          {c.text && <TextWithImagesView text={c.text} files={c.files} />}
          {/* Images shown inside the text are not listed again. */}
          {c.files.some((f) => !imagesIn(c.text).includes(f.id)) && (
            <div className="mt-3">
              <p className="mb-1.5 text-sm text-muted">{t('files.basis')}</p>
              <FileLinks files={c.files.filter((f) => !imagesIn(c.text).includes(f.id))} />
            </div>
          )}
        </Card>
        <Card>
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2">
            <Info label={t('task.docType')}>{c.docType.label}</Info>
            <Info label={t('task.taskType')}>{c.taskType.label}</Info>
            <Info label={t('task.form')}>{c.form.label}</Info>
            <Info label={t('task.giver')}>{c.giver.name}</Info>
            <Info label={t('task.sent')}>{formatDateTime(c.sentAt)}</Info>
            {(c.basisDocNo || c.basisDocDate) && (
              <Info label={t('task.basis')}>
                {c.basisDocNo} {formatDate(c.basisDocDate)}
              </Info>
            )}
            <Info label={t('task.distribution')}>{t(`distribution.${c.distribution}`)}</Info>
            <Info label={t('task.recurrence')}>{t(`recurrence.${c.recurrence}`)}</Info>
            {Object.entries(c.custom).map(([code, value]) => {
              const def = defs.data?.find((d) => d.code === code)
              return (
                <Info key={code} label={def ? def.label[i18n.language] || def.label.uz || code : code}>
                  {customValueText(def, value, i18n.language, [t('app.yes'), t('app.no')])}
                </Info>
              )
            })}
          </dl>
        </Card>
      </div>

      <Card title={t('task.executors')}>
        <div className="overflow-x-auto">
          <table className="grid-table">
            <thead>
              <tr>
                <th>{t('task.field.employee')}</th>
                <th>{t('task.unit')}</th>
                <th>{t('task.role')}</th>
                <th>{t('task.exStatus')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {c.executors.map((x) => (
                <tr key={x.id} className={clsx(x.removed && 'text-muted')}>
                  <td>
                    {x.fullName}
                    {x.removed && <span className="ml-2 text-xs">({t('task.removed')})</span>}
                    {x.stopRequested && (
                      <span className="ml-2">
                        <Pill tone="warn">{t('task.stopRequested')}</Pill>
                      </span>
                    )}
                  </td>
                  <td>{x.unitName}</td>
                  <td>{t(`exRole.${x.role}`)}</td>
                  <td>
                    <ExecutorStatusPill status={x.status} />
                  </td>
                  <td>
                    <div className="flex flex-wrap gap-2">
                      {x.actions.map((a) => (
                        <Button key={a} variant={a === 'release' || a === 'seriesDecision' ? 'primary' : 'default'} onClick={() => setDialog(executorDialog(a, x))}>
                          {t(`task.action.${a}`)}
                        </Button>
                      ))}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Card>

      <Card>
        <div className="mb-3 flex gap-1" role="tablist">
          {(['entries', 'history'] as const).map((k) => (
            <button
              key={k}
              role="tab"
              aria-selected={tab === k}
              className={clsx('rounded-full px-4 py-1.5 text-sm font-medium', tab === k ? 'bg-primary text-white' : 'text-nav hover:bg-chip')}
              onClick={() => setTab(k)}
            >
              {t(`task.tab.${k}`)}
            </button>
          ))}
        </div>

        {tab === 'entries' && (
          <>
            <QueryState loading={entries.isLoading} error={entries.error} />
            {entries.data?.length === 0 && <p className="text-muted">{t('task.noEntries')}</p>}
            <ul className="flex flex-col gap-3">
              {entries.data?.map((e) => (
                <li key={e.id} className="overflow-hidden rounded-control border border-line">
                  {/* A tinted band: what kind of entry, who wrote it and when, at a glance. */}
                  <div className={clsx('flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-line px-3 py-2 text-sm', entryBand[e.kind] ?? entryBand.default)}>
                    <span className="font-semibold">{t(`task.entryKind.${e.kind}`)}</span>
                    <span className="font-semibold text-ink">{e.author.name}</span>
                    <span className="ml-auto tabular-nums text-nav">{formatDateTime(e.createdAt)}</span>
                    {e.withdrawn && <Pill tone="bad">{t('task.withdrawn')}</Pill>}
                    {e.stopSeries && <Pill tone="warn">{t('task.stopRequested')}</Pill>}
                    {/* A co-executor may take back their own comment while the task is open. */}
                    {e.kind === 'CO_COMMENT' && !e.withdrawn && c.my?.role === 'CO' && c.actions.includes('addEntry') && (
                      <Button variant="link" disabled={withdraw.isPending} onClick={() => withdraw.mutate(e.id)}>
                        {t('task.action.withdraw')}
                      </Button>
                    )}
                  </div>
                  <div className="p-3 empty:hidden">
                  {e.text && <p className={clsx('whitespace-pre-wrap', e.withdrawn && 'text-muted line-through')}>{e.text}</p>}
                  {e.files.length > 0 && (
                    <div className={clsx(e.text && 'mt-2')}>
                      <FileLinks
                        files={e.files}
                        onRemove={
                          // Only a co-executor's own comment, while the task is still open to them.
                          e.kind === 'CO_COMMENT' && !e.withdrawn && c.my?.role === 'CO' && c.actions.includes('addEntry')
                            ? (f) => window.confirm(t('files.confirmRemove')) && withdrawFile.mutate(f.id)
                            : undefined
                        }
                      />
                    </div>
                  )}
                  </div>
                </li>
              ))}
            </ul>
            <ErrorNote error={withdraw.error ?? withdrawFile.error} />
          </>
        )}

        {tab === 'history' && (
          <>
            <QueryState loading={history.isLoading} error={history.error} />
            <ol className="flex flex-col gap-2">
              {history.data?.map((h, i) => (
                <li key={i} className="flex flex-wrap gap-x-3 border-b border-line pb-2 last:border-0">
                  <span className="w-36 shrink-0 text-muted">{formatDateTime(h.at)}</span>
                  <span className="font-medium">{t(`task.history.${h.action}`, h.action)}</span>
                  <span className="text-muted">
                    {h.actor ?? t('task.system')}
                    {h.executor && h.executor !== h.actor ? ` → ${h.executor}` : ''}
                  </span>
                  {h.comment && <span className="w-full pl-36 text-nav">«{h.comment}»</span>}
                </li>
              ))}
            </ol>
          </>
        )}
      </Card>

      {dialog && <ActionDialog dialog={dialog} taskExecutors={c.executors} onClose={() => setDialog(null)} onDone={done} />}
    </div>
  )
}

/** Header band colour per entry kind: results blue, returns amber, comments grey. */
const entryBand: Record<string, string> = {
  RESULT: 'bg-th-blue text-th-blue-ink',
  RETURN: 'bg-warn-bg text-warn',
  default: 'bg-th-grey text-nav',
}

function Info({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted">{label}</dt>
      <dd>{children}</dd>
    </>
  )
}

/** One dialog for every action: it shows the fields the action needs and sends them. */
// Questions the backend asks before a step, and the flag that answers each with yes.
const QUESTIONS: Record<string, 'confirmClose' | 'confirmStop'> = { 'MSG-09': 'confirmClose', 'MSG-19': 'confirmStop' }

function ActionDialog({ dialog, taskExecutors, onClose, onDone }: { dialog: Dialog; taskExecutors: TaskExecutor[]; onClose: () => void; onDone: (c: TaskCard) => void }) {
  const { t } = useTranslation()
  const [text, setText] = useState('')
  const [dueDate, setDueDate] = useState('')
  const [number, setNumber] = useState('')
  const [employee, setEmployee] = useState<Employee | null>(null)
  const [stopSeries, setStopSeries] = useState(false)
  const [files, setFiles] = useState<FileRef[]>([])
  const uploads = useUploads(files, setFiles)
  const [updateSeries, setUpdateSeries] = useState(false)
  // Some steps need a second, explicit yes: closing a 1-tur task (MSG-09) and asking to take
  // a series off control (MSG-19). The backend asks; the answer is sent with the request again.
  const [ask, setAsk] = useState<{ code: string; message: string } | null>(null)
  const [confirmed, setConfirmed] = useState<{ confirmClose?: boolean; confirmStop?: boolean }>({})
  const has = (f: Dialog['fields'][number]) => dialog.fields.includes(f)

  const run = useMutation({
    mutationFn: (extra: { approve?: boolean; confirmClose?: boolean; confirmStop?: boolean }) => {
      const body = {
        text,
        comment: text,
        reason: text,
        dueDate,
        number,
        employeeId: employee?.id,
        stopSeries,
        fileIds: files.map((f) => f.id),
        updateSeries,
        ...extra,
      }
      return dialog.method === 'PATCH' ? api.patch<TaskCard>(dialog.path, body) : api.post<TaskCard>(dialog.path, body)
    },
    onSuccess: onDone,
    onError: (e) => {
      if (e instanceof ApiError && QUESTIONS[e.code]) setAsk({ code: e.code, message: e.message })
    },
  })

  const textLabel = has('comment') ? t('task.field.comment') : has('reason') ? t('task.field.reason') : t('task.field.text')
  const title = t(`task.action.${dialog.action}`) + (dialog.executor ? ` — ${dialog.executor.fullName}` : '')

  if (ask)
    return (
      <Modal
        wide
        title={title}
        onClose={onClose}
        footer={
          <>
            <Button onClick={onClose}>{t('app.cancel')}</Button>
            <Button
              variant="primary"
              disabled={run.isPending}
              onClick={() => {
                const next = { ...confirmed, [QUESTIONS[ask.code]!]: true }
                setConfirmed(next)
                setAsk(null)
                run.mutate(next)
              }}
            >
              {t('app.yes')}
            </Button>
          </>
        }
      >
        <p>{ask.message}</p>
      </Modal>
    )

  return (
    <Modal
      wide
      title={title}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{t('app.cancel')}</Button>
          {has('approve') ? (
            <>
              <Button variant="danger" disabled={run.isPending} onClick={() => run.mutate({ approve: false })}>
                {t('task.action.reject')}
              </Button>
              <Button variant="primary" disabled={run.isPending} onClick={() => run.mutate({ approve: true })}>
                {t('task.action.approve')}
              </Button>
            </>
          ) : (
            <Button variant="primary" disabled={run.isPending} onClick={() => run.mutate(confirmed)}>
              {t('app.confirm')}
            </Button>
          )}
        </>
      }
    >
      {dialog.note && <p>{dialog.note}</p>}
      {has('employee') && (
        <Field label={t('task.field.employee')}>
          {employee ? (
            <div className="flex items-center justify-between rounded-control border border-line px-2 py-1">
              <span>{employee.fullName}</span>
              <Button variant="link" onClick={() => setEmployee(null)}>
                {t('new.remove')}
              </Button>
            </div>
          ) : (
            <EmployeePicker onPick={setEmployee} exclude={taskExecutors.filter((x) => !x.removed).map((x) => x.employeeId)} />
          )}
        </Field>
      )}
      {has('dueDate') && (
        <Field label={t('task.field.dueDate')}>
          <DateInput value={dueDate} onChange={(value) => setDueDate(value)} />
        </Field>
      )}
      {has('number') && (
        <Field label={t('task.field.number')}>
          <input className={inputClass} value={number} onChange={(e) => setNumber(e.target.value)} />
        </Field>
      )}
      {(has('text') || has('comment') || has('reason')) && (
        <Field label={textLabel}>
          <textarea className={textareaClass.replace('min-h-24', 'min-h-48')} value={text} onChange={(e) => setText(e.target.value)} onPaste={has('files') ? uploads.onPaste : undefined} autoFocus />
        </Field>
      )}
      {has('files') && <FilePicker files={files} onChange={setFiles} uploads={uploads} />}
      {has('stopSeries') && (
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={stopSeries} onChange={(e) => setStopSeries(e.target.checked)} />
          {t('task.field.stopSeries')}
        </label>
      )}
      {has('updateSeries') && (
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={updateSeries} onChange={(e) => setUpdateSeries(e.target.checked)} />
          {t('task.field.updateSeries')}
        </label>
      )}
      {!(run.error instanceof ApiError && QUESTIONS[run.error.code]) && <ErrorNote error={run.error} />}
    </Modal>
  )
}
