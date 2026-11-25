import clsx from 'clsx'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type FormEvent, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'

import { api, query } from '@/api/client'
import type { Employee, ExecutorRole, FileRef, TaskCard, TaskForm } from '@/api/types'
import { FilePicker, useUploads } from '@/components/files'
import { TextWithImages, imagesIn } from '@/components/text-with-images'
import { Button, Card, ErrorNote, Field, Pill, QueryState, formatDate, inputClass } from '@/components/ui'
import { DateInput } from '@/components/date-input'

import { type CustomFieldDef, CustomFieldInputs } from './custom-fields'
import { EmployeePicker } from './employee-picker'
import { StructurePicker } from './structure-picker'

type Chosen = Employee & { role: ExecutorRole }

const RECURRENCES = ['ONCE', 'DAILY', 'EVERY_N_DAYS', 'WEEKLY', 'MONTHLY', 'PERMANENT'] as const
const PERIODIC: string[] = ['DAILY', 'EVERY_N_DAYS', 'WEEKLY', 'MONTHLY']

const isoDate = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
const today = () => {
  const d = new Date()
  return new Date(d.getFullYear(), d.getMonth(), d.getDate())
}

/** The first deadline the backend will set, shown before sending; the backend decides
 *  (task.FirstDue). Null while the rule is not filled in. */
function firstDue(start: Date, recurrence: string, n: number, weekday: number, monthDay: number): Date | null {
  const add = (d: Date, days: number) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + days)
  const daysIn = (y: number, m: number) => new Date(y, m + 1, 0).getDate()
  switch (recurrence) {
    case 'DAILY':
      return start
    case 'EVERY_N_DAYS':
      return n >= 1 ? add(start, n - 1) : null
    case 'WEEKLY': {
      if (!(weekday >= 1 && weekday <= 7)) return null
      const iso = start.getDay() || 7
      return add(start, (weekday - iso + 7) % 7)
    }
    case 'MONTHLY': {
      if (!(monthDay >= 1 && monthDay <= 31)) return null
      const inMonth = (y: number, m: number) => new Date(y, m, Math.min(monthDay, daysIn(y, m)))
      const d = inMonth(start.getFullYear(), start.getMonth())
      return d < start ? inMonth(start.getFullYear(), start.getMonth() + 1) : d
    }
  }
  return null
}

/** What a draft keeps: the task as it would be sent, plus what the form needs to show it
 *  again (names of executors and files). The backend ignores the underscored extras. */
export type DraftPayload = {
  docTypeId?: number
  taskTypeId?: number
  formId?: number
  text?: string
  number?: string
  basisDocNo?: string
  basisDocDate?: string | null
  custom?: Record<string, unknown>
  fileIds?: number[]
  distribution?: 'EQUAL' | 'MAIN_WITH_CO'
  executors?: { employeeId: number; role: ExecutorRole }[]
  recurrence?: string
  dueDate?: string | null
  startDate?: string
  intervalDays?: number
  weekday?: number
  monthDay?: number
  endDate?: string
  _executors?: Chosen[]
  _files?: FileRef[]
}

export type Draft = { id: number; payload: DraftPayload; createdAt: string; updatedAt: string }

/** The form a task giver fills in to send a task — or keeps as a draft to finish later.
 *  It opens in a dialog over the task list; `draftId` is the draft being edited, if any.
 *  The backend checks every rule and answers with the message to show. */
