import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type FormEvent, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'

import { api, query } from '@/api/client'
import type { Employee, ExecutorRole, FileRef, TaskCard, TaskForm } from '@/api/types'
import { FilePicker } from '@/components/files'
import { Button, Card, ErrorNote, Field, QueryState, inputClass, textareaClass } from '@/components/ui'

import { type CustomFieldDef, CustomFieldInputs } from './custom-fields'
import { EmployeePicker } from './employee-picker'

type Chosen = Employee & { role: ExecutorRole }

/** The form a task giver fills in to send a task. The backend checks every rule and answers
 *  with the message to show, so the form does not repeat those checks. */
export function NewTaskPage() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const qc = useQueryClient()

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

  const form = useQuery({ queryKey: ['task-form', i18n.language], queryFn: () => api.get<TaskForm & { customFields: CustomFieldDef[] }>('/task-form') })
  const preview = useQuery({
    queryKey: ['number-preview', docTypeId],
    queryFn: () => api.get<{ number: string }>('/task-numbers/preview' + query({ docTypeId })),
    enabled: !!docTypeId,
  })

  // 1-tur: the first person is the main executor, the rest help; 2-tur: all are equal.
  const withRoles = (list: Chosen[], dist: string): Chosen[] =>
    list.map((e, i) => ({ ...e, role: dist === 'EQUAL' ? 'EQUAL' : i === 0 ? 'MAIN' : 'CO' }))
  const changeDistribution = (d: 'EQUAL' | 'MAIN_WITH_CO') => {
    setDistribution(d)
    setExecutors((list) => withRoles(list, d))
  }
  const makeMain = (id: number) =>
    setExecutors((list) => withRoles([...list.filter((e) => e.id === id), ...list.filter((e) => e.id !== id)], distribution))

  const periodic = recurrence === 'EVERY_N_DAYS' || recurrence === 'WEEKLY' || recurrence === 'MONTHLY'
  const send = useMutation({
    mutationFn: () =>
      api.post<TaskCard>('/tasks', {
        docTypeId: Number(docTypeId),
        taskTypeId: Number(taskTypeId),
        formId: Number(formId),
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
      }),
    onSuccess: (card) => {
      void qc.invalidateQueries({ queryKey: ['tasks'] })
      void navigate(`/tasks/${card.id}`)
    },
  })

  if (!form.data) return <QueryState loading={form.isLoading} error={form.error} onRetry={() => void form.refetch()} />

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
      <Card title={t('new.title')} actions={preview.data && <span className="text-muted">{t('new.numberPreview', { number: preview.data.number })}</span>}>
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
        <div className="max-w-md">
          <EmployeePicker exclude={executors.map((e) => e.id)} onPick={(e) => setExecutors((list) => withRoles([...list, { ...e, role: 'EQUAL' }], distribution))} />
        </div>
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
                  <td>{e.unitName}</td>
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

      <ErrorNote error={send.error} />
      <div className="flex justify-end gap-2">
        <Button onClick={() => void navigate('/tasks')}>{t('app.cancel')}</Button>
        <Button type="submit" variant="primary" disabled={send.isPending}>
          {t('new.send')}
        </Button>
      </div>
    </form>
  )
}
