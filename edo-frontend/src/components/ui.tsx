// Small building blocks shared by every screen.
import clsx from 'clsx'
import { type ButtonHTMLAttributes, type ReactNode, useEffect } from 'react'
import { useTranslation } from 'react-i18next'

import { ApiError } from '@/api/client'

export function Button({
  variant = 'default',
  className,
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: 'default' | 'primary' | 'danger' | 'link' }) {
  return (
    <button
      type="button"
      {...props}
      className={clsx(
        'inline-flex h-8 items-center justify-center gap-1 rounded-control px-3 text-sm whitespace-nowrap transition-colors disabled:cursor-not-allowed disabled:opacity-50',
        variant === 'default' && 'border border-line bg-white hover:border-primary hover:text-primary',
        variant === 'primary' && 'bg-primary-dark text-white hover:bg-primary',
        variant === 'danger' && 'border border-bad bg-white text-bad hover:bg-bad-bg',
        variant === 'link' && 'h-auto px-0 text-accent hover:underline',
        className,
      )}
    />
  )
}

export function Card({ title, actions, children, className }: { title?: ReactNode; actions?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section className={clsx('rounded-card bg-white p-4', className)}>
      {(title || actions) && (
        <header className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-base font-semibold">{title}</h2>
          <div className="flex flex-wrap gap-2">{actions}</div>
        </header>
      )}
      {children}
    </section>
  )
}

const tones = {
  neutral: 'bg-th-grey text-nav',
  info: 'bg-chip text-accent',
  ok: 'bg-ok-bg text-ok',
  warn: 'bg-warn-bg text-warn',
  bad: 'bg-bad-bg text-bad',
} as const

export function Pill({ tone = 'neutral', children }: { tone?: keyof typeof tones; children: ReactNode }) {
  return <span className={clsx('inline-block rounded-full px-2 py-0.5 text-xs font-medium whitespace-nowrap', tones[tone])}>{children}</span>
}

export function Field({ label, children, className }: { label: ReactNode; children: ReactNode; className?: string }) {
  return (
    <label className={clsx('flex flex-col gap-1 text-sm', className)}>
      <span className="text-muted">{label}</span>
      {children}
    </label>
  )
}

export const inputClass =
  'h-8 w-full rounded-control border border-line bg-white px-2 text-sm outline-none focus:border-primary disabled:bg-th-grey'
export const textareaClass =
  'min-h-24 w-full rounded-control border border-line bg-white p-2 text-sm outline-none focus:border-primary'

/** A filter whose caption stays in front of the choice, so a picked value still says what
 *  it filters. The first choice, "all", is the empty value unless `all` is false. */
export function FilterSelect({
  label,
  value,
  onChange,
  options,
  all = true,
  className,
}: {
  label: string
  value: string
  onChange: (value: string) => void
  options: { value: string | number; label: string }[] | undefined
  all?: boolean
  className?: string
}) {
  const { t } = useTranslation()
  return (
    <label className="flex items-center gap-1.5 text-sm">
      <span className="whitespace-nowrap text-muted">{label}</span>
      <select className={clsx(inputClass, 'w-auto max-w-60', className)} value={value} onChange={(e) => onChange(e.target.value)}>
        {all && <option value="">{t('app.all')}</option>}
        {options?.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    </label>
  )
}

/** What to show while a request is running, failed, or returned nothing. A refusal or a
 *  missing record will not change on a retry, so it offers the way back instead. */
export function QueryState({ loading, error, empty, onRetry }: { loading: boolean; error: unknown; empty?: boolean; onRetry?: () => void }) {
  const { t } = useTranslation()
  if (loading) return <p className="p-4 text-muted">{t('app.loading')}</p>
  if (error) {
    const final = error instanceof ApiError && error.status >= 400 && error.status < 500
    return (
      <div className="flex flex-wrap items-center gap-3 p-4 text-bad" role="alert">
        <span>{errorText(error, t('app.error'))}</span>
        {final ? (
          <Button onClick={() => (window.history.length > 1 ? window.history.back() : window.location.assign('/'))}>← {t('app.back')}</Button>
        ) : (
          onRetry && <Button onClick={onRetry}>{t('app.retry')}</Button>
        )}
      </div>
    )
  }
  if (empty) return <p className="p-4 text-muted">{t('app.empty')}</p>
  return null
}

/** The backend's message when there is one; a general one otherwise. */
export function errorText(error: unknown, fallback: string) {
  return error instanceof ApiError && error.message ? error.message : fallback
}

export function ErrorNote({ error }: { error: unknown }) {
  const { t } = useTranslation()
  if (!error) return null
  return (
    <p className="rounded-control bg-bad-bg px-3 py-2 text-sm text-bad" role="alert">
      {errorText(error, t('app.error'))}
    </p>
  )
}

/** `wide` is for dialogs where people write text (results, comments, reasons). `large` holds
 *  a whole form (the new task): wider, on the page colour so its cards stand out, and it
 *  closes only through the form's own buttons, so a stray click or Escape loses nothing. */
export function Modal({
  title,
  onClose,
  children,
  footer,
  wide,
  large,
}: {
  title?: ReactNode
  onClose: () => void
  children: ReactNode
  footer?: ReactNode
  wide?: boolean
  large?: boolean
}) {
  useEffect(() => {
    if (large) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose, large])
  return (
    <div className={clsx('fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-black/40 p-4', large ? 'pt-[3vh]' : 'pt-[10vh]')} onMouseDown={large ? undefined : onClose}>
      <div
        role="dialog"
        aria-modal="true"
        className={clsx('w-full rounded-card shadow-xl', large ? 'max-w-6xl bg-page p-4' : ['bg-white p-5', wide ? 'max-w-3xl' : 'max-w-lg'])}
        onMouseDown={(e) => e.stopPropagation()}
      >
        {title && <h3 className="mb-4 text-base font-semibold">{title}</h3>}
        <div className="flex flex-col gap-3">{children}</div>
        {footer && <div className="mt-5 flex justify-end gap-2">{footer}</div>}
      </div>
    </div>
  )
}

export function Pager({ page, size, total, onPage }: { page: number; size: number; total: number; onPage: (p: number) => void }) {
  const { t } = useTranslation()
  const pages = Math.max(1, Math.ceil(total / size))
  return (
    <div className="mt-3 flex flex-wrap items-center justify-between gap-2 text-sm text-muted">
      <span>{t('app.total', { count: total })}</span>
      <div className="flex items-center gap-2">
        <Button disabled={page <= 0} onClick={() => onPage(page - 1)}>
          {t('app.prev')}
        </Button>
        <span>{t('app.page', { page: page + 1, pages })}</span>
        <Button disabled={page + 1 >= pages} onClick={() => onPage(page + 1)}>
          {t('app.next')}
        </Button>
      </div>
    </div>
  )
}

/** dd.MM.yyyy, the date style used across the system (BR-073). */
export function formatDate(iso: string | null | undefined) {
  if (!iso) return ''
  const [y, m, d] = iso.slice(0, 10).split('-')
  return `${d}.${m}.${y}`
}

export function formatDateTime(iso: string) {
  const d = new Date(iso)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getDate())}.${p(d.getMonth() + 1)}.${d.getFullYear()} ${p(d.getHours())}:${p(d.getMinutes())}`
}
