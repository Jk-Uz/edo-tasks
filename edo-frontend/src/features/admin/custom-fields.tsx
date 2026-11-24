import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type FormEvent, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import { Button, Card, ErrorNote, Field, Modal, QueryState, inputClass, textareaClass } from '@/components/ui'

import { ActivePill, Check, NameFields, type Names, cleanNames } from './common'

const TYPES = ['TEXT', 'LONG_TEXT', 'NUMBER', 'DATE', 'BOOLEAN', 'SELECT', 'MULTI_SELECT'] as const
type Option = { code: string; label: Names; active: boolean }
type CustomField = {
  id: number
  code: string
  label: Names
  type: (typeof TYPES)[number]
  options: Option[]
  required: boolean
  sortOrder: number
  active: boolean
  showInList: boolean
  showInExport: boolean
  filterable: boolean
}
type Draft = Omit<CustomField, 'id' | 'options'> & { id?: number; optionsText: string; options: Option[] }

// Options are edited as lines "code = name"; a leading "-" marks an option as retired.
// Translations of an existing option are kept when its line is unchanged.
const toText = (options: Option[], lang: string) => options.map((o) => `${o.active ? '' : '-'}${o.code} = ${o.label[lang] ?? o.label.uz ?? ''}`).join('\n')
function fromText(text: string, previous: Option[], lang: string): Option[] {
  return text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
    .map((line) => {
      const active = !line.startsWith('-')
      const [code = '', ...rest] = line.replace(/^-/, '').split('=')
      const label = rest.join('=').trim() || code.trim()
      const old = previous.find((o) => o.code === code.trim())
      return { code: code.trim(), active, label: { ...(old?.label ?? {}), [lang]: label, uz: lang === 'uz' ? label : (old?.label.uz ?? label) } }
    })
}

export function CustomFieldsPage() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [editing, setEditing] = useState<Draft | null>(null)
  const lang = i18n.language

  const fields = useQuery({ queryKey: ['admin', 'custom-fields'], queryFn: () => api.get<CustomField[]>('/custom-fields/?all=true') })
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['admin', 'custom-fields'] })
    void qc.invalidateQueries({ queryKey: ['task-form'] })
  }
  const select = (d: Draft) => d.type === 'SELECT' || d.type === 'MULTI_SELECT'
  const save = useMutation({
    mutationFn: (d: Draft) => {
      const body = {
        label: cleanNames(d.label),
        required: d.required,
        sortOrder: d.sortOrder,
        active: d.active,
        showInList: d.showInList,
        showInExport: d.showInExport,
        filterable: d.filterable,
        ...(select(d) ? { options: fromText(d.optionsText, d.options, lang) } : {}),
      }
      return d.id ? api.patch(`/custom-fields/${d.id}`, body) : api.post('/custom-fields/', { ...body, code: d.code, type: d.type })
    },
    onSuccess: () => {
      refresh()
      setEditing(null)
    },
  })
  const remove = useMutation({ mutationFn: (id: number) => api.del(`/custom-fields/${id}`), onSuccess: refresh })

  const blank: Draft = { code: '', label: {}, type: 'TEXT', options: [], optionsText: '', required: false, sortOrder: (fields.data?.length ?? 0) + 1, active: true, showInList: false, showInExport: true, filterable: false }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (editing) save.mutate(editing)
  }

  return (
    <Card title={t('admin.section.custom-fields')} actions={<Button variant="primary" onClick={() => setEditing(blank)}>{t('admin.add')}</Button>}>
      <QueryState loading={fields.isLoading} error={fields.error} empty={fields.data?.length === 0} onRetry={() => void fields.refetch()} />
      <ErrorNote error={remove.error} />
      {!!fields.data?.length && (
        <div className="overflow-x-auto">
          <table className="grid-table">
            <thead>
              <tr>
                <th>{t('admin.code')}</th>
                <th>{t('admin.cf.label')}</th>
                <th>{t('admin.cf.type')}</th>
                <th>{t('admin.cf.required')}</th>
                <th>{t('admin.state')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {fields.data.map((f) => (
                <tr key={f.id}>
                  <td className="font-medium">{f.code}</td>
                  <td>{f.label[lang] ?? f.label.uz}</td>
                  <td>{t(`admin.cf.types.${f.type}`)}</td>
                  <td>{f.required ? t('app.yes') : ''}</td>
                  <td>
                    <ActivePill active={f.active} />
                  </td>
                  <td>
                    <div className="flex gap-3">
                      <Button variant="link" onClick={() => setEditing({ ...f, optionsText: toText(f.options, lang) })}>
                        {t('admin.edit')}
                      </Button>
                      <Button variant="link" disabled={remove.isPending} onClick={() => window.confirm(t('admin.confirmDelete')) && remove.mutate(f.id)}>
                        {t('admin.delete')}
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {editing && (
        <Modal title={`${t('admin.section.custom-fields')} — ${editing.id ? editing.code : t('admin.add')}`} onClose={() => setEditing(null)}>
          <form onSubmit={submit} className="flex flex-col gap-3">
            <div className="grid gap-2 md:grid-cols-2">
              <Field label={t('admin.code')}>
                <input className={inputClass} value={editing.code} disabled={!!editing.id} required pattern="[a-z][a-z0-9_]*" onChange={(e) => setEditing({ ...editing, code: e.target.value })} />
              </Field>
              <Field label={t('admin.cf.type')}>
                {/* Code and type are fixed once created: tasks already hold values of that type. */}
                <select className={inputClass} value={editing.type} disabled={!!editing.id} onChange={(e) => setEditing({ ...editing, type: e.target.value as Draft['type'] })}>
                  {TYPES.map((ty) => (
                    <option key={ty} value={ty}>
                      {t(`admin.cf.types.${ty}`)}
                    </option>
                  ))}
                </select>
              </Field>
            </div>
            <NameFields label={t('admin.cf.label')} value={editing.label} onChange={(label) => setEditing({ ...editing, label })} />
            {select(editing) && (
              <Field label={`${t('admin.cf.options')}. ${t('admin.cf.optionsHint')}`}>
                <textarea className={textareaClass} value={editing.optionsText} onChange={(e) => setEditing({ ...editing, optionsText: e.target.value })} />
              </Field>
            )}
            <Field label={t('admin.order')}>
              <input type="number" className={inputClass} value={editing.sortOrder} onChange={(e) => setEditing({ ...editing, sortOrder: Number(e.target.value) })} />
            </Field>
            <div className="grid gap-2 md:grid-cols-2">
              <Check label={t('admin.cf.required')} checked={editing.required} onChange={(v) => setEditing({ ...editing, required: v })} />
              <Check label={t('admin.active')} checked={editing.active} onChange={(v) => setEditing({ ...editing, active: v })} />
              <Check label={t('admin.cf.showInList')} checked={editing.showInList} onChange={(v) => setEditing({ ...editing, showInList: v })} />
              <Check label={t('admin.cf.showInExport')} checked={editing.showInExport} onChange={(v) => setEditing({ ...editing, showInExport: v })} />
              <Check label={t('admin.cf.filterable')} checked={editing.filterable} onChange={(v) => setEditing({ ...editing, filterable: v })} />
            </div>
            <ErrorNote error={save.error} />
            <div className="flex justify-end gap-2">
              <Button onClick={() => setEditing(null)}>{t('app.cancel')}</Button>
              <Button type="submit" variant="primary" disabled={save.isPending}>
                {t('app.save')}
              </Button>
            </div>
          </form>
        </Modal>
      )}
    </Card>
  )
}
