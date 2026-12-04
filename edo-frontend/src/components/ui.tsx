// Small building blocks shared by every screen. They draw the prototype's design system
// (styles/urban.css): the class names here are the prototype's own.
import clsx from 'clsx'
import { type ButtonHTMLAttributes, type ReactNode, useEffect } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'

import { ApiError } from '@/api/client'
import headHome from '@/assets/urban/head-img-home.svg'
import headList from '@/assets/urban/head-img-list.svg'
import headTask from '@/assets/urban/head-img-task.svg'

import { Arrow, Icon, type IconName } from './icons'

export function Button({
  variant = 'default',
  className,
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: 'default' | 'primary' | 'danger' | 'link' }) {
  return (
    <button
      type="button"
      {...props}
      className={clsx(variant === 'link' ? 'lnk' : ['btn', variant === 'primary' && 'primary', variant === 'danger' && 'danger'], className)}
    />
  )
}

export function Card({ title, actions, children, className }: { title?: ReactNode; actions?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section className={clsx('card', className)}>
      {(title || actions) && (
        <div className="hd">
          <h2>{title}</h2>
          <div className="acts">{actions}</div>
        </div>
      )}
      {children}
    </section>
  )
}

const HEAD_IMG = { home: headHome, list: headList, task: headTask } as const

/** The heading of a page: blue bar, picture, title and a line under it; actions on the right. */
export function PageHead({
  title,
  sub,
  img = 'list',
  actions,
  tags,
}: {
  title: ReactNode
  sub?: ReactNode
  img?: keyof typeof HEAD_IMG
  actions?: ReactNode
  tags?: ReactNode
}) {
  return (
    <header className="ph">
      <div className="ph-l">
        <span className="ph-bar" aria-hidden="true" />
        <span className="ph-ic">
          <img src={HEAD_IMG[img]} alt="" aria-hidden="true" />
        </span>
        <div className="ph-t">
          <div className="ph-h">
            <h1>{title}</h1>
            {tags}
          </div>
          {sub && <p>{sub}</p>}
        </div>
      </div>
      {actions && <div className="ph-acts">{actions}</div>}
    </header>
  )
}

/** «Назад» and the trail back to a list: Поручения → IF-2026-0012. */
export function Crumbs({ to, label, current }: { to: string; label: ReactNode; current: ReactNode }) {
  const { t } = useTranslation()
  return (
    <div className="crumbs">
      <Link to={to} className="back">
        <Arrow dir="l" />
        <span>{t('app.back')}</span>
      </Link>
      <nav aria-label={t('app.breadcrumbs')}>
        <Link to={to}>{label}</Link>
        <Arrow dir="r" />
        <span aria-current="page">{current}</span>
      </nav>
    </div>
  )
}

const tones = { neutral: '', info: 'info', ok: 'ok', warn: 'warn', bad: 'bad' } as const

export function Pill({ tone = 'neutral', children }: { tone?: keyof typeof tones; children: ReactNode }) {
  return <span className={clsx('pill', tones[tone])}>{children}</span>
}

export function Field({ label, children, className }: { label: ReactNode; children: ReactNode; className?: string }) {
  return (
    <label className={clsx('field', className)}>
      <span>{label}</span>
      {children}
    </label>
  )
}

export const inputClass = 'inp'
export const textareaClass = 'inp'

/** The icon a filter carries, by what it filters (as in the prototype). */
export type FilterIcon = IconName

/** A filter in the prototype's dropdown: icon on the left; empty, it shows its name in grey;
 *  chosen, the value in blue and a «×» that clears it. With `all` false there is no empty
 *  choice, and each option reads «Name: value». */
export function FilterSelect({
  label,
  value,
  onChange,
  options,
  all = true,
  icon = 'filter',
  className,
}: {
  label: string
  value: string
  onChange: (value: string) => void
  options: { value: string | number; label: string }[] | undefined
  all?: boolean
  icon?: FilterIcon
  className?: string
}) {
  const { t } = useTranslation()
  const on = !all || value !== ''
  return (
    <span className={clsx('dd', on && 'on', className)}>
      <Icon name={icon} className="dd-i" />
      <select aria-label={label} title={label} value={value} onChange={(e) => onChange(e.target.value)}>
        {all && <option value="">{label}</option>}
        {options?.map((o) => (
          <option key={o.value} value={o.value}>
            {all ? o.label : `${label}: ${o.label}`}
          </option>
        ))}
      </select>
      {all && value !== '' ? (
        <button type="button" className="dd-x" aria-label={`${t('app.clear')}: ${label}`} title={`${t('app.clear')}: ${label}`} onClick={() => onChange('')}>
          ×
        </button>
      ) : (
        <Icon name="down" className="dd-c" />
      )}
    </span>
  )
}

