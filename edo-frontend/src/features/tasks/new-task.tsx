import clsx from 'clsx'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type FormEvent, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'

import { api, query } from '@/api/client'
import type { Employee, ExecutorRole, FileRef, TaskCard, TaskForm } from '@/api/types'
import { FileLinks, useUploads } from '@/components/files'
import { Icon } from '@/components/icons'
import { TextWithImages, imagesIn } from '@/components/text-with-images'
import { Button, Card, ErrorNote, Modal, Pill, QueryState, formatDate } from '@/components/ui'
import { DateInput } from '@/components/date-input'

import { type CustomFieldDef, CustomFieldInput, CustomFieldInputs } from './custom-fields'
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
  // After a send attempt the browser stopped, empty required fields get a red frame.
  const [tried, setTried] = useState(false)
  const [browse, setBrowse] = useState(false)
  const [askDelete, setAskDelete] = useState(false)
  const [dragOver, setDragOver] = useState(false)
  const fileInput = useRef<HTMLInputElement>(null)
  const startPicker = useRef<HTMLInputElement>(null)
  const endPicker = useRef<HTMLInputElement>(null)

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
    setTried(true)
    send.mutate()
  }
  const bad = (empty: boolean) => tried && empty && 'inv'
  const rq = (
    <span className="rq" aria-hidden="true">
      *
    </span>
  )
  const select = (value: string, onChange: (v: string) => void, items: { id: number; label: string }[], label: string) => (
    <select className={clsx('inp', !value && 'ph', bad(!value))} aria-label={label} value={value} onChange={(e) => onChange(e.target.value)} required>
      <option value="" disabled hidden>
        {t('new.choose')}
      </option>
      {items.map((i) => (
        <option key={i.id} value={i.id}>
          {i.label}
        </option>
      ))}
    </select>
  )

  // The approved document: with it, the text may stay empty (BR-005). Images pasted into
  // the text are shown there, not in the list.
  const inText = imagesIn(text)
  const addFiles = (list: FileList | null | undefined) => void uploads.add([...(list ?? [])])
  const docTypes = form.data.docTypes
  const shownNumber = number.trim() || preview.data?.number
  const numberHint = preview.data ? t('new.numberPreview', { number: preview.data.number }) : t('new.numberHintNoDoc')
  const numberHintFull = preview.data ? t('new.numberHint', { number: preview.data.number }) : t('new.numberHintNoDoc')
  // Priority sits next to the distribution type, the other own fields below them.
  const priority = form.data.customFields.find((f) => f.code === 'priority' && f.type === 'SELECT')
  const moreFields = form.data.customFields.filter((f) => f !== priority)
  const first = periodic
    ? firstDue(startDate ? new Date(startDate + 'T00:00:00') : today(), recurrence, Number(intervalDays), Number(weekday), Number(monthDay))
    : null
  const tooMany = form.data.maxExecutors !== undefined && executors.length > form.data.maxExecutors

  return (
    <form onSubmit={submit} onInvalidCapture={() => setTried(true)} className="stack ndwrap">
      <div className="mhd">
        <h2>{t('new.title')}</h2>
        {draftId && <Pill tone="warn">{t('drafts.editing')}</Pill>}
        <button type="button" className="mhd-x" aria-label={t('app.close')} title={t('app.close')} onClick={onClose}>
          <Icon name="close" />
        </button>
      </div>

      <section className="card hdcard">
        <div className="hdrow">
          <h3>{t('new.general')}</h3>
          {!!drafts.data?.length && (
            <Link to="/drafts" className="lnk sm">
              {t('drafts.mine', { count: drafts.data.length })}
            </Link>
          )}
        </div>
        {draftId && (
          <p className="note chip" style={{ margin: '0 0 12px' }}>
            {t('drafts.notTask')}
          </p>
        )}
        <div className="hdgrid">
          <div className="hf">
            <span className="hl">
              {t('new.number')}
              {rq}
            </span>
            <span className={clsx('nofld', bad(!docTypeId))}>
              <select
                className={clsx('inp', !docTypeId && 'ph')}
                aria-label={t('task.docType')}
                title={t('task.docType')}
                value={docTypeId}
                onChange={(e) => setDocTypeId(e.target.value)}
                required
              >
                <option value="" disabled hidden>
                  {docTypes.map((d) => d.code || d.label).join(' / ')}
                </option>
                {docTypes.map((d) => (
                  <option key={d.id} value={d.id} title={d.label}>
                    {d.code || d.label}
                  </option>
                ))}
              </select>
              <input
                className="inp"
                value={number}
                maxLength={50}
                autoComplete="off"
                aria-label={t('new.number')}
                title={numberHintFull}
                placeholder={preview.data?.number ?? ''}
                onChange={(e) => setNumber(e.target.value)}
              />
            </span>
            <span className="hh" title={numberHintFull}>
              {numberHint}
            </span>
          </div>
          <label className="hf">
            <span className="hl">
              {t('task.taskType')}
              {rq}
            </span>
            {select(taskTypeId, setTaskTypeId, form.data.taskTypes, t('task.taskType'))}
          </label>
          <label className="hf">
            <span className="hl">
              {t('task.form')}
              {rq}
            </span>
            {select(formId, setFormId, form.data.taskForms, t('task.form'))}
          </label>
          <label className="hf hf-sep">
            <span className="hl">{t('new.basisNo')}</span>
            <input className="inp" value={basisDocNo} aria-label={t('new.basisNo')} onChange={(e) => setBasisDocNo(e.target.value)} />
          </label>
          <div className="hf">
            <span className="hl">{t('new.basisDate')}</span>
            <DateInput value={basisDocDate} aria-label={t('new.basisDate')} onChange={(value) => setBasisDocDate(value)} />
          </div>
        </div>
      </section>

      <Card className="ndcard" title={<>{t('new.item')}{shownNumber && <Pill tone="info">{shownNumber}</Pill>}</>}>
        <div className="ndlist">
          <section className="ndb">
            <div className="ndb-cols">
              <div className="ndb-p">
                {/* A pasted image (a screenshot, a scanned page) stays where it is pasted; it is
                    stored as one of the task's files. The editor is filled once per draft. */}
                <TextWithImages
                  key={loadedDraft ?? 'new'}
                  initial={text}
                  files={files}
                  upload={uploads.add}
                  label={t('task.content')}
                  placeholder={t('new.textPlaceholder')}
                  onChange={(next) => {
                    // An image deleted from the text is no longer one of the task's files.
                    const gone = imagesIn(text).filter((id) => !imagesIn(next).includes(id))
                    if (gone.length) setFiles((list) => list.filter((f) => !gone.includes(f.id)))
                    setText(next)
                  }}
                />
                <p className="sm muted rhint">{t('files.pasteHint')}</p>
                <div className="rrow">
                  <select
                    className={clsx('inp rsel', recurrence === 'PERMANENT' && 'wide')}
                    aria-label={t('task.recurrence')}
                    title={t('task.recurrence')}
                    value={recurrence}
                    onChange={(e) => setRecurrence(e.target.value)}
                  >
                    {RECURRENCES.map((r) => (
                      <option key={r} value={r}>
                        {t(`recurrence.${r}`)}
                      </option>
                    ))}
                  </select>
                  {recurrence === 'EVERY_N_DAYS' && (
                    <span className="sfx-fld" title={t('new.intervalDays')}>
                      <input
                        type="number"
                        min={1}
                        max={3650}
                        className={clsx('inp', bad(!intervalDays))}
                        aria-label={t('new.intervalDays')}
                        value={intervalDays}
                        onChange={(e) => setIntervalDays(e.target.value)}
                        required
                      />
                      <span className="sfx" aria-hidden="true">
                        {t('new.daysSuffix')}
                      </span>
                    </span>
                  )}
                  {recurrence === 'WEEKLY' && (
                    <select
                      className={clsx('inp rwd', !weekday && 'ph', bad(!weekday))}
                      aria-label={t('new.weekday')}
                      title={t('new.weekday')}
                      value={weekday}
                      onChange={(e) => setWeekday(e.target.value)}
                      required
                    >
                      <option value="">{t('new.weekday')}</option>
                      {[1, 2, 3, 4, 5, 6, 7].map((d) => (
                        <option key={d} value={d}>
                          {t(`series.wd.${d}`)}
                        </option>
                      ))}
                    </select>
                  )}
                  {recurrence === 'MONTHLY' && (
                    <span className="sfx-fld" title={t('new.monthDay')}>
                      <input
                        type="number"
                        min={1}
                        max={31}
                        className={clsx('inp', bad(!monthDay))}
                        aria-label={t('new.monthDay')}
                        placeholder="1–31"
                        value={monthDay}
                        onChange={(e) => setMonthDay(e.target.value)}
                        required
                      />
                      <span className="sfx" aria-hidden="true">
                        {t('new.monthDaySuffix')}
                      </span>
                    </span>
                  )}
                  {recurrence === 'ONCE' && (
                    <DateInput
                      className={clsx(bad(!dueDate))}
                      value={dueDate}
                      onChange={(value) => setDueDate(value)}
                      placeholder={t('new.duePlaceholder')}
                      aria-label={t('task.due')}
                      required
                    />
                  )}
                  {periodic && (
                    // Start (empty — today) and the optional end of the series, in one frame.
                    <span className="drange" role="group" aria-label={t('new.period')} title={t('new.period')}>
                      <DateInput
                        bare
                        pickerRef={startPicker}
                        value={startDate}
                        min={isoDate(new Date())}
                        onChange={(value) => setStartDate(value)}
                        placeholder={t('new.start')}
                        aria-label={t('new.startDate')}
                      />
                      <span className="drange-sep">
                        <Icon name="right" />
                      </span>
                      <DateInput
                        bare
                        pickerRef={endPicker}
                        value={endDate}
                        min={startDate || undefined}
                        onChange={(value) => setEndDate(value)}
                        placeholder={t('new.end')}
                        aria-label={t('new.endDate')}
                      />
                      <button
                        type="button"
                        className="drange-ic"
                        tabIndex={-1}
                        aria-label={t('app.pickDate')}
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={() => (startDate ? endPicker : startPicker).current?.showPicker?.()}
                      >
                        <Icon name="calLine" />
                      </button>
                    </span>
                  )}
                  <input
                    ref={fileInput}
                    type="file"
                    multiple
                    hidden
                    onChange={(e) => {
                      addFiles(e.target.files)
                      e.target.value = ''
                    }}
                  />
                  <button
                    type="button"
                    className={clsx('dropz sm', recurrence === 'WEEKLY' && 'ico', !periodic && 'wide', dragOver && 'over')}
                    aria-label={t('new.upload')}
                    title={t('new.upload')}
                    disabled={uploads.busy > 0}
                    onClick={() => fileInput.current?.click()}
                    onDragOver={(e) => {
                      e.preventDefault()
                      setDragOver(true)
                    }}
                    onDragLeave={() => setDragOver(false)}
                    onDrop={(e) => {
                      e.preventDefault()
                      setDragOver(false)
                      addFiles(e.dataTransfer.files)
                    }}
                  >
                    <span className="dz-ic">
                      <Icon name="upload" />
                    </span>
                    {recurrence !== 'WEEKLY' && (
                      <span className="dz-tx">
                        <b>{periodic ? t('new.uploadShort') : t('new.upload')}</b>
                      </span>
                    )}
                  </button>
                </div>
                {periodic && (
                  <p className="sm muted rhint">
                    {first
                      ? t('new.firstDue', { date: formatDate(isoDate(first)) }) + (recurrence === 'MONTHLY' && Number(monthDay) > 28 ? ' ' + t('new.monthEndNote') : '')
                      : t('new.firstDueUnknown')}
                  </p>
                )}
                {uploads.busy > 0 && <p className="sm muted">{t('files.uploading')}</p>}
                <FileLinks files={files.filter((f) => !inText.includes(f.id))} onRemove={(f) => setFiles(files.filter((x) => x.id !== f.id))} />
                {uploads.errors.map((e) => (
                  <p key={e} className="note bad" role="alert">
                    {e}
                  </p>
                ))}
              </div>

              <div className="ndb-p">
                <div className="dist-row">
                  <div className="seg dseg dseg-full" role="radiogroup" aria-label={t('task.distribution')}>
                    {(['MAIN_WITH_CO', 'EQUAL'] as const).map((d) => (
                      <button key={d} type="button" role="radio" aria-checked={distribution === d} title={t(`distribution.${d}`)} onClick={() => changeDistribution(d)}>
                        <span className="seg-t">{t(`new.distShort.${d}`)}</span>
                      </button>
                    ))}
                  </div>
                  {priority && (
                    <CustomFieldInput def={priority} value={custom[priority.code]} invalid={tried} onChange={(v) => setCustom({ ...custom, [priority.code]: v })} />
                  )}
                </div>
                <CustomFieldInputs defs={moreFields} value={custom} onChange={setCustom} invalid={tried} />
                <div className="exrow">
                  <Button aria-pressed={browse} aria-expanded={browse} onClick={() => setBrowse(!browse)}>
                    {browse ? t('new.pick.hide') : t('new.pick.show')}
                  </Button>
                  <div className={clsx('ex-in', bad(executors.length === 0 || (distribution === 'MAIN_WITH_CO' && executors.length < 2)))}>
                    <EmployeePicker placeholder={t('new.findExecutors')} exclude={executors.map((e) => e.id)} onPick={(e) => addExecutors([e])} />
                  </div>
                </div>
                {browse && <StructurePicker chosen={executors.map((e) => e.id)} onAdd={addExecutors} onRemove={removeExecutors} />}
                {tooMany && <p className="note warn">{t('new.pick.tooMany', { count: executors.length, max: form.data.maxExecutors })}</p>}
                {executors.length > 0 && (
                  // On a narrow screen the table scrolls sideways inside the block, not the page.
                  <div className="ox">
                    <table className="gt">
                      <thead>
                        <tr>
                          <th>{t('task.field.employee')}</th>
                          <th>{t('task.unit')}</th>
                          <th>{t('task.role')}</th>
                          <th>
                            <span className="sr-only">{t('new.remove')}</span>
                          </th>
                        </tr>
                      </thead>
                      <tbody>
                        {executors.map((e) => (
                          <tr key={e.id} className={clsx(e.role === 'MAIN' && 'ex-main')}>
                            <td>{e.fullName}</td>
                            <td>
                              {e.unitName}
                              {e.blockName && e.blockName !== e.unitName && <span className="small muted block">{e.blockName}</span>}
                            </td>
                            <td>{t(`exRole.${e.role}`)}</td>
                            <td className="ex-act">
                              <div className="ex-acts">
                                {/* 1-tur: one main executor (BR-008); another one is made main here. */}
                                {e.role === 'MAIN' && (
                                  <span className="ibtn on" role="img" aria-label={t('exRole.MAIN')} title={t('exRole.MAIN')}>
                                    <Icon name="moder" />
                                  </span>
                                )}
                                {e.role === 'CO' && (
                                  <button type="button" className="ibtn" aria-label={t('new.makeMain', { name: e.fullName })} title={t('task.action.makeMain')} onClick={() => makeMain(e.id)}>
                                    <Icon name="moder" />
                                  </button>
                                )}
                                <button
                                  type="button"
                                  className="ibtn del"
                                  aria-label={`${t('new.remove')}: ${e.fullName}`}
                                  title={t('new.remove')}
                                  onClick={() => removeExecutors([e.id])}
                                >
                                  <Icon name="trash" />
                                </button>
                              </div>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </div>
            </div>
          </section>
        </div>
      </Card>

      <ErrorNote error={send.error ?? saveDraft.error ?? removeDraft.error} />
      {/* The last row: its buttons get the prototype's icons (cancel, save, send) from urban.css. */}
      <div className="row justify-end">
        {savedAt && !saveDraft.isPending && <Pill tone="ok">{t('drafts.saved')}</Pill>}
        {draftId && (
          <Button variant="danger" className="mr-auto" disabled={removeDraft.isPending} onClick={() => setAskDelete(true)}>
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
      {askDelete && (
        <ConfirmDeleteDraft
          busy={removeDraft.isPending}
          onCancel={() => setAskDelete(false)}
          onConfirm={() => {
            setAskDelete(false)
            removeDraft.mutate()
          }}
        />
      )}
    </form>
  )
}

/** «Удалить черновик?» — the prototype's confirmation, in place of the browser's own. */
export function ConfirmDeleteDraft({ busy, onCancel, onConfirm }: { busy?: boolean; onCancel: () => void; onConfirm: () => void }) {
  const { t } = useTranslation()
  return (
    <Modal
      title={t('drafts.confirmTitle')}
      onClose={onCancel}
      footer={
        <>
          <Button autoFocus onClick={onCancel}>
            {t('app.cancel')}
          </Button>
          <Button variant="danger" disabled={busy} onClick={onConfirm}>
            {t('admin.delete')}
          </Button>
        </>
      }
    >
      <p>{t('drafts.confirmText')}</p>
    </Modal>
  )
}
