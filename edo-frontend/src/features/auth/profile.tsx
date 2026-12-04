import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api } from '@/api/client'
import { Button, Card, ErrorNote, PageHead, Pill, QueryState } from '@/components/ui'

import { LanguageSwitcher, useMe } from './auth'

type TelegramStatus = { available: boolean; linked: boolean }

/** A person's own settings: interface language and Telegram notifications. */
export function ProfilePage() {
  const { t } = useTranslation()
  const me = useMe()
  if (!me.data) return <QueryState loading={me.isLoading} error={me.error} />
  const roles = [...new Set(me.data.roles.map((r) => r.role))]
  return (
    <div className="stack">
      <PageHead title={t('profile.title')} sub={t('profile.subtitle')} img="list" />
      <div className="stack max-w-3xl">
      <Card title={t('profile.title')}>
        <p className="text-lg font-semibold text-ink">{me.data.fullName}</p>
        <p className="muted">{me.data.login}</p>
        <div className="row mt-3">
          <span className="sm muted">{t('profile.roles')}:</span>
          {roles.map((r) => (
            <Pill key={r} tone="info">
              {t(`role.${r}`)}
            </Pill>
          ))}
        </div>
      </Card>
      <Card title={t('profile.language')}>
        <div className="row gap-3">
          <LanguageSwitcher />
          <span className="sm muted">{t('profile.languageNote')}</span>
        </div>
      </Card>
      <TelegramCard />
      </div>
    </div>
  )
}

function TelegramCard() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [link, setLink] = useState<string | null>(null)
  // While a link is out, look every few seconds whether the person pressed Start in the bot.
  const status = useQuery({
    queryKey: ['telegram'],
    queryFn: () => api.get<TelegramStatus>('/me/telegram/'),
    refetchInterval: (q) => (link && !q.state.data?.linked ? 4000 : false),
  })
  const makeLink = useMutation({
    mutationFn: () => api.post<{ url: string }>('/me/telegram/link'),
    onSuccess: (r) => setLink(r.url),
  })
  const unlink = useMutation({
    mutationFn: () => api.del('/me/telegram/'),
    onSuccess: () => {
      setLink(null)
      void qc.invalidateQueries({ queryKey: ['telegram'] })
    },
  })

  const s = status.data
  return (
    <Card title={t('profile.tg.title')}>
      <QueryState loading={status.isLoading} error={status.error} />
      {s && !s.available && <p className="muted">{t('profile.tg.notAvailable')}</p>}
      {s?.available && s.linked && (
        <div className="row gap-3">
          <Pill tone="ok">✓</Pill>
          <span>{t('profile.tg.linked')}</span>
          <Button className="ml-auto" disabled={unlink.isPending} onClick={() => window.confirm(t('profile.tg.confirmUnlink')) && unlink.mutate()}>
            {t('profile.tg.unlink')}
          </Button>
        </div>
      )}
      {s?.available && !s.linked && (
        <div className="flex flex-col gap-3">
          <p className="muted">{t('profile.tg.notLinked')}</p>
          {!link ? (
            <div>
              <Button variant="primary" disabled={makeLink.isPending} onClick={() => makeLink.mutate()}>
                {t('profile.tg.link')}
              </Button>
            </div>
          ) : (
            <>
              <div className="row gap-3">
                <a href={link} target="_blank" rel="noopener noreferrer" className="btn primary">
                  {t('profile.tg.open')}
                </a>
                <span className="sm muted">{t('profile.tg.waiting')}</span>
              </div>
              <p className="sm muted">{t('profile.tg.hint')}</p>
            </>
          )}
        </div>
      )}
      <div className="mt-2 empty:hidden">
        <ErrorNote error={makeLink.error ?? unlink.error} />
      </div>
    </Card>
  )
}
