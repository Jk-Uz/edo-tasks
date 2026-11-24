import clsx from 'clsx'
import { type ClipboardEvent, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ApiError, uploadFile } from '@/api/client'
import type { FileRef } from '@/api/types'

import { Button, Modal, errorText } from './ui'

export function formatSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(0)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

export const fileUrl = (id: number) => `/api/v1/files/${id}/download`
export const isImage = (f: FileRef) => f.contentType.startsWith('image/')
const isReady = (f: FileRef) => (f.scanStatus === 'CLEAN' || f.scanStatus === 'SKIPPED') && !f.withdrawn

/** A larger view of one image, with a download button. */
export function ImagePreview({ id, name, onClose }: { id: number; name: string; onClose: () => void }) {
  const { t } = useTranslation()
  return (
    <Modal
      title={name}
      onClose={onClose}
      footer={
        <>
          <a href={fileUrl(id)} className="inline-flex h-8 items-center rounded-control border border-line bg-white px-3 text-sm hover:border-primary hover:text-primary">
            {t('files.download')}
          </a>
          <Button variant="primary" onClick={onClose}>
            {t('app.close')}
          </Button>
        </>
      }
    >
      <img src={fileUrl(id)} alt={name} className="mx-auto max-h-[70vh] w-auto" />
    </Modal>
  )
}

/** Files, each shown once: an image as a thumbnail with its name (click for a larger view),
 *  any other file as a download link. A file still being scanned is shown but cannot be
 *  opened yet. */
export function FileLinks({ files, onRemove }: { files: FileRef[]; onRemove?: (f: FileRef) => void }) {
  const { t } = useTranslation()
  const [preview, setPreview] = useState<FileRef | null>(null)
  if (files.length === 0) return null
  const remove = (f: FileRef) =>
    onRemove &&
    !f.withdrawn && (
      <button type="button" className="ml-1 text-muted hover:text-bad" aria-label={`${t('files.remove')}: ${f.name}`} onClick={() => onRemove(f)}>
        ×
      </button>
    )
  return (
    <>
      <ul className="flex flex-wrap items-end gap-2">
        {files.map((f) => {
          const open = isReady(f)
          if (isImage(f) && open) {
            return (
              <li key={f.id} className="flex w-40 flex-col overflow-hidden rounded-control border border-line bg-white text-sm">
                <button type="button" className="block bg-chip hover:opacity-90" title={f.name} onClick={() => setPreview(f)}>
                  <img src={fileUrl(f.id)} alt={f.name} className="h-24 w-full object-cover" loading="lazy" />
                </button>
                <span className="flex items-center gap-1 px-2 py-1">
                  <a href={fileUrl(f.id)} className="min-w-0 flex-1 truncate text-accent hover:underline" title={f.name}>
                    {f.name}
                  </a>
                  {remove(f)}
                </span>
              </li>
            )
          }
          return (
            <li key={f.id} className={clsx('flex items-center gap-1.5 rounded-control border border-line bg-white px-2 py-1 text-sm', f.withdrawn && 'opacity-60')}>
              <span aria-hidden>📎</span>
              {open ? (
                // A plain link: the browser downloads with the session cookie.
                <a href={fileUrl(f.id)} className="text-accent hover:underline">
                  {f.name}
                </a>
              ) : (
                <span className={clsx(f.withdrawn && 'line-through')}>{f.name}</span>
              )}
              <span className="text-xs text-muted">{formatSize(f.size)}</span>
              {!f.withdrawn && !open && <span className="text-xs text-warn">· {t('files.pending')}</span>}
              {f.withdrawn && <span className="text-xs text-bad">· {t('files.withdrawn')}</span>}
              {remove(f)}
            </li>
          )
        })}
      </ul>
      {preview && <ImagePreview id={preview.id} name={preview.name} onClose={() => setPreview(null)} />}
    </>
  )
}

/** Clipboard images, renamed: a screenshot arrives as "image.png". */
export function pastedImages(e: ClipboardEvent, prefix: string): File[] {
  const images = [...e.clipboardData.files].filter((f) => f.type.startsWith('image/'))
  const d = new Date()
  const two = (n: number) => String(n).padStart(2, '0')
  const stamp = `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())} ${two(d.getHours())}-${two(d.getMinutes())}-${two(d.getSeconds())}`
  return images.map((f, i) => {
    const ext = f.type === 'image/jpeg' ? 'jpg' : (f.type.split('/')[1] ?? 'png')
    return new File([f], `${prefix} ${stamp}${images.length > 1 ? `-${i + 1}` : ''}.${ext}`, { type: f.type })
  })
}

/** Uploads chosen or pasted files one by one, so the backend's checks (type, size, virus)
 *  answer before the form is sent; the form then sends only the ids. */
export function useUploads(files: FileRef[], onChange: (files: FileRef[]) => void) {
  const { t } = useTranslation()
  const [busy, setBusy] = useState(0)
  const [errors, setErrors] = useState<string[]>([])
  const add = async (chosen: File[]): Promise<FileRef[]> => {
    if (chosen.length === 0) return []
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
    return added
  }

  /** For a plain text field's onPaste: images in the clipboard become attached files; text
   *  is pasted as usual. */
  const onPaste = (e: ClipboardEvent) => {
    const images = pastedImages(e, t('files.pasted'))
    if (images.length === 0) return
    if (!e.clipboardData.getData('text/plain')) e.preventDefault()
    void add(images)
  }
  return { add, onPaste, busy, errors }
}

export type Uploads = ReturnType<typeof useUploads>

/** The attach button with the files chosen so far. Pass `uploads` to share them with a text
 *  field that takes pasted images, and `hidden` for files shown elsewhere (images placed in
 *  the text). */
export function FilePicker({ files, onChange, uploads: shared, hidden = [] }: { files: FileRef[]; onChange: (files: FileRef[]) => void; uploads?: Uploads; hidden?: number[] }) {
  const { t } = useTranslation()
  const input = useRef<HTMLInputElement>(null)
  const own = useUploads(files, onChange)
  const uploads = shared ?? own

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-2">
        <input
          ref={input}
          type="file"
          multiple
          className="hidden"
          onChange={(e) => {
            void uploads.add([...(e.target.files ?? [])])
            e.target.value = ''
          }}
        />
        <Button onClick={() => input.current?.click()} disabled={uploads.busy > 0}>
          📎 {t('files.attach')}
        </Button>
        {uploads.busy > 0 && <span className="text-sm text-muted">{t('files.uploading')}</span>}
      </div>
      <FileLinks files={files.filter((f) => !hidden.includes(f.id))} onRemove={(f) => onChange(files.filter((x) => x.id !== f.id))} />
      {uploads.errors.map((e) => (
        <p key={e} className="rounded-control bg-bad-bg px-3 py-1.5 text-sm text-bad" role="alert">
          {e}
        </p>
      ))}
    </div>
  )
}