/** What to show while a request is running, failed, or returned nothing. A refusal or a
 *  missing record will not change on a retry, so it offers the way back instead. */
export function QueryState({ loading, error, empty, onRetry }: { loading: boolean; error: unknown; empty?: boolean; onRetry?: () => void }) {
  const { t } = useTranslation()
  if (loading) return <p className="muted p-4">{t('app.loading')}</p>
  if (error) {
    const final = error instanceof ApiError && error.status >= 400 && error.status < 500
    return (
      <div className="note bad flex flex-wrap items-center gap-3" role="alert">
        <span>{errorText(error, t('app.error'))}</span>
        {final ? (
          <Button onClick={() => (window.history.length > 1 ? window.history.back() : window.location.assign('/'))}>← {t('app.back')}</Button>
        ) : (
          onRetry && <Button onClick={onRetry}>{t('app.retry')}</Button>
        )}
      </div>
    )
  }
  if (empty) return <p className="muted p-4">{t('app.empty')}</p>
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
    <p className="note bad" role="alert">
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
  useEffect(() => {
    // The page under a dialog does not scroll.
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = prev
    }
  }, [])
  if (large) {
    return createPortal(
      <div className="overlay">
        <div className="bigbox" role="dialog" aria-modal="true">
          {title && <h2 className="mb-4">{title}</h2>}
          {children}
          {footer && <div className="ft mt-5 flex justify-end gap-2">{footer}</div>}
        </div>
      </div>,
      document.body,
    )
  }
  return createPortal(
    <div className="mdl flex" onMouseDown={onClose}>
      <div className={clsx('box tvm', wide && 'wide')} role="dialog" aria-modal="true" onMouseDown={(e) => e.stopPropagation()}>
        {title && <h3>{title}</h3>}
        <div className="bd">{children}</div>
        {footer && <div className="ft">{footer}</div>}
      </div>
    </div>,
    document.body,
  )
}

/** Pages: «Всего», arrows and page numbers with gaps; optionally the rows-per-page choice. */
export function Pager({
  page,
  size,
  total,
  onPage,
  onSize,
  lead,
}: {
  page: number
  size: number
  total: number
  onPage: (p: number) => void
  onSize?: (size: number) => void
  lead?: ReactNode
}) {
  const { t } = useTranslation()
  const pages = Math.max(1, Math.ceil(total / size))
  const nums: (number | '…')[] = []
  if (pages <= 7) for (let i = 0; i < pages; i++) nums.push(i)
  else {
    const keep = new Set([0, pages - 1, page - 1, page, page + 1])
    if (page <= 2) [1, 2, 3].forEach((i) => keep.add(i))
    if (page >= pages - 3) [pages - 4, pages - 3, pages - 2].forEach((i) => keep.add(i))
    const arr = [...keep].filter((i) => i >= 0 && i < pages).sort((a, b) => a - b)
    arr.forEach((v, i) => {
      if (i && v - (arr[i - 1] ?? v) > 1) nums.push('…')
      nums.push(v)
    })
  }
  return (
    <div className="pgr">
      {onSize && (
        <label className="pgr-size">
          <span>{t('app.perPage')}</span>
          <select aria-label={t('app.perPage')} value={size} onChange={(e) => onSize(Number(e.target.value))}>
            {[10, 20, 50, 100].map((n) => (
              <option key={n}>{n}</option>
            ))}
          </select>
        </label>
      )}
      {lead}
      <span className="pgr-total">{t('app.total', { count: total })}</span>
      <nav className="pgr-nav" aria-label={t('app.pages')}>
        <button type="button" className="pgr-arr" aria-label={t('app.prev')} disabled={page <= 0} onClick={() => onPage(page - 1)}>
          <Icon name="left" />
        </button>
        {nums.map((n, i) =>
          n === '…' ? (
            <span key={`gap${i}`} className="pgr-gap">
              …
            </span>
          ) : (
            <button key={n} type="button" className="pgr-n" aria-current={n === page ? 'page' : undefined} onClick={() => onPage(n)}>
              {n + 1}
            </button>
          ),
        )}
        <button type="button" className="pgr-arr" aria-label={t('app.next')} disabled={page + 1 >= pages} onClick={() => onPage(page + 1)}>
          <Icon name="right" />
        </button>
      </nav>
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
