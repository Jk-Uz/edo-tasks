import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type FormEvent, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import { Button, Card, ErrorNote, Field, Modal, QueryState, inputClass, textareaClass } from '@/components/ui'

import { ActivePill, Check, NameFields, type Names, cleanNames } from './common'

type Provider = { id: number; code: string; type: 'LOCAL' | 'OIDC' | 'SAML2' | 'CUSTOM'; displayName: Names; config: Record<string, unknown>; enabled: boolean; sortOrder: number; callbackUrl?: string }
type Draft = { id?: number; code: string; type: Provider['type']; displayName: Names; configText: string; enabled: boolean; sortOrder: number; callbackUrl?: string }

// A starting point for each kind, so the administrator fills in values instead of recalling key names.
const TEMPLATES: Record<string, object> = {
  OIDC: { issuer: 'https://', client_id: '', client_secret: '', auto_link: 'email' },
  CUSTOM: { driver: 'urbansso', authorize_uri: 'https://', token_uri: 'https://', account_uri: 'https://', logout_uri: 'https://', client_id: '', client_secret: '', auto_link: 'pinfl' },
}

/** Ways to sign in: login and password, and outside providers (SSO). */
export function ProvidersPage() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [editing, setEditing] = useState<Draft | null>(null)
  const [jsonError, setJsonError] = useState(false)

  const list = useQuery({ queryKey: ['admin', 'providers'], queryFn: () => api.get<Provider[]>('/admin/auth-providers/') })
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['admin', 'providers'] })
    void qc.invalidateQueries({ queryKey: ['providers'] })
  }
  const save = useMutation({
    mutationFn: (d: Draft) => {
      const body: Record<string, unknown> = { displayName: cleanNames(d.displayName), enabled: d.enabled, sortOrder: d.sortOrder }
      if (d.type !== 'LOCAL') body.config = JSON.parse(d.configText)
      return d.id ? api.patch(`/admin/auth-providers/${d.id}`, body) : api.post('/admin/auth-providers/', { ...body, code: d.code, type: d.type })
    },
    onSuccess: () => {
      refresh()
      setEditing(null)
    },
  })
  const remove = useMutation({ mutationFn: (id: number) => api.del(`/admin/auth-providers/${id}`), onSuccess: refresh })

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!editing) return
    if (editing.type !== 'LOCAL') {
      try {
        JSON.parse(editing.configText)
      } catch {
        setJsonError(true)
        return
      }
    }
    setJsonError(false)
    save.mutate(editing)
  }
  const open = (d: Draft) => {
    setJsonError(false)
    save.reset()
    setEditing(d)
  }
  const pretty = (o: object) => JSON.stringify(o, null, 2)

  return (
    <Card
      title={t('admin.section.providers')}
      actions={
        <Button variant="primary" onClick={() => open({ code: '', type: 'OIDC', displayName: {}, configText: pretty(TEMPLATES.OIDC!), enabled: true, sortOrder: 10 })}>
          {t('admin.add')}
        </Button>
      }
    >
      <QueryState loading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} />
      <ErrorNote error={remove.error} />
      {!!list.data?.length && (
        <div className="overflow-x-auto">
          <table className="grid-table">
            <thead>
              <tr>
                <th>{t('admin.code')}</th>
                <th>{t('admin.prov.displayName')}</th>
                <th>{t('admin.prov.type')}</th>
                <th>{t('admin.prov.callback')}</th>
                <th>{t('admin.state')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {list.data.map((p) => (
                <tr key={p.id}>
                  <td className="font-medium">{p.code}</td>
                  <td>{p.displayName[i18n.language] ?? p.displayName.uz}</td>
                  <td>{p.type}</td>
                  <td className="text-xs break-all text-muted">{p.callbackUrl}</td>
                  <td>
                    <ActivePill active={p.enabled} />
                  </td>
                  <td>
                    <div className="flex gap-3">
                      <Button variant="link" onClick={() => open({ ...p, configText: pretty(p.config) })}>
                        {t('admin.edit')}
                      </Button>
                      {p.type !== 'LOCAL' && (
                        <Button variant="link" disabled={remove.isPending} onClick={() => window.confirm(t('admin.confirmDelete')) && remove.mutate(p.id)}>
                          {t('admin.delete')}
                        </Button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {editing && (
        <Modal title={`${t('admin.section.providers')} — ${editing.id ? editing.code : t('admin.add')}`} onClose={() => setEditing(null)}>
          <form onSubmit={submit} className="flex flex-col gap-3">
            <div className="grid gap-2 md:grid-cols-2">
              <Field label={t('admin.code')}>
                <input className={inputClass} value={editing.code} disabled={!!editing.id} required pattern="[a-z][a-z0-9-]+" onChange={(e) => setEditing({ ...editing, code: e.target.value })} />
              </Field>
              <Field label={t('admin.prov.type')}>
                <select
                  className={inputClass}
                  value={editing.type}
                  disabled={!!editing.id}
                  onChange={(e) => setEditing({ ...editing, type: e.target.value as Draft['type'], configText: pretty(TEMPLATES[e.target.value] ?? {}) })}
                >
                  {(editing.id ? [editing.type] : ['OIDC', 'CUSTOM']).map((ty) => (
                    <option key={ty} value={ty}>
                      {ty}
                    </option>
                  ))}
                </select>
              </Field>
            </div>
            <NameFields label={t('admin.prov.displayName')} value={editing.displayName} onChange={(displayName) => setEditing({ ...editing, displayName })} />
            {editing.type !== 'LOCAL' && (
              <Field label={t('admin.prov.config')}>
                <textarea className={textareaClass + ' min-h-52 font-mono text-xs'} spellCheck={false} value={editing.configText} onChange={(e) => setEditing({ ...editing, configText: e.target.value })} />
                <span className="text-xs text-muted">{t('admin.prov.secretHint')}</span>
              </Field>
            )}
            {editing.callbackUrl && (
              <Field label={t('admin.prov.callback')}>
                <input className={inputClass} readOnly value={editing.callbackUrl} onFocus={(e) => e.target.select()} />
              </Field>
            )}
            <Check label={t('admin.prov.enabled')} checked={editing.enabled} onChange={(enabled) => setEditing({ ...editing, enabled })} />
            {jsonError && <p className="rounded-control bg-bad-bg px-3 py-2 text-sm text-bad">{t('admin.prov.badJson')}</p>}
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
