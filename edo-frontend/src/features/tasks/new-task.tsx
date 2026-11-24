import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type FormEvent, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useSearchParams } from 'react-router'

import { api, query } from '@/api/client'
import type { Employee, ExecutorRole, FileRef, TaskCard, TaskForm } from '@/api/types'
import { FilePicker } from '@/components/files'
import { Button, Card, ErrorNote, Field, Pill, QueryState, inputClass, textareaClass } from '@/components/ui'

import { type CustomFieldDef, CustomFieldInputs } from './custom-fields'
import { EmployeePicker } from './employee-picker'
import { StructurePicker } from './structure-picker'

type Chosen = Employee & { role: ExecutorRole }

/** What a draft keeps: the task as it would be sent, plus what the form needs to show it
 *  again (names of executors and files). The backend ignores the underscored extras. */
export type DraftPayload = {
  docTypeId?: number
  taskTypeId?: number
  formId?: number
  text?: string
  basisDocNo?: string
  basisDocDate?: string | null
  custom?: Record<string, unknown>
  fileIds?: number[]
  distribution?: 'EQUAL' | 'MAIN_WITH_CO'
  executors?: { employeeId: number; role: ExecutorRole }[]
  recurrence?: string
  dueDate?: string | null
  intervalDays?: number
  endDate?: string
  _executors?: Chosen[]
  _files?: FileRef[]
}

export type Draft = { id: number; payload: DraftPayload; createdAt: string; updatedAt: string }

/** The form a task giver fills in to send a task — or keeps as a draft to finish later.
 *  The backend checks every rule and answers with the message to show. */
