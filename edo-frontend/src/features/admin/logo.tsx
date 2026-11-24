import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { api, uploadFile } from '@/api/client'
import { Button, Card, ErrorNote } from '@/components/ui'

/** The installation's logo, shown in the header and on the login page. */
export function LogoCard() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const input = useRef<HTMLInputElement>(null)
  const branding = useQuery({ queryKey: ['branding', i18n.language], queryFn: () => api.get<{ logoUrl?: string }>('/public/branding') })
  const refresh = () => void qc.invalidateQueries({ queryKey: ['branding'] })
  const upload = useMutation({ mutationFn: (f: File) => uploadFile('/settings/branding/logo', f), onSuccess: refresh })
  const remove = useMutation({ mutationFn: () => api.del('/settings/branding/logo'), onSuccess: refresh })
  const logo = branding.data?.logoUrl

  return (
    <Card title={t('admin.logo.title')}>
      <div className="flex flex-wrap items-center gap-4">
        <div className="flex h-16 w-40 items-center justify-center rounded-control border border-dashed border-line bg-page">
          {logo ? <img src={logo} alt={t('admin.logo.title')} className="max-h-14 max-w-36 object-contain" /> : <span className="text-xs text-muted">{t('admin.logo.none')}</span>}
        </div>
        <input
          ref={input}
          type="file"
          accept=".png,.jpg,.jpeg,.webp"
          className="hidden"
          onChange={(e) => {
            const f = e.target.files?.[0]
            if (f) upload.mutate(f)
            e.target.value = ''
          }}
        />
        <Button variant="primary" disabled={upload.isPending} onClick={() => input.current?.click()}>
          {t('admin.logo.upload')}
        </Button>
        {logo && (
          <Button disabled={remove.isPending} onClick={() => remove.mutate()}>
            {t('admin.logo.remove')}
          </Button>
        )}
        <span className="text-xs text-muted">{t('admin.logo.hint')}</span>
      </div>
      <div className="mt-2 empty:hidden">
        <ErrorNote error={upload.error ?? remove.error} />
      </div>
    </Card>
  )
}
