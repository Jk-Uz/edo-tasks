import clsx from 'clsx'
import { type ClipboardEvent, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ApiError, uploadFile } from '@/api/client'
import type { FileRef } from '@/api/types'

import { Icon, type IconName } from './icons'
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
      wide
      title={name}
      onClose={onClose}
      footer={
        <>
          <a href={fileUrl(id)} className="btn">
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

/** Files, each shown once (the prototype's `.files` chips): an image as a thumbnail with its
 *  name (click for a larger view), any other file as a download link. A file still being
 *  scanned is shown but cannot be opened yet. */
export function FileLinks({ files, onRemove }: { files: FileRef[]; onRemove?: (f: FileRef) => void }) {
  const { t } = useTranslation()
  const [preview, setPreview] = useState<FileRef | null>(null)
  if (files.length === 0) return null
  const remove = (f: FileRef) =>
    onRemove &&
    !f.withdrawn && (
      <button type="button" className="fx" aria-label={`${t('files.remove')}: ${f.name}`} title={t('files.remove')} onClick={() => onRemove(f)}>
        ×
      </button>
    )
  return (
    <>
      <ul className="files">
        {files.map((f) => {
          const open = isReady(f)
          if (isImage(f) && open) {
            return (
              <li key={f.id} className="flex-col items-stretch">
                <button type="button" className="block overflow-hidden rounded-lg hover:opacity-90" title={f.name} onClick={() => setPreview(f)}>
                  <img src={fileUrl(f.id)} alt={f.name} className="h-24 w-36 object-cover" loading="lazy" />
                </button>
                <span className="flex max-w-36 items-center gap-1">
                  <a href={fileUrl(f.id)} className="lnk min-w-0 flex-1 truncate" title={f.name}>
                    {f.name}
                  </a>
                  {remove(f)}
                </span>
              </li>
            )
          }
          return (
            <li key={f.id} className={clsx(f.withdrawn && 'opacity-60')}>
              <Icon name="clip" />
              {open ? (
                // A plain link: the browser downloads with the session cookie.
                <a href={fileUrl(f.id)} className="lnk">
                  {f.name}
                </a>
              ) : (
                <span className={clsx(f.withdrawn && 'line-through')}>{f.name}</span>
              )}
              <span className="small muted">{formatSize(f.size)}</span>
              {!f.withdrawn && !open && <span className="small t-warn">· {t('files.pending')}</span>}
              {f.withdrawn && <span className="small t-bad">· {t('files.withdrawn')}</span>}
              {remove(f)}
            </li>
          )
        })}
      </ul>
      {preview && <ImagePreview id={preview.id} name={preview.name} onClose={() => setPreview(null)} />}
    </>
  )
}

const tileIcon = (f: FileRef): IconName => (/\.pdf$/i.test(f.name) || f.contentType === 'application/pdf' ? 'pdf' : /\.(xlsx?|csv|ods)$/i.test(f.name) ? 'excel' : 'file')

/** Files as the task card's tiles (the prototype's `.tv-file`): icon, name and size. Put them
 *  in a `.tv-fgrid` (two columns) or `.tv-rfiles` (a wrapping row); the tiles take their look
 *  from inside `.tv`. An image opens a larger view; a file still being scanned or withdrawn
 *  is shown but cannot be opened. */
export function FileTiles({ files, onRemove, className = 'tv-fgrid' }: { files: FileRef[]; onRemove?: (f: FileRef) => void; className?: string }) {
  const { t } = useTranslation()
  const [preview, setPreview] = useState<FileRef | null>(null)
  if (files.length === 0) return null
  return (
    <>
      <div className={className}>
        {files.map((f) => {
          const open = isReady(f)
          const removable = onRemove && !f.withdrawn
          const image = isImage(f) && open
          const icon = (
            <span className="tv-fi">
              {image ? <img src={fileUrl(f.id)} alt="" className="h-full w-full rounded-[10px] object-cover" loading="lazy" /> : <Icon name={tileIcon(f)} />}
            </span>
          )
          const text = (
            <span className="tv-ft">
              <b className={clsx(f.withdrawn && 'line-through')}>{f.name}</b>
              <small>
                {formatSize(f.size)}
                {!f.withdrawn && !open && <span className="t-warn"> · {t('files.pending')}</span>}
                {f.withdrawn && <span className="t-bad"> · {t('files.withdrawn')}</span>}
              </small>
            </span>
          )
          // A tile with a remove button cannot itself be a link: the name is the link then.
          if (removable || !open)
            return (
              <div key={f.id} className={clsx('tv-file', f.withdrawn && 'opacity-60')} title={f.name}>
                {icon}
                {open ? (
                  image ? (
                    <button type="button" className="tv-ft cursor-pointer border-0 bg-transparent p-0 text-left" onClick={() => setPreview(f)}>
                      <b>{f.name}</b>
                      <small>{formatSize(f.size)}</small>
                    </button>
                  ) : (
                    <a href={fileUrl(f.id)} className="tv-ft text-inherit no-underline">
                      <b>{f.name}</b>
                      <small>{formatSize(f.size)}</small>
                    </a>
                  )
                ) : (
                  text
                )}
                {removable && (
                  <button type="button" className="ml-auto flex-none cursor-pointer border-0 bg-transparent px-1 text-lg leading-none text-[#6b7892] hover:text-[#bf2e33]" aria-label={`${t('files.remove')}: ${f.name}`} title={t('files.remove')} onClick={() => onRemove(f)}>
                    ×
                  </button>
                )}
              </div>
            )
          if (image)
            return (
              <button key={f.id} type="button" className="tv-file cursor-pointer" title={f.name} onClick={() => setPreview(f)}>
                {icon}
                {text}
              </button>
            )
          return (
            // A plain link: the browser downloads with the session cookie.
            <a key={f.id} href={fileUrl(f.id)} className="tv-file" title={f.name}>
              {icon}
              {text}
            </a>
          )
        })}
      </div>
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
          <Icon name="clip" />
          {t('files.attach')}
        </Button>
        {uploads.busy > 0 && <span className="sm muted">{t('files.uploading')}</span>}
      </div>
      <FileLinks files={files.filter((f) => !hidden.includes(f.id))} onRemove={(f) => onChange(files.filter((x) => x.id !== f.id))} />
      {uploads.errors.map((e) => (
        <p key={e} className="note bad" role="alert">
          {e}
        </p>
      ))}
    </div>
  )
}