export function NewTaskPage() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const [params, setParams] = useSearchParams()
  const draftId = Number(params.get('draft')) || null

  const [docTypeId, setDocTypeId] = useState('')
  const [taskTypeId, setTaskTypeId] = useState('')
  const [formId, setFormId] = useState('')
  const [text, setText] = useState('')
  const [basisDocNo, setBasisDocNo] = useState('')
  const [basisDocDate, setBasisDocDate] = useState('')
  const [distribution, setDistribution] = useState<'EQUAL' | 'MAIN_WITH_CO'>('EQUAL')
  const [executors, setExecutors] = useState<Chosen[]>([])
  const [recurrence, setRecurrence] = useState('ONCE')
  const [dueDate, setDueDate] = useState('')
  const [intervalDays, setIntervalDays] = useState('1')
  const [endDate, setEndDate] = useState('')
  const [custom, setCustom] = useState<Record<string, unknown>>({})
  const [files, setFiles] = useState<FileRef[]>([])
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
    setBasisDocNo(p.basisDocNo ?? '')
    setBasisDocDate(p.basisDocDate ?? '')
    setDistribution(p.distribution ?? 'EQUAL')
    setExecutors(p._executors ?? [])
    setRecurrence(p.recurrence ?? 'ONCE')
    setDueDate(p.dueDate ?? '')
    setIntervalDays(String(p.intervalDays ?? 1))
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
  const [browse, setBrowse] = useState(false)
  const makeMain = (id: number) =>
    setExecutors((list) => withRoles([...list.filter((e) => e.id === id), ...list.filter((e) => e.id !== id)], distribution))

  const periodic = recurrence === 'EVERY_N_DAYS' || recurrence === 'WEEKLY' || recurrence === 'MONTHLY'
  const payload = (): DraftPayload => ({
    docTypeId: Number(docTypeId) || undefined,
    taskTypeId: Number(taskTypeId) || undefined,
    formId: Number(formId) || undefined,
    text,
    basisDocNo,
    basisDocDate: basisDocDate || null,
    custom,
    fileIds: files.map((f) => f.id),
    distribution,
    executors: executors.map((e) => ({ employeeId: e.id, role: e.role })),
    recurrence,
    dueDate: recurrence === 'PERMANENT' ? null : dueDate || null,
    intervalDays: recurrence === 'EVERY_N_DAYS' ? Number(intervalDays) : undefined,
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
        setParams({ draft: String(d.id) }, { replace: true })
      }
    },
  })
  const removeDraft = useMutation({
    mutationFn: () => api.del(`/task-drafts/${draftId}`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['drafts'] })
      void navigate('/drafts')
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
            {preview.data && <span className="text-muted">{t('new.numberPreview', { number: preview.data.number })}</span>}
            {!!drafts.data?.length && (
              <Link to="/drafts" className="text-sm text-accent hover:underline">
                {t('drafts.mine', { count: drafts.data.length })}
              </Link>
            )}
          </>
        }
      >
        {draftId && <p className="mb-3 rounded-control bg-chip px-3 py-2 text-sm text-nav">{t('drafts.notTask')}</p>}
        <div className="grid gap-3 md:grid-cols-3">
          <Field label={t('task.docType')}>{select(docTypeId, setDocTypeId, form.data.docTypes)}</Field>
          <Field label={t('task.taskType')}>{select(taskTypeId, setTaskTypeId, form.data.taskTypes)}</Field>
          <Field label={t('task.form')}>{select(formId, setFormId, form.data.taskForms)}</Field>
          <Field label={t('task.content')} className="md:col-span-3">
            <textarea className={textareaClass} value={text} onChange={(e) => setText(e.target.value)} />
          </Field>
          {/* The approved document: with it, the text may stay empty (BR-005). */}
          <div className="md:col-span-3">
            <FilePicker files={files} onChange={setFiles} />
          </div>
          <Field label={t('task.basis')}>
            <input className={inputClass} value={basisDocNo} onChange={(e) => setBasisDocNo(e.target.value)} />
          </Field>
          <Field label=" ">
            <input type="date" className={inputClass} value={basisDocDate} onChange={(e) => setBasisDocDate(e.target.value)} />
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
            <StructurePicker chosen={executors.map((e) => e.id)} onAdd={addExecutors} />
          </div>
        )}
        {form.data?.maxExecutors !== undefined && executors.length > form.data.maxExecutors && (
          <p className="mt-3 rounded-control bg-warn-bg px-3 py-2 text-warn">{t('new.pick.tooMany', { count: executors.length, max: form.data.maxExecutors })}</p>
        )}
        {executors.length === 0 ? (
          <p className="mt-3 text-muted">{t('new.noExecutors')}</p>
        ) : (
          <table className="grid-table mt-3">
            <thead>
              <tr>
                <th>{t('task.field.employee')}</th>
                <th>{t('task.unit')}</th>
                <th>{t('task.role')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {executors.map((e) => (
                <tr key={e.id}>
                  <td>{e.fullName}</td>
                  <td>
                    {e.unitName}
                    {e.organizationName && <span className="block text-xs text-muted">{e.organizationName}</span>}
                  </td>
                  <td>{t(`exRole.${e.role}`)}</td>
                  <td>
                    <div className="flex gap-3">
                      {e.role === 'CO' && (
                        <Button variant="link" onClick={() => makeMain(e.id)}>
                          {t('new.main')}
                        </Button>
                      )}
                      <Button variant="link" onClick={() => setExecutors((list) => withRoles(list.filter((x) => x.id !== e.id), distribution))}>
                        {t('new.remove')}
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>

      <Card title={t('task.due')}>
        <div className="grid gap-3 md:grid-cols-4">
          <Field label={t('task.recurrence')}>
            <select className={inputClass} value={recurrence} onChange={(e) => setRecurrence(e.target.value)}>
              {['ONCE', 'EVERY_N_DAYS', 'WEEKLY', 'MONTHLY', 'PERMANENT'].map((r) => (
                <option key={r} value={r}>
                  {t(`recurrence.${r}`)}
                </option>
              ))}
            </select>
          </Field>
          {recurrence !== 'PERMANENT' && (
            <Field label={t('task.due')}>
              <input type="date" className={inputClass} value={dueDate} onChange={(e) => setDueDate(e.target.value)} required />
            </Field>
          )}
          {recurrence === 'EVERY_N_DAYS' && (
            <Field label={t('new.intervalDays')}>
              <input type="number" min={1} className={inputClass} value={intervalDays} onChange={(e) => setIntervalDays(e.target.value)} required />
            </Field>
          )}
          {periodic && (
            <Field label={t('new.endDate')}>
              <input type="date" className={inputClass} value={endDate} onChange={(e) => setEndDate(e.target.value)} />
            </Field>
          )}
        </div>
      </Card>

      <ErrorNote error={send.error ?? saveDraft.error ?? removeDraft.error} />
      <div className="flex flex-wrap items-center justify-end gap-2">
        {savedAt && !saveDraft.isPending && <Pill tone="ok">{t('drafts.saved')}</Pill>}
        {draftId && (
          <Button variant="danger" className="mr-auto" disabled={removeDraft.isPending} onClick={() => window.confirm(t('drafts.confirmDelete')) && removeDraft.mutate()}>
            {t('drafts.delete')}
          </Button>
        )}
        <Button onClick={() => void navigate(draftId ? '/drafts' : '/tasks')}>{t('app.cancel')}</Button>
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