export function NewTaskForm({ draftId, onClose, onDraftCreated }: { draftId: number | null; onClose: () => void; onDraftCreated: (id: number) => void }) {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const qc = useQueryClient()

  const [docTypeId, setDocTypeId] = useState('')
  const [taskTypeId, setTaskTypeId] = useState('')
  const [formId, setFormId] = useState('')
  const [text, setText] = useState('')
  const [number, setNumber] = useState('')
  const [basisDocNo, setBasisDocNo] = useState('')
  const [basisDocDate, setBasisDocDate] = useState('')
  const [distribution, setDistribution] = useState<'EQUAL' | 'MAIN_WITH_CO'>('EQUAL')
  const [executors, setExecutors] = useState<Chosen[]>([])
  const [recurrence, setRecurrence] = useState('ONCE')
  const [dueDate, setDueDate] = useState('')
  const [intervalDays, setIntervalDays] = useState('2')
  const [startDate, setStartDate] = useState('')
  const [weekday, setWeekday] = useState('')
  const [monthDay, setMonthDay] = useState('')
  const [endDate, setEndDate] = useState('')
  const [custom, setCustom] = useState<Record<string, unknown>>({})
  const [files, setFiles] = useState<FileRef[]>([])
  const uploads = useUploads(files, setFiles)
  const [loadedDraft, setLoadedDraft] = useState<number | null>(null)
  const [savedAt, setSavedAt] = useState<string | null>(null)

  const form = useQuery({ queryKey: ['task-form', i18n.language], queryFn: () => api.get<TaskForm & { customFields: CustomFieldDef[] }>('/task-form') })
  const preview = useQuery({
    queryKey: ['number-preview', docTypeId],
    queryFn: () => api.get<{ number: string }>('/task-numbers/preview' + query({ docTypeId })),
    enabled: !!docTypeId,
  })
  const drafts = useQuery({ queryKey: ['drafts'], queryFn: () => api.get<Draft[]>('/task-drafts') })
  const draft = useQuery({ queryKey: ['drafts', draftId], queryFn: () => api.get<Draft>(`/task-drafts/${draftId}`), enabled: !!draftId })

  // Opening a draft fills the form once; later edits are the person's own.
  useEffect(() => {
    const d = draft.data
    if (!d || loadedDraft === d.id) return
    const p = d.payload
    setDocTypeId(p.docTypeId ? String(p.docTypeId) : '')
    setTaskTypeId(p.taskTypeId ? String(p.taskTypeId) : '')
    setFormId(p.formId ? String(p.formId) : '')
    setText(p.text ?? '')
    setNumber(p.number ?? '')
    setBasisDocNo(p.basisDocNo ?? '')
    setBasisDocDate(p.basisDocDate ?? '')
    setDistribution(p.distribution ?? 'EQUAL')
    setExecutors(p._executors ?? [])
    setRecurrence(p.recurrence ?? 'ONCE')
    setDueDate(p.dueDate ?? '')
    setIntervalDays(String(p.intervalDays ?? 2))
    setStartDate(p.startDate ?? '')
    setWeekday(p.weekday ? String(p.weekday) : '')
    setMonthDay(p.monthDay ? String(p.monthDay) : '')
    setEndDate(p.endDate ?? '')
    setCustom(p.custom ?? {})
    setFiles(p._files ?? [])
    setLoadedDraft(d.id)
  }, [draft.data, loadedDraft])

  // 1-tur: the first person is the main executor, the rest help; 2-tur: all are equal.
  const withRoles = (list: Chosen[], dist: string): Chosen[] =>
    list.map((e, i) => ({ ...e, role: dist === 'EQUAL' ? 'EQUAL' : i === 0 ? 'MAIN' : 'CO' }))
  const changeDistribution = (d: 'EQUAL' | 'MAIN_WITH_CO') => {
    setDistribution(d)
    setExecutors((list) => withRoles(list, d))
  }
  // Adds people once each, in the order given; roles follow the distribution type.
  const addExecutors = (people: Employee[]) =>
    setExecutors((list) => withRoles([...list, ...people.filter((p) => !list.some((e) => e.id === p.id)).map((p) => ({ ...p, role: 'EQUAL' as const }))], distribution))
  const removeExecutors = (ids: number[]) => setExecutors((list) => withRoles(list.filter((x) => !ids.includes(x.id)), distribution))
  const [browse, setBrowse] = useState(false)
  const makeMain = (id: number) =>
    setExecutors((list) => withRoles([...list.filter((e) => e.id === id), ...list.filter((e) => e.id !== id)], distribution))

  const periodic = PERIODIC.includes(recurrence)
  const payload = (): DraftPayload => ({
    docTypeId: Number(docTypeId) || undefined,
    taskTypeId: Number(taskTypeId) || undefined,
    formId: Number(formId) || undefined,
    text,
    // Empty: the system numbers the task when it is sent. Filled: the giver's own number,
    // checked like any other (format, not used by another task — MSG-05).
    number: number.trim() || undefined,
    basisDocNo,
    basisDocDate: basisDocDate || null,
    custom,
    fileIds: files.map((f) => f.id),
    distribution,
    executors: executors.map((e) => ({ employeeId: e.id, role: e.role })),
    recurrence,
    // A recurring task's first deadline follows from its start and rule (FR-007).
    dueDate: recurrence === 'ONCE' ? dueDate || null : null,
    startDate: periodic && startDate ? startDate : undefined,
    intervalDays: recurrence === 'EVERY_N_DAYS' ? Number(intervalDays) : undefined,
    weekday: recurrence === 'WEEKLY' && weekday ? Number(weekday) : undefined,
    monthDay: recurrence === 'MONTHLY' && monthDay ? Number(monthDay) : undefined,
    endDate: periodic && endDate ? endDate : undefined,
    _executors: executors,
    _files: files,
  })

  const saveDraft = useMutation({
    mutationFn: () =>
      draftId ? api.put<Draft>(`/task-drafts/${draftId}`, { payload: payload() }) : api.post<Draft>('/task-drafts', { payload: payload() }),
    onSuccess: (d) => {
      setSavedAt(d.updatedAt)
      void qc.invalidateQueries({ queryKey: ['drafts'] })
      if (!draftId) {
        setLoadedDraft(d.id) // the form already holds it; do not reload over the person's edits
        onDraftCreated(d.id)
      }
    },
  })
  const removeDraft = useMutation({
    mutationFn: () => api.del(`/task-drafts/${draftId}`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['drafts'] })
      onClose()
    },
  })
  const send = useMutation({
    // A draft is sent as itself, so the backend removes it in the same step as creating the task.
    mutationFn: async () => {
      if (!draftId) return api.post<TaskCard>('/tasks', payload())
      await api.put(`/task-drafts/${draftId}`, { payload: payload() })
      return api.post<TaskCard>(`/task-drafts/${draftId}/send`)
    },
    onSuccess: (card) => {
      void qc.invalidateQueries({ queryKey: ['tasks'] })
      void qc.invalidateQueries({ queryKey: ['drafts'] })
      void navigate(`/tasks/${card.id}`)
    },
  })

  if (!form.data || (draftId && !draft.data))
    return <QueryState loading={form.isLoading || draft.isLoading} error={form.error ?? draft.error} onRetry={() => void form.refetch()} />

  const submit = (e: FormEvent) => {
    e.preventDefault()
    send.mutate()
  }
  const select = (value: string, onChange: (v: string) => void, items: { id: number; label: string }[]) => (
    <select className={inputClass} value={value} onChange={(e) => onChange(e.target.value)} required>
      <option value="">{t('new.choose')}</option>
      {items.map((i) => (
        <option key={i.id} value={i.id}>
          {i.label}
        </option>
      ))}
    </select>
  )

  return (
    <form onSubmit={submit} className="flex flex-col gap-4">
      <Card
        title={
          <span className="flex flex-wrap items-center gap-2">
            {t('new.title')}
            {draftId && <Pill tone="warn">{t('drafts.editing')}</Pill>}
          </span>
        }
        actions={
          <>
            {!!drafts.data?.length && (
              <Link to="/drafts" className="text-sm text-accent hover:underline">
                {t('drafts.mine', { count: drafts.data.length })}
              </Link>
            )}
            <button type="button" className="ml-2 text-lg leading-none text-muted hover:text-ink" aria-label={t('app.close')} title={t('app.close')} onClick={onClose}>
              ✕
            </button>
          </>
        }
      >
        {draftId && <p className="mb-3 rounded-control bg-chip px-3 py-2 text-sm text-nav">{t('drafts.notTask')}</p>}
        <div className="grid gap-3 md:grid-cols-3">
          <Field label={t('task.docType')}>{select(docTypeId, setDocTypeId, form.data.docTypes)}</Field>
          <Field label={t('task.taskType')}>{select(taskTypeId, setTaskTypeId, form.data.taskTypes)}</Field>
          <Field label={t('task.form')}>{select(formId, setFormId, form.data.taskForms)}</Field>
          <Field label={t('task.content')} className="md:col-span-3">
            {/* A pasted image (a screenshot, a scanned page) stays where it is pasted; it is
                stored as one of the task's files. The editor is filled once per draft. */}
            <TextWithImages
              key={loadedDraft ?? 'new'}
              initial={text}
              files={files}
              upload={uploads.add}
              label={t('task.content')}
              onChange={(next) => {
                // An image deleted from the text is no longer one of the task's files.
                const gone = imagesIn(text).filter((id) => !imagesIn(next).includes(id))
                if (gone.length) setFiles((list) => list.filter((f) => !gone.includes(f.id)))
                setText(next)
              }}
            />
            <span className="text-xs text-muted">{t('files.pasteHint')}</span>
          </Field>
          {/* The approved document: with it, the text may stay empty (BR-005). */}
          <div className="md:col-span-3">
            <FilePicker files={files} onChange={setFiles} uploads={uploads} hidden={imagesIn(text)} />
          </div>
          <Field label={t('new.number')}>
            <input className={inputClass} value={number} maxLength={50} placeholder={preview.data?.number ?? ''} onChange={(e) => setNumber(e.target.value)} />
            <span className="text-xs text-muted">
              {preview.data ? t('new.numberHint', { number: preview.data.number }) : t('new.numberHintNoDoc')}
            </span>
          </Field>
          <Field label={t('new.basisNo')}>
            <input className={inputClass} value={basisDocNo} onChange={(e) => setBasisDocNo(e.target.value)} />
          </Field>
          <Field label={t('new.basisDate')}>
            <DateInput value={basisDocDate} onChange={(value) => setBasisDocDate(value)} />
          </Field>
        </div>
        {form.data.customFields.length > 0 && (
          <div className="mt-3 border-t border-line pt-3">
            <CustomFieldInputs defs={form.data.customFields} value={custom} onChange={setCustom} />
          </div>
        )}
      </Card>

      <Card title={t('new.executors')}>
        <div className="mb-3 flex flex-wrap gap-4">
          {(['EQUAL', 'MAIN_WITH_CO'] as const).map((d) => (
            <label key={d} className="flex items-center gap-2">
              <input type="radio" name="distribution" checked={distribution === d} onChange={() => changeDistribution(d)} />
              {t(`distribution.${d}`)}
            </label>
          ))}
        </div>
        <div className="flex flex-wrap items-start gap-3">
          <div className="w-full max-w-md">
            <EmployeePicker exclude={executors.map((e) => e.id)} onPick={(e) => addExecutors([e])} />
          </div>
          <Button variant="link" className="mt-1.5" aria-expanded={browse} onClick={() => setBrowse(!browse)}>
            {browse ? t('new.pick.hide') : t('new.pick.show')}
          </Button>
        </div>
        {browse && (
          <div className="mt-3">
            <StructurePicker chosen={executors.map((e) => e.id)} onAdd={addExecutors} onRemove={removeExecutors} />
          </div>
        )}
        {form.data?.maxExecutors !== undefined && executors.length > form.data.maxExecutors && (
          <p className="mt-3 rounded-control bg-warn-bg px-3 py-2 text-warn">{t('new.pick.tooMany', { count: executors.length, max: form.data.maxExecutors })}</p>
        )}
        {executors.length === 0 ? (
          <p className="mt-3 text-muted">{t('new.noExecutors')}</p>
        ) : (
          <>
            {/* 1-tur: one main executor, picked with the radio button; the rest help (BR-008). */}
            {distribution === 'MAIN_WITH_CO' && <p className="mt-3 text-sm text-muted">{t('new.mainHint')}</p>}
            {/* On a narrow screen the table scrolls sideways inside the card, not the page. */}
            <div className="mt-2 overflow-x-auto">
              <table className="grid-table">
              <thead>
                <tr>
                  {distribution === 'MAIN_WITH_CO' && <th className="w-20 text-center">{t('new.mainColumn')}</th>}
                  <th>{t('task.field.employee')}</th>
                  <th>{t('task.unit')}</th>
                  <th>{t('task.role')}</th>
                  <th className="w-12">
                    <span className="sr-only">{t('new.remove')}</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {executors.map((e) => {
                  const main = e.role === 'MAIN'
                  return (
                    <tr key={e.id} className={clsx(main && 'main-row')}>
                      {distribution === 'MAIN_WITH_CO' && (
                        <td className="text-center">
                          <input
                            type="radio"
                            name="main-executor"
                            className="h-4 w-4 accent-primary"
                            checked={main}
                            aria-label={t('new.makeMain', { name: e.fullName })}
                            onChange={() => makeMain(e.id)}
                          />
                        </td>
                      )}
                      <td className={clsx(main && 'font-medium')}>{e.fullName}</td>
                      <td>
                        {e.unitName}
                        {e.organizationName && <span className="block text-xs text-muted">{e.organizationName}</span>}
                      </td>
                      <td>
                        <Pill tone={main ? 'info' : 'neutral'}>{t(`exRole.${e.role}`)}</Pill>
                      </td>
                      <td className="text-center">
                        <button
                          type="button"
                          className="grid h-7 w-7 place-items-center rounded-control text-muted hover:bg-bad-bg hover:text-bad"
                          aria-label={`${t('new.remove')}: ${e.fullName}`}
                          title={t('new.remove')}
                          onClick={() => removeExecutors([e.id])}
                        >
                          ×
                        </button>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
              </table>
            </div>
          </>
        )}
      </Card>

      <Card title={t('new.dueSection')}>
        <div className="grid gap-3 md:grid-cols-4">
          <Field label={t('task.recurrence')}>
            <select className={inputClass} value={recurrence} onChange={(e) => setRecurrence(e.target.value)}>
              {RECURRENCES.map((r) => (
                <option key={r} value={r}>
                  {t(`recurrence.${r}`)}
                </option>
              ))}
            </select>
          </Field>
          {recurrence === 'ONCE' && (
            <Field label={t('task.due')}>
              <DateInput value={dueDate} onChange={(value) => setDueDate(value)} required />
            </Field>
          )}
          {periodic && (
            <Field label={t('new.startDate')}>
              <DateInput value={startDate} min={isoDate(new Date())} onChange={(value) => setStartDate(value)} />
            </Field>
          )}
          {recurrence === 'EVERY_N_DAYS' && (
            <Field label={t('new.intervalDays')}>
              <input type="number" min={1} max={3650} className={inputClass} value={intervalDays} onChange={(e) => setIntervalDays(e.target.value)} required />
            </Field>
          )}
          {recurrence === 'WEEKLY' && (
            <Field label={t('new.weekday')}>
              <select className={inputClass} value={weekday} onChange={(e) => setWeekday(e.target.value)} required>
                <option value="">{t('new.choose')}</option>
                {[1, 2, 3, 4, 5, 6, 7].map((d) => (
                  <option key={d} value={d}>
                    {t(`series.wd.${d}`)}
                  </option>
                ))}
              </select>
            </Field>
          )}
          {recurrence === 'MONTHLY' && (
            <Field label={t('new.monthDay')}>
              <input type="number" min={1} max={31} className={inputClass} value={monthDay} onChange={(e) => setMonthDay(e.target.value)} required />
            </Field>
          )}
          {periodic && (
            <Field label={t('new.endDate')}>
              <DateInput value={endDate} onChange={(value) => setEndDate(value)} />
            </Field>
          )}
        </div>
        {periodic && (
          <p className="mt-3 text-sm text-muted">
            {(() => {
              const first = firstDue(startDate ? new Date(startDate + 'T00:00:00') : today(), recurrence, Number(intervalDays), Number(weekday), Number(monthDay))
              if (!first) return t('new.firstDueUnknown')
              const note = recurrence === 'MONTHLY' && Number(monthDay) > 28 ? ' ' + t('new.monthEndNote') : ''
              return t('new.firstDue', { date: formatDate(isoDate(first)) }) + note
            })()}
          </p>
        )}
      </Card>

      <ErrorNote error={send.error ?? saveDraft.error ?? removeDraft.error} />
      <div className="flex flex-wrap items-center justify-end gap-2">
        {savedAt && !saveDraft.isPending && <Pill tone="ok">{t('drafts.saved')}</Pill>}
        {draftId && (
          <Button variant="danger" className="mr-auto" disabled={removeDraft.isPending} onClick={() => window.confirm(t('drafts.confirmDelete')) && removeDraft.mutate()}>
            {t('drafts.delete')}
          </Button>
        )}
        <Button onClick={onClose}>{t('app.cancel')}</Button>
        {/* A draft may be incomplete, but needs the text or a file (MSG-04); the backend says so. */}
        <Button disabled={saveDraft.isPending} onClick={() => saveDraft.mutate()}>
          {t('drafts.save')}
        </Button>
        <Button type="submit" variant="primary" disabled={send.isPending}>
          {t('new.send')}
        </Button>
      </div>
    </form>
  )
}
