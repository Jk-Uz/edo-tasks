import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { type ReactNode, useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { type TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import { useParams } from 'react-router'

import { ApiError, api } from '@/api/client'
import type { Employee, Entry, FileRef, HistoryLine, TaskCard, TaskExecutor } from '@/api/types'
import { FilePicker, FileTiles, useUploads } from '@/components/files'
import { Arrow, Icon, type IconName } from '@/components/icons'
import { TextWithImagesView, imagesIn } from '@/components/text-with-images'
import { Button, Crumbs, ErrorNote, Field, Modal, PageHead, Pill, QueryState, formatDate, formatDateTime, inputClass, textareaClass } from '@/components/ui'
import { DateInput } from '@/components/date-input'

import { type CustomFieldDef, customValueText } from './custom-fields'
import { EmployeePicker } from './employee-picker'

/** What a dialog needs to perform one action. */
type Dialog = {
  action: string
  executor?: TaskExecutor
  fields: ('text' | 'comment' | 'reason' | 'dueDate' | 'number' | 'employee' | 'stopSeries' | 'updateSeries' | 'approve' | 'files')[]
  path: string
  method?: 'POST' | 'PATCH'
  note?: string
}

/** The backend also says whose work an entry belongs to (task_executor id). */
type CardEntry = Entry

// Actions shown elsewhere than the page heading: adding an executor sits under the executors
// table, a comment on one's own result card.
const NOT_IN_HEAD = ['addExecutor', 'addEntry']
// Executor actions decided on the executor's result card; the rest stay in the table.
const ON_CARD = ['release', 'return', 'seriesDecision']
const AVA = ['#1446d8', '#147345', '#6a3fc4', '#9e6605']

export function TaskCardPage() {
  const { t, i18n } = useTranslation()
  const { id } = useParams()
  const qc = useQueryClient()
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const [showHistory, setShowHistory] = useState(false)
  const [showText, setShowText] = useState(false)

  const key = ['task', id, i18n.language]
  const card = useQuery({ queryKey: key, queryFn: () => api.get<TaskCard>(`/tasks/${id}`) })
  const entries = useQuery({ queryKey: ['task', id, 'entries'], queryFn: () => api.get<CardEntry[]>(`/tasks/${id}/entries`), enabled: !!card.data })
  // Definitions of the installation's own fields, to label the values the task carries.
  const defs = useQuery({ queryKey: ['custom-fields', 'all'], queryFn: () => api.get<CustomFieldDef[]>('/custom-fields/'), staleTime: 300_000 })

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
  const S = c.status
  const d = c.daysLeft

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
  const open = (a: string) => taskDialogs[a] && setDialog(taskDialogs[a])
  const can = (a: string) => c.actions.includes(a) && !!taskDialogs[a]

  // --- who is on the task, and whose result cards are shown
  const active = c.executors.filter((x) => !x.removed)
  const responsible = active.filter((x) => x.role !== 'CO')
  const list = entries.data ?? []
  const ownEntries = (x: TaskExecutor) => list.filter((e) => e.executorId === x.id)
  const isMine = (x: TaskExecutor) => !x.removed && c.my?.executorId === x.id
  // Those who manage the task see every executor's card; others see their own and the ones
  // whose entries they may read (the backend decides what that is).
  const cards = c.executors.filter((x) => (c.canManage && !x.removed) || isMine(x) || ownEntries(x).length > 0 || x.actions.some((a) => ON_CARD.includes(a)))
  const mineFirst = [...cards.filter(isMine), ...cards.filter((x) => !isMine(x))]
  // Entries the backend did not tie to an executor shown on a card (kept visible all the same).
  const cardIds = new Set(cards.map((x) => x.id))
  const loose = list.filter((e) => e.executorId == null || !cardIds.has(e.executorId))
  const myCardShown = mineFirst.some(isMine)

  // --- the stages panel
  const nRes = responsible.filter((x) => x.status === 'RESULT_SUBMITTED' || x.status === 'RELEASED').length
  const nRel = responsible.filter((x) => x.status === 'RELEASED').length
  const nRet = responsible.filter((x) => x.status === 'RETURNED').length
  const allSent = responsible.length > 0 && nRes === responsible.length
  type Step = { l: string; sub: string; st: 'done' | 'todo' | 'warn' | 'bad' }
  const steps: Step[] = [
    { l: t('task.steps.created'), sub: t('task.steps.createdSub', { at: formatDateTime(c.sentAt), count: active.length }), st: c.needsReassign ? 'warn' : 'done' },
    {
      l: t('task.steps.executing'),
      sub:
        S === 'DONE'
          ? t('task.steps.executingDone')
          : S === 'OVERDUE' && d !== null
            ? t('task.steps.executingLate', { count: -d })
            : c.dueDate
              ? t('task.steps.executingDue', { date: formatDate(c.dueDate) })
              : t('task.steps.executingNoDue'),
      st: S === 'DONE' || allSent ? 'done' : S === 'OVERDUE' ? 'bad' : 'todo',
    },
    { l: t('task.steps.submitted'), sub: t('task.steps.submittedSub', { done: nRes, total: responsible.length }), st: allSent ? 'done' : 'todo' },
    nRet && S !== 'DONE'
      ? { l: t('task.steps.returned'), sub: t('task.steps.returnedSub', { count: nRet }), st: 'warn' }
      : {
          l: t('task.steps.accepted'),
          sub: S === 'DONE' ? t('task.steps.acceptedDone') : t('task.steps.acceptedSub', { done: nRel, total: responsible.length }),
          st: S === 'DONE' ? 'done' : 'todo',
        },
  ]
  const cur = steps.findIndex((x) => x.st !== 'done')
  const flow = [
    ...steps.map((x, i) => ({ l: x.l, sub: x.sub, c: x.st === 'todo' ? (i === cur ? 'now' : 'skip') : x.st, on: i === cur })),
    {
      l: t('task.steps.result'),
      sub: S === 'DONE' ? (c.completedLate ? t('task.steps.resultLate') : t('task.steps.resultOnTime')) : S === 'OVERDUE' ? t('task.steps.resultOverdue') : t('task.steps.resultOpen'),
      c: S === 'DONE' ? (c.completedLate ? 'warn' : 'done') : S === 'OVERDUE' ? 'bad' : 'skip',
      on: false,
    },
  ]

  // --- heading actions: one's own result first, then the giver's steps, then the history
  const headActions = c.actions.filter((a) => taskDialogs[a] && !NOT_IN_HEAD.includes(a) && a !== 'submitResult')
  const myReturned = c.my?.status === 'RETURNED' && S !== 'DONE'
  const head = (
    <>
      {can('submitResult') && (
        <button type="button" className="tv-btn blue" onClick={() => open('submitResult')}>
          <Icon name="status" />
          <span>{t('task.action.submitResult')}</span>
        </button>
      )}
      {headActions.map((a) => (
        <button key={a} type="button" className={clsx('tv-btn', a === 'release' ? 'green' : 'gray')} onClick={() => open(a)}>
          <span>{t(`task.action.${a}`)}</span>
        </button>
      ))}
      {/* Without a card of one's own (should not happen), the comment button stays in the heading. */}
      {can('addEntry') && !myCardShown && (
        <button type="button" className="tv-btn gray" onClick={() => open('addEntry')}>
          <span>{t('task.action.addEntry')}</span>
        </button>
      )}
      <button type="button" className="tv-btn blue" onClick={() => setShowHistory(true)}>
        <Icon name="time" />
        <span>{t('task.historyTitle')}</span>
      </button>
    </>
  )

  // --- parameters
  const dueVal = !c.dueDate ? (
    <b>{t('deadline.none')}</b>
  ) : S === 'DONE' || d === null ? (
    <b>{formatDate(c.dueDate)}</b>
  ) : (
    <>
      <b>{formatDate(c.dueDate)}</b>
      <span className={clsx('tv-dn', d < 0 ? 'bad' : (d <= 3 || c.deadlineGroup === 'NEAR') && 'warn')}>
        {d < 0 ? t('deadline.late', { count: -d }) : d === 0 ? t('deadline.today') : t('deadline.left', { count: d })}
      </span>
    </>
  )
  const chipTone = S === 'DONE' ? (c.completedLate ? 'warn' : 'ok') : S === 'OVERDUE' ? 'warn' : 'ip'
  // Images shown inside the text are not listed again.
  const inText = imagesIn(c.text)
  const basisFiles = c.files.filter((f) => !inText.includes(f.id))
  const longText = c.text.length > 600 || c.text.split('\n').length > 10

  // --- executors table
  const tableActs = (x: TaskExecutor) => x.actions.filter((a) => !ON_CARD.includes(a) || !cardIds.has(x.id))
  const hasExAct = c.executors.some((x) => tableActs(x).length > 0)

  return (
    <div className="stack tv">
      <Crumbs to="/tasks" label={t('nav.tasks')} current={c.number} />
      <PageHead title={t('task.cardTitle')} sub={t('task.cardSub', { number: c.number })} img="home" actions={head} />
      {c.needsReassign && <p className="note warn">{t('task.needsReassign')}</p>}
      {c.closedByMain && S !== 'DONE' && <p className="note chip">{t('task.closedByMain')}</p>}
      {myReturned && (
        <div className="rv-alert ret" role="alert">
          <span>{t('task.returnedAlert')}</span>
          {can('submitResult') && (
            <button type="button" className="tv-btn blue" onClick={() => open('submitResult')}>
              <span>{t('task.action.submitResult')}</span>
            </button>
          )}
        </div>
      )}

      <div className="tv-top">
        <section className="tv-card tv-main" aria-label={t('task.content')}>
          <div className="tv-mh">
            <h2>{t('task.content')}</h2>
            <div className="tv-boxes">
              <div className="tv-box">
                <span className="tv-tile">
                  <Icon name="file" />
                </span>
                <span className="tv-bt">
                  <small>{t('task.numberLabel')}</small>
                  <b>{c.number}</b>
                </span>
              </div>
              <span className="tv-sep" aria-hidden="true" />
              <div className="tv-box sent">
                <span className="tv-tile">
                  <Icon name="time" />
                </span>
                <span className="tv-bt">
                  <small>{t('task.sent')}</small>
                  <b>{formatDateTime(c.sentAt)}</b>
                </span>
              </div>
            </div>
          </div>
          <div className={clsx('tv-quote', longText && 'long')}>
            <span className="tv-tag">{t('task.whatToDo')}</span>
            <div className="tv-qt" tabIndex={0} role="region" aria-label={t('task.content')}>
              {c.text && <TextWithImagesView text={c.text} files={c.files} />}
            </div>
            {longText && (
              <button type="button" className="tv-more" onClick={() => setShowText(true)}>
                {t('task.more')} <span aria-hidden="true">›</span>
              </button>
            )}
          </div>
        </section>

        <div className="tv-side">
          <section className="tv-card tv-params" aria-label={t('task.params')}>
            <h2>{t('task.params')}</h2>
            <dl>
              <Param label={t('task.exStatus')} icon="status">
                <span className={clsx('chip-st', chipTone)}>
                  {t(`status.${S}`)}
                  {S === 'DONE' && c.completedLate ? ` (${t('status.late')})` : ''}
                </span>
              </Param>
              <Param label={t('task.due')} icon="calLine">
                {dueVal}
              </Param>
              <Param label={t('task.docType')} icon="file">
                <b>{c.docType.label}</b>
              </Param>
              <Param label={t('task.taskType')} icon="type">
                <b>{c.taskType.label}</b>
              </Param>
              <Param label={t('task.form')} icon="grid4">
                <b>{c.form.label}</b>
              </Param>
              <Param label={t('task.giver')} icon="user">
                <b>{c.giver.name}</b>
              </Param>
              {(c.basisDocNo || c.basisDocDate) && (
                <Param label={t('task.basis')} icon="draft">
                  <b>
                    {c.basisDocNo} {formatDate(c.basisDocDate)}
                  </b>
                </Param>
              )}
              <Param label={t('task.recurrence')} icon="time">
                <b>{t(`recurrence.${c.recurrence}`)}</b>
              </Param>
              {Object.entries(c.custom).map(([code, value]) => {
                const def = defs.data?.find((x) => x.code === code)
                return (
                  <Param key={code} label={def ? def.label[i18n.language] || def.label.uz || code : code} icon="unit">
                    <b>{customValueText(def, value, i18n.language, [t('app.yes'), t('app.no')]) || '—'}</b>
                  </Param>
                )
              })}
            </dl>
          </section>
          {basisFiles.length > 0 && (
            <section className="tv-card tv-files" aria-label={t('files.basis')}>
              <h2>{t('files.basis')}</h2>
              <FileTiles files={basisFiles} />
            </section>
          )}
        </div>
      </div>

      <div className="tv-low">
        <aside className="tv-card tv-steps" aria-label={t('task.steps.title')}>
          <h2>{t('task.steps.title')}</h2>
          <ol>
            {flow.map((x, i) => (
              <li key={i} className={clsx(`s-${x.c}`, x.on && 'on')} aria-current={x.on ? 'step' : undefined}>
                <span className="n">{i + 1}</span>
                <span className="tx">
                  <span className="l">{x.l}</span>
                  <span className="s">{x.sub}</span>
                </span>
              </li>
            ))}
          </ol>
        </aside>

        <div className="tv-col">
          <section className="tv-card tv-sec">
            <div className="tv-hd">
              <span className="tv-hic">
                <Icon name="team" />
              </span>
              <div>
                <h2>{t('task.executors')}</h2>
                <p>
                  {t('task.executorsCount', { count: active.length })} · {t(`distribution.${c.distribution}`)}
                </p>
              </div>
            </div>
            <div className="tv-ox">
              <table className="tv-t">
                <thead>
                  <tr>
                    <th>{t('task.field.employee')}</th>
                    <th>{t('task.unit')}</th>
                    <th>{t('task.role')}</th>
                    <th>{t('task.exStatus')}</th>
                    {hasExAct && <th>{t('task.exAction')}</th>}
                  </tr>
                </thead>
                <tbody>
                  {c.executors.map((x) => (
                    <tr key={x.id} className={clsx(x.removed && 'gone')}>
                      <td data-l={t('task.field.employee')}>
                        <span>
                          {x.fullName}
                          {x.removed && <span className="small"> ({t('task.removed')})</span>}
                          {x.stopRequested && (
                            <>
                              {' '}
                              <Pill tone="warn">{t('task.stopRequested')}</Pill>
                            </>
                          )}
                        </span>
                      </td>
                      <td data-l={t('task.unit')}>{x.unitName}</td>
                      <td data-l={t('task.role')}>{t(`exRole.${x.role}`)}</td>
                      <td data-l={t('task.exStatus')} className="c">
                        <ExecutorStatusText status={x.removed ? 'REMOVED' : x.status} />
                      </td>
                      {hasExAct && (
                        <td data-l={t('task.exAction')} className="c">
                          <div className="tv-acts">
                            {tableActs(x).length === 0 && <span className="muted">—</span>}
                            {tableActs(x).map((a) => (
                              <button
                                key={a}
                                type="button"
                                className={clsx('tv-btn sm', a === 'replace' ? 'yellow' : a === 'release' ? 'green' : a === 'return' ? 'red' : 'gray')}
                                onClick={() => setDialog(executorDialog(a, x))}
                              >
                                {a === 'replace' && <Icon name="swap" />}
                                <span>{t(`task.action.${a}`)}</span>
                              </button>
                            ))}
                          </div>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {can('addExecutor') && (
              <div>
                <button type="button" className="tv-btn gray" onClick={() => open('addExecutor')}>
                  <Icon name="plus" />
                  <span>{t('task.action.addExecutor')}</span>
                </button>
              </div>
            )}
          </section>

          <section className="tv-card tv-sec" id="rv-sec">
            <div className="tv-hd">
              <span className="tv-hic">
                <Icon name="status" />
              </span>
              <div>
                <h2>{t('task.results')}</h2>
              </div>
            </div>
            <QueryState loading={entries.isLoading} error={entries.error} />
            {entries.data && mineFirst.length === 0 && loose.length === 0 && <p className="muted">{t('task.noEntries')}</p>}
            {entries.data && (
              <div className="tv-rvgrid">
                {mineFirst.map((x, i) => {
                  const mine = isMine(x)
                  const co = x.role === 'CO'
                  const own = ownEntries(x)
                  const answers = own.filter((e) => e.kind === (co ? 'CO_COMMENT' : 'RESULT'))
                  const last = answers[answers.length - 1]
                  const cardActs = x.actions.filter((a) => ON_CARD.includes(a))
                  const buttons = (
                    <>
                      {mine && can('addEntry') && (
                        <button type="button" className="tv-btn lg gray" onClick={() => open('addEntry')}>
                          <span>{t('task.action.addEntry')}</span>
                        </button>
                      )}
                      {mine && can('submitResult') && (
                        <button type="button" className="tv-btn lg blue" onClick={() => open('submitResult')}>
                          <Icon name="status" />
                          <span>{t('task.action.submitResult')}</span>
                        </button>
                      )}
                      {cardActs.map((a) => (
                        <button
                          key={a}
                          type="button"
                          className={clsx('tv-btn lg', a === 'release' ? 'green' : a === 'return' ? 'red' : 'blue')}
                          onClick={() => setDialog(executorDialog(a, x))}
                        >
                          <Icon name={a === 'release' ? 'status' : a === 'return' ? 'close' : 'check'} />
                          <span>{t(`task.action.${a}`)}</span>
                        </button>
                      ))}
                    </>
                  )
                  const hasButtons = (mine && (can('addEntry') || can('submitResult'))) || cardActs.length > 0
                  const wait =
                    hasButtons || co || x.removed || S === 'DONE'
                      ? ''
                      : x.status === 'IN_PROGRESS'
                        ? t('task.wait.result')
                        : x.status === 'RETURNED'
                          ? t('task.wait.rework')
                          : x.status === 'RESULT_SUBMITTED'
                            ? t('task.wait.decision')
                            : ''
                  return (
                    <article key={x.id} className={clsx('tv-rv', `s-${x.status ?? 'CO'}`)} id={`rvx-${x.id}`}>
                      <header>
                        <span className="tv-ava" style={{ background: AVA[i % AVA.length] }} aria-hidden="true">
                          {initials(x.fullName)}
                        </span>
                        <div className="tv-who">
                          <b>
                            {x.fullName}
                            {mine && <span className="small muted"> ({t('task.you')})</span>}
                            {x.removed && <span className="small muted"> ({t('task.removed')})</span>}
                          </b>
                          <span>{x.unitName}</span>
                        </div>
                        <ResultChip x={x} manager={c.canManage} />
                      </header>
                      <div className="tv-meta">
                        <div>
                          <small>{co ? t('task.meta.commentAt') : t('task.meta.resultAt')}</small>
                          <b>{last ? formatDate(last.createdAt) : t('task.meta.notYet')}</b>
                        </div>
                        <span className="tv-sep" aria-hidden="true" />
                        <div>
                          <small>{t('task.meta.control')}</small>
                          <b>{co ? '—' : controlText(x, t)}</b>
                        </div>
                      </div>
                      {own.length === 0 ? (
                        <div className="tv-res">
                          <small>{co ? t('task.entryKind.CO_COMMENT') : t('task.entryKind.RESULT')}</small>
                          <p className="mut">{co ? t('task.noComments') : t('task.noResult')}</p>
                        </div>
                      ) : (
                        own.map((e) => (
                          <EntryBlock
                            key={e.id}
                            e={e}
                            executorName={x.fullName}
                            canWithdraw={e.kind === 'CO_COMMENT' && !e.withdrawn && c.my?.role === 'CO' && c.actions.includes('addEntry')}
                            busy={withdraw.isPending}
                            onWithdraw={() => withdraw.mutate(e.id)}
                            onRemoveFile={(f) => window.confirm(t('files.confirmRemove')) && withdrawFile.mutate(f.id)}
                          />
                        ))
                      )}
                      {hasButtons ? (
                        <footer className="end">{buttons}</footer>
                      ) : (
                        wait && (
                          <footer>
                            <span className="tv-wait">
                              <Icon name="time" />
                              <span>{wait}</span>
                            </span>
                          </footer>
                        )
                      )}
                    </article>
                  )
                })}
                {loose.length > 0 && (
                  <article className="tv-rv">
                    <header>
                      <div className="tv-who">
                        <b>{t('task.tab.entries')}</b>
                      </div>
                    </header>
                    {loose.map((e) => (
                      <EntryBlock
                        key={e.id}
                        e={e}
                        executorName={e.executor ?? ''}
                        canWithdraw={e.kind === 'CO_COMMENT' && !e.withdrawn && c.my?.role === 'CO' && c.actions.includes('addEntry')}
                        busy={withdraw.isPending}
                        onWithdraw={() => withdraw.mutate(e.id)}
                        onRemoveFile={(f) => window.confirm(t('files.confirmRemove')) && withdrawFile.mutate(f.id)}
                      />
                    ))}
                  </article>
                )}
              </div>
            )}
            <ErrorNote error={withdraw.error ?? withdrawFile.error} />
          </section>
        </div>
      </div>

      {showHistory && <HistoryDialog taskId={c.id} number={c.number} onClose={() => setShowHistory(false)} />}
      {showText && (
        <Overlay onClose={() => setShowText(false)}>
          <div className="box text-box" role="dialog" aria-modal="true" aria-labelledby="tx-t" onMouseDown={(e) => e.stopPropagation()}>
            <div className="tx-h">
              <div>
                <h3 id="tx-t">{t('task.content')}</h3>
                <p className="tx-sub">{t('task.textSub', { number: c.number, at: formatDateTime(c.sentAt) })}</p>
              </div>
              <button type="button" className="tx-x" aria-label={t('app.close')} title={t('app.close')} onClick={() => setShowText(false)}>
                <Icon name="close" />
              </button>
            </div>
            <div className="tx-body">
              <TextWithImagesView text={c.text} files={c.files} />
            </div>
            <div className="ft">
              <button type="button" className="btn" onClick={() => setShowText(false)}>
                {t('app.close')}
              </button>
            </div>
          </div>
        </Overlay>
      )}
      {dialog && <ActionDialog dialog={dialog} taskExecutors={c.executors} onClose={() => setDialog(null)} onDone={done} />}
    </div>
  )
}

function initials(name: string) {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0])
    .join('')
    .toUpperCase()
}

/** One row of «Параметры»: icon and name on the left, the value on the right. */
function Param({ label, icon, children }: { label: string; icon: IconName; children: ReactNode }) {
  return (
    <div className="tv-row">
      <dt>
        <Icon name={icon} />
        <span>{label}</span>
      </dt>
      <dd>{children}</dd>
    </div>
  )
}

/** An executor's status as coloured text, as in the prototype's table. */
function ExecutorStatusText({ status }: { status: TaskExecutor['status'] | 'REMOVED' }) {
  const { t } = useTranslation()
  if (!status) return <span className="muted">{t('exStatus.none')}</span>
  const tone = status === 'RELEASED' ? 'ok' : status === 'RETURNED' ? 'late' : status === 'REMOVED' ? 'off' : 'ip'
  return <span className={`st st-${tone}`}>{t(`exStatus.${status}`)}</span>
}

/** The chip in a result card's header: where this executor's work stands. */
function ResultChip({ x, manager }: { x: TaskExecutor; manager: boolean }) {
  const { t } = useTranslation()
  if (x.role === 'CO') return <span className="rv-chip co">{t('exRole.CO')}</span>
  switch (x.status) {
    case 'RESULT_SUBMITTED':
      return <span className="rv-chip wait">{manager ? t('task.chip.awaitingDecision') : t('task.chip.underReview')}</span>
    case 'RETURNED':
      return <span className="rv-chip ret">{t('task.chip.needsRework')}</span>
    case 'RELEASED':
      return <span className="rv-chip ok">{t('exStatus.RELEASED')}</span>
    case 'REMOVED':
      return <span className="rv-chip co">{t('exStatus.REMOVED')}</span>
    default:
      return <span className="rv-chip ip">{t('exStatus.IN_PROGRESS')}</span>
  }
}

function controlText(x: TaskExecutor, t: TFunction) {
  switch (x.status) {
    case 'RETURNED':
      return t('exStatus.RETURNED')
    case 'RELEASED':
      return t('exStatus.RELEASED')
    case 'REMOVED':
      return t('exStatus.REMOVED')
    default:
      return t('task.meta.waiting')
  }
}

/** One entry inside a result card: results and comments as text with files; the giver's
 *  return comment and series decisions as a tinted note. */
function EntryBlock({
  e,
  executorName,
  canWithdraw,
  busy,
  onWithdraw,
  onRemoveFile,
}: {
  e: CardEntry
  executorName: string
  canWithdraw: boolean
  busy: boolean
  onWithdraw: () => void
  onRemoveFile: (f: FileRef) => void
}) {
  const { t } = useTranslation()
  const by = e.author.name !== executorName ? ` · ${e.author.name}` : ''
  const label = `${t(`task.entryKind.${e.kind}`)} · ${formatDateTime(e.createdAt)}${by}`
  const flags = (
    <>
      {e.withdrawn && <Pill tone="bad">{t('task.withdrawn')}</Pill>}
      {e.stopSeries && <Pill tone="warn">{t('task.stopRequested')}</Pill>}
      {/* A co-executor may take back their own comment while the task is open. */}
      {canWithdraw && (
        <Button variant="link" disabled={busy} onClick={onWithdraw}>
          {t('task.action.withdraw')}
        </Button>
      )}
    </>
  )
  const files = e.files.length > 0 && (
    <FileTiles
      className="tv-rfiles"
      files={e.files}
      // Only a co-executor's own comment, while the task is still open to them.
      onRemove={canWithdraw ? onRemoveFile : undefined}
    />
  )
  if (e.kind === 'RETURN' || e.kind === 'SERIES_DECISION')
    return (
      <div className={clsx('rv-cm', e.kind === 'RETURN' && 'ret')}>
        <span className="h">{label}</span>
        {e.text && <p className={clsx(e.withdrawn && 'line-through')}>{e.text}</p>}
        {files}
        {(e.withdrawn || e.stopSeries) && <div className="mt-2 flex flex-wrap items-center gap-2">{flags}</div>}
      </div>
    )
  return (
    <div className="tv-res">
      <small>{label}</small>
      {e.text && <p className={clsx(e.withdrawn && 'mut line-through')}>{e.text}</p>}
      {files}
      {(e.withdrawn || e.stopSeries || canWithdraw) && <div className="flex flex-wrap items-center gap-2">{flags}</div>}
    </div>
  )
}

/** The page's own overlay for the prototype's history and full-text windows (`.mdl > …`). */
function Overlay({ onClose, children }: { onClose: () => void; children: ReactNode }) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      window.removeEventListener('keydown', onKey)
      document.body.style.overflow = prev
    }
  }, [onClose])
  return createPortal(
    <div className="mdl flex" onMouseDown={onClose}>
      {children}
    </div>,
    document.body,
  )
}

/** «История исполнения»: every step on the task, newest first. */
function HistoryDialog({ taskId, number, onClose }: { taskId: number; number: string; onClose: () => void }) {
  const { t } = useTranslation()
  const history = useQuery({ queryKey: ['task', String(taskId), 'history'], queryFn: () => api.get<HistoryLine[]>(`/tasks/${taskId}/history`) })
  const list = [...(history.data ?? [])].reverse()
  return (
    <Overlay onClose={onClose}>
      <div className="tvh" role="dialog" aria-modal="true" aria-labelledby="hist-t" onMouseDown={(e) => e.stopPropagation()}>
        <div className="tvh-h">
          <div>
            <h2 id="hist-t">{t('task.historyTitle')}</h2>
            <p>{t('task.historySub', { number, count: list.length })}</p>
          </div>
          <button type="button" className="tvh-x" aria-label={t('app.close')} title={t('app.close')} onClick={onClose}>
            <Icon name="close" />
          </button>
        </div>
        <hr />
        <QueryState loading={history.isLoading} error={history.error} />
        <ol>
          {list.map((h, i) => {
            const [day, time] = formatDateTime(h.at).split(' ')
            return (
              <li key={i} className={clsx(i === 0 && 'now')} aria-current={i === 0 ? 'step' : undefined}>
                <span className="n">{list.length - i}</span>
                <span className="b">
                  <span className="t">{t(`task.history.${h.action}`, h.action)}</span>
                  <span className="who">
                    <span>{h.actor ?? t('task.system')}</span>
                    {h.executor && h.executor !== h.actor && (
                      <>
                        <Arrow dir="r" />
                        <span>{h.executor}</span>
                      </>
                    )}
                  </span>
                  {h.comment && <span className="c">«{h.comment}»</span>}
                </span>
                <span className="d">
                  <b>{day}</b>
                  {time && <span>· {time}</span>}
                </span>
              </li>
            )
          })}
        </ol>
      </div>
    </Overlay>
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
            <Button
              variant={dialog.action === 'release' || dialog.action === 'return' ? 'default' : 'primary'}
              className={dialog.action === 'release' ? 'accept' : dialog.action === 'return' ? 'reject' : undefined}
              disabled={run.isPending}
              onClick={() => run.mutate(confirmed)}
            >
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
            <div className="dpk-sel">
              <span className="flex-1">{employee.fullName}</span>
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
          <textarea className={textareaClass} value={text} onChange={(e) => setText(e.target.value)} onPaste={has('files') ? uploads.onPaste : undefined} autoFocus />
        </Field>
      )}
      {has('files') && <FilePicker files={files} onChange={setFiles} uploads={uploads} />}
      {has('stopSeries') && (
        <label className="check">
          <input type="checkbox" checked={stopSeries} onChange={(e) => setStopSeries(e.target.checked)} />
          {t('task.field.stopSeries')}
        </label>
      )}
      {has('updateSeries') && (
        <label className="check">
          <input type="checkbox" checked={updateSeries} onChange={(e) => setUpdateSeries(e.target.checked)} />
          {t('task.field.updateSeries')}
        </label>
      )}
      {!(run.error instanceof ApiError && QUESTIONS[run.error.code]) && <ErrorNote error={run.error} />}
    </Modal>
  )
}
