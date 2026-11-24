import clsx from 'clsx'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ApiError, uploadFile } from '@/api/client'
import type { FileRef } from '@/api/types'

import { Button, errorText } from './ui'

export function formatSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(0)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

/** Files as download links. A file still being scanned is shown but cannot be opened yet. */
export function FileLinks({ files, onRemove }: { files: FileRef[]; onRemove?: (f: FileRef) => void }) {
  const { t } = useTranslation()
  if (files.length === 0) return null
  return (
    <ul className="flex flex-wrap gap-2">
      {files.map((f) => {
        const ready = f.scanStatus === 'CLEAN' || f.scanStatus === 'SKIPPED'
        return (
          <li key={f.id} className={clsx('flex items-center gap-1.5 rounded-control border border-line bg-white px-2 py-1 text-sm', f.withdrawn && 'opacity-60')}>
            <span aria-hidden>📎</span>
            {ready && !f.withdrawn ? (
              // A plain link: the browser downloads with the session cookie.
              <a href={`/api/v1/files/${f.id}/download`} className="text-accent hover:underline">
                {f.name}
              </a>
            ) : (
              <span className={clsx(f.withdrawn && 'line-through')}>{f.name}</span>
            )}
            <span className="text-xs text-muted">{formatSize(f.size)}</span>
            {!ready && <span className="text-xs text-warn">· {t('files.pending')}</span>}
            {f.withdrawn && <span className="text-xs text-bad">· {t('files.withdrawn')}</span>}
            {onRemove && !f.withdrawn && (
              <button type="button" className="ml-1 text-muted hover:text-bad" aria-label={`${t('files.remove')}: ${f.name}`} onClick={() => onRemove(f)}>
                ×
              </button>
            )}
          </li>
        )
      })}
    </ul>
  )
}

/** Chooses files and uploads each at once, so the backend's checks (type, size, virus) answer
 *  before the form is sent. The form then sends only the ids. */
export function FilePicker({ files, onChange }: { files: FileRef[]; onChange: (files: FileRef[]) => void }) {
  const { t } = useTranslation()
  const input = useRef<HTMLInputElement>(null)
  const [busy, setBusy] = useState(0)
  const [errors, setErrors] = useState<string[]>([])

  const pick = async (list: FileList | null) => {
    if (!list?.length) return
    const chosen = [...list]
    setErrors([])
    setBusy((n) => n + chosen.length)
    const added: FileRef[] = []
    const failed: string[] = []
    for (const f of chosen) {
      try {
        added.push(await uploadFile('/files', f))
      } catch (e) {
        failed.push(`${f.name}: ${errorText(e, t('app.error'))}`)
        if (e instanceof ApiError && e.code === 'AUTH-NO-SESSION') break
      } finally {
        setBusy((n) => n - 1)
      }
    }
    onChange([...files, ...added])
    setErrors(failed)
    if (input.current) input.current.value = ''
  }

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-2">
        <input ref={input} type="file" multiple className="hidden" onChange={(e) => void pick(e.target.files)} />
        <Button onClick={() => input.current?.click()} disabled={busy > 0}>
          📎 {t('files.attach')}
        </Button>
        {busy > 0 && <span className="text-sm text-muted">{t('files.uploading')}</span>}
      </div>
      <FileLinks files={files} onRemove={(f) => onChange(files.filter((x) => x.id !== f.id))} />
      {errors.map((e) => (
        <p key={e} className="rounded-control bg-bad-bg px-3 py-1.5 text-sm text-bad" role="alert">
          {e}
        </p>
      ))}
    </div>
  )
}
