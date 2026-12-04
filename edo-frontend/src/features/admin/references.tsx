import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import { Button, Card, ErrorNote, Field, QueryState, inputClass } from '@/components/ui'

import { ActivePill, Ask, Check, FormModal, NameFields, type Names, Tabs, cleanNames } from './common'

const LISTS = ['doc-types', 'task-types', 'task-forms', 'org-types', 'unit-types'] as const
type List = (typeof LISTS)[number]

type Item = { id: number; code: string; name: Names; label: string; active: boolean; sortOrder: number; numberTemplate?: string }
type Draft = { id?: number; code: string; name: Names; active: boolean; sortOrder: number; numberTemplate: string }

/** The lists the administrator maintains: a used value can be made inactive, never lost. */
export function ReferencesPage() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [list, setList] = useState<List>('doc-types')
  const [editing, setEditing] = useState<Draft | null>(null)
  const [deleting, setDeleting] = useState<Item | null>(null)
  const [showInactive, setShowInactive] = useState(false)

  const key = ['admin', 'references', list, i18n.language]
  const items = useQuery({ queryKey: key, queryFn: () => api.get<Item[]>(`/references/${list}/?all=true`) })
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['admin', 'references'] })
    void qc.invalidateQueries({ queryKey: ['task-form'] })
  }
  const save = useMutation({
    mutationFn: (d: Draft) => {
      const body = { name: cleanNames(d.name), active: d.active, sortOrder: d.sortOrder, ...(list === 'doc-types' ? { numberTemplate: d.numberTemplate } : {}) }
      return d.id ? api.patch(`/references/${list}/${d.id}`, body) : api.post(`/references/${list}/`, { ...body, code: d.code })
    },
    onSuccess: () => {
      refresh()
      setEditing(null)
    },
  })
  const remove = useMutation({ mutationFn: (id: number) => api.del(`/references/${list}/${id}`), onSuccess: refresh })

  const visible = items.data?.filter((it) => showInactive || it.active)

  return (
    <Card
      title={t('admin.section.references')}
      actions={
        <Button variant="primary" onClick={() => (save.reset(), setEditing({ code: '', name: {}, active: true, sortOrder: (items.data?.length ?? 0) + 1, numberTemplate: '' }))}>
          {t('admin.add')}
        </Button>
      }
    >
      <Tabs
        value={list}
        onChange={(v) => {
          setList(v)
          remove.reset()
        }}
        items={LISTS.map((l) => ({ key: l, label: t(`admin.ref.${l}`) }))}
      />
      <Check className="mb-3" label={t('admin.showInactive')} checked={showInactive} onChange={setShowInactive} />
      <QueryState loading={items.isLoading} error={items.error} empty={visible?.length === 0} onRetry={() => void items.refetch()} />
      <ErrorNote error={remove.error} />
      {!!visible?.length && (
        <div className="ox">
          <table className="gt">
            <thead>
              <tr>
                <th>{t('admin.code')}</th>
                <th>{t('admin.name')}</th>
                {list === 'doc-types' && <th>{t('admin.ref.numberTemplate')}</th>}
                <th>{t('admin.order')}</th>
                <th>{t('admin.state')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {visible.map((it) => (
                <tr key={it.id}>
                  <td>{it.code}</td>
                  <td>{it.label}</td>
                  {list === 'doc-types' && <td>{it.numberTemplate}</td>}
                  <td className="num">{it.sortOrder}</td>
                  <td>
                    <ActivePill active={it.active} />
                  </td>
                  <td>
                    <div className="row gap-3">
                      <Button variant="link" onClick={() => (save.reset(), setEditing({ ...it, numberTemplate: it.numberTemplate ?? '' }))}>
                        {t('admin.edit')}
                      </Button>
                      <Button variant="link" disabled={remove.isPending} onClick={() => setDeleting(it)}>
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

      {deleting && (
        <Ask
          danger
          title={t('admin.confirmDelete')}
          text={`${deleting.code} — ${deleting.label}`}
          okText={t('admin.delete')}
          onClose={() => setDeleting(null)}
          onOk={() => remove.mutate(deleting.id)}
        />
      )}

      {editing && (
        <FormModal
          title={`${t(`admin.ref.${list}`)} — ${editing.id ? editing.code : t('admin.add')}`}
          onClose={() => setEditing(null)}
          onSubmit={() => save.mutate(editing)}
          pending={save.isPending}
          error={save.error}
        >
          <Field label={t('admin.code')}>
            <input className={inputClass} value={editing.code} disabled={!!editing.id} required onChange={(e) => setEditing({ ...editing, code: e.target.value })} />
          </Field>
          <NameFields label={t('admin.name')} value={editing.name} onChange={(name) => setEditing({ ...editing, name })} />
          {list === 'doc-types' && (
            <Field label={t('admin.ref.numberTemplate')}>
              <input className={inputClass} value={editing.numberTemplate} placeholder={t('admin.ref.templateHint')} onChange={(e) => setEditing({ ...editing, numberTemplate: e.target.value })} />
            </Field>
          )}
          <Field label={t('admin.order')}>
            <input type="number" className={inputClass} value={editing.sortOrder} onChange={(e) => setEditing({ ...editing, sortOrder: Number(e.target.value) })} />
          </Field>
          <Check label={t('admin.active')} checked={editing.active} onChange={(active) => setEditing({ ...editing, active })} />
        </FormModal>
      )}
    </Card>
  )
}
