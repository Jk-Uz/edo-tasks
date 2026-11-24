import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import { Button, Card, ErrorNote, Pill, QueryState, inputClass } from '@/components/ui'

import { Check, NameFields, type Names, cleanNames } from './common'
import { LogoCard } from './logo'

type Values = Record<string, unknown>

const LATE_RECIPIENTS = ['EXECUTORS', 'GIVER', 'HEADS'] as const

/** The label of a setting. Setting keys contain dots, so they are looked up as plain keys. */
function useSettingLabel() {
  const { t } = useTranslation()
  const labels = t('admin.set', { returnObjects: true }) as Record<string, string>
  return (name: string) => labels[name] ?? name
}

/** One setting: its own field and its own Save, because each key is validated separately. */
// One input is tied to its caption as a label; several (names per language, checkboxes)
// form a group named by the caption.
function Row({ name, value, children, toSend, group }: { name: string; value: unknown; children: (v: never, set: (v: unknown) => void) => ReactNode; toSend?: (v: unknown) => unknown; group?: boolean }) {
  const { t } = useTranslation()
  const label = useSettingLabel()
  const qc = useQueryClient()
  const [draft, setDraft] = useState(value)
  // When the saved value changes (after Save, or someone else's change), start from it again.
  const [base, setBase] = useState(value)
  if (JSON.stringify(base) !== JSON.stringify(value)) {
    setBase(value)
    setDraft(value)
  }
  const save = useMutation({
    mutationFn: () => api.put(`/settings/${name}`, { value: toSend ? toSend(draft) : draft }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['admin', 'settings'] })
      void qc.invalidateQueries({ queryKey: ['branding'] })
    },
  })
  const changed = JSON.stringify(draft) !== JSON.stringify(value)
  return (
    <div className="border-b border-line py-3 last:border-0">
      <div className="flex flex-wrap items-end gap-3">
        {group ? (
          <div className="min-w-64 flex-1" role="group" aria-labelledby={`setting-${name}`}>
            <p id={`setting-${name}`} className="mb-1 text-muted">
              {label(name)}
            </p>
            {children(draft as never, setDraft)}
          </div>
        ) : (
          <label className="block min-w-64 flex-1">
            <span className="mb-1 block text-muted">{label(name)}</span>
            {children(draft as never, setDraft)}
          </label>
        )}
        <Button variant="primary" disabled={!changed || save.isPending} onClick={() => save.mutate()}>
          {t('app.save')}
        </Button>
        {save.isSuccess && !changed && <Pill tone="ok">{t('admin.saved')}</Pill>}
      </div>
      <div className="mt-2 empty:hidden">
        <ErrorNote error={save.error} />
      </div>
    </div>
  )
}

export function SettingsPage() {
  const { t } = useTranslation()
  const label = useSettingLabel()
  const settings = useQuery({ queryKey: ['admin', 'settings'], queryFn: () => api.get<Values>('/settings/') })
  const [template, setTemplate] = useState('')
  const preview = useQuery({
    queryKey: ['admin', 'template-preview', template],
    queryFn: () => api.post<{ examples: string[] }>('/settings/number-template/preview', { template }),
    enabled: template.includes('{'),
    retry: false,
  })

  if (!settings.data) return <QueryState loading={settings.isLoading} error={settings.error} onRetry={() => void settings.refetch()} />
  const v = settings.data
  const text = (name: string, type = 'text') => (
    <Row name={name} value={v[name] ?? ''}>
      {(d: string, set) => <input type={type} className={inputClass + ' max-w-sm'} value={d} onChange={(e) => set(e.target.value)} />}
    </Row>
  )
  const number = (name: string) => (
    <Row name={name} value={v[name] ?? 0}>
      {(d: number, set) => <input type="number" className={inputClass + ' max-w-40'} value={d} onChange={(e) => set(Number(e.target.value))} />}
    </Row>
  )

  return (
    <div className="flex flex-col gap-4">
      <LogoCard />
    <Card title={t('admin.section.settings')}>
      <Row name="branding.system_name" group value={v['branding.system_name'] ?? {}} toSend={(n) => cleanNames(n as Names)}>
        {(d: Names, set) => <NameFields label={t('admin.name')} value={d} onChange={set} />}
      </Row>
      <Row name="task.number_template" value={v['task.number_template'] ?? ''}>
        {(d: string, set) => (
          <>
            <input
              className={inputClass + ' max-w-sm'}
              value={d}
              onChange={(e) => {
                set(e.target.value)
                setTemplate(e.target.value)
              }}
            />
            {/* What numbers the template would give, before it is saved. */}
            {template && preview.data && <p className="mt-1 text-xs text-muted">{t('admin.set.preview', { examples: preview.data.examples.join(', ') })}</p>}
            {template && preview.error && <p className="mt-1 text-xs text-bad">{(preview.error as Error).message}</p>}
          </>
        )}
      </Row>
      {number('task.max_executors')}
      {text('app.timezone')}
      {text('reminder.time', 'time')}
      {number('reminder.late_interval_days')}
      <Row name="reminder.late_recipients" group value={v['reminder.late_recipients'] ?? ['EXECUTORS', 'GIVER']}>
        {(value: string[], set) => (
          // Who is told while a task is overdue (FR-033); at least one, the backend checks.
          <div className="flex flex-wrap gap-x-5 gap-y-1">
            {LATE_RECIPIENTS.map((r) => (
              <Check
                key={r}
                label={t(`admin.lateTo.${r}`)}
                checked={value.includes(r)}
                onChange={(on) => set(on ? LATE_RECIPIENTS.filter((x) => x === r || value.includes(x)) : value.filter((x) => x !== r))}
              />
            ))}
          </div>
        )}
      </Row>
      {number('file.max_size_mb')}
      <Row
        name="file.allowed_types"
        value={((v['file.allowed_types'] as string[] | undefined) ?? []).join(', ')}
        toSend={(s) =>
          String(s)
            .split(',')
            .map((x) => x.trim().toLowerCase())
            .filter(Boolean)
        }
      >
        {(d: string, set) => <input className={inputClass} value={d} onChange={(e) => set(e.target.value)} />}
      </Row>
      <Row name="telegram.bot_token" value={v['telegram.bot_token'] ?? ''}>
        {(d: string, set) => <input className={inputClass + ' max-w-md'} value={d} autoComplete="off" onChange={(e) => set(e.target.value)} />}
      </Row>
      <Row name="telegram.enabled" group value={v['telegram.enabled'] ?? false}>
        {(d: boolean, set) => <Check label={label('telegram.enabled')} checked={d} onChange={set} />}
      </Row>
      <Row name="telegram.detail_level" value={v['telegram.detail_level'] ?? 'MINIMAL'}>
        {(d: string, set) => (
          <select className={inputClass + ' max-w-sm'} value={d} onChange={(e) => set(e.target.value)}>
            <option value="MINIMAL">{t('admin.set.minimal')}</option>
            <option value="FULL">{t('admin.set.full')}</option>
          </select>
        )}
      </Row>
    </Card>
    </div>
  )
}
