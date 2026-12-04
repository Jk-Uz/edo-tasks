// Pieces shared by the administration screens.
import clsx from 'clsx'
import { type FormEvent, type ReactNode, useEffect, useId } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { NavLink, Navigate, Outlet } from 'react-router'

import { Button, ErrorNote, Field, Modal, PageHead, Pill, inputClass } from '@/components/ui'
import { hasRole, useMe } from '@/features/auth/auth'
import { LANGUAGES } from '@/i18n'

/** A name kept in the three interface languages; Uzbek Latin is required. */
export type Names = Record<string, string>

export function NameFields({ value, onChange, label }: { value: Names; onChange: (v: Names) => void; label: string }) {
  return (
    <div className="f3">
      {LANGUAGES.map((l) => (
        <Field key={l.code} label={`${label} — ${l.label}${l.code === 'uz' ? ' *' : ''}`}>
          <input className={inputClass} value={value[l.code] ?? ''} required={l.code === 'uz'} onChange={(e) => onChange({ ...value, [l.code]: e.target.value })} />
        </Field>
      ))}
    </div>
  )
}

/** Drops empty translations, so the backend falls back to Uzbek for them. */
export function cleanNames(n: Names): Names {
  return Object.fromEntries(Object.entries(n).filter(([, v]) => v.trim() !== ''))
}

export function ActivePill({ active }: { active: boolean }) {
  const { t } = useTranslation()
  return <Pill tone={active ? 'ok' : 'neutral'}>{t(active ? 'admin.active' : 'admin.inactive')}</Pill>
}

export function Check({ label, checked, onChange, className }: { label: ReactNode; checked: boolean; onChange: (v: boolean) => void; className?: string }) {
  return (
    <label className={clsx('check', className)}>
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  )
}

/** The prototype's underlined tabs inside a card. */
export function Tabs<T extends string>({ value, onChange, items }: { value: T; onChange: (v: T) => void; items: { key: T; label: string }[] }) {
  return (
    <div className="tabs" role="tablist">
      {items.map((i) => (
        <button key={i.key} type="button" role="tab" aria-selected={value === i.key} className={clsx(value === i.key && 'on')} onClick={() => onChange(i.key)}>
          {i.label}
        </button>
      ))}
    </div>
  )
}

/** A dialog holding a form: fields in the body, «Отмена» and the submit button in the footer. */
export function FormModal({
  title,
  onClose,
  onSubmit,
  pending,
  error,
  submitLabel,
  children,
}: {
  title: ReactNode
  onClose: () => void
  onSubmit: () => void
  pending?: boolean
  error?: unknown
  submitLabel?: ReactNode
  children: ReactNode
}) {
  const { t } = useTranslation()
  const id = useId()
  const submit = (e: FormEvent) => {
    e.preventDefault()
    onSubmit()
  }
  return (
    <Modal
      title={title}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{t('app.cancel')}</Button>
          <Button type="submit" form={id} variant="primary" disabled={pending}>
            {submitLabel ?? t('app.save')}
          </Button>
        </>
      }
    >
      {/* The form's fields take part in the dialog body's own layout. */}
      <form id={id} onSubmit={submit} className="contents">
        {children}
        <ErrorNote error={error} />
      </form>
    </Modal>
  )
}

/** A confirmation in its own layer (prototype `ask`/`askDel`): the browser's confirm() replaced.
 *  For a dangerous action the first focus is on «Отмена». */
export function Ask({
  title,
  text,
  okText,
  danger,
  onOk,
  onClose,
}: {
  title: ReactNode
  text?: ReactNode
  okText?: ReactNode
  danger?: boolean
  onOk: () => void
  onClose: () => void
}) {
  const { t } = useTranslation()
  const titleId = useId()
  const textId = useId()
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      e.preventDefault()
      e.stopPropagation()
      onClose()
    }
    document.addEventListener('keydown', onKey, true)
    return () => document.removeEventListener('keydown', onKey, true)
  }, [onClose])
  return createPortal(
    <div className="mdl-ask flex" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <form
        className="box tvm"
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={text ? textId : undefined}
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          onClose()
          onOk()
        }}
      >
        <h3 id={titleId}>{title}</h3>
        <div className="bd">{text && <p id={textId}>{text}</p>}</div>
        <div className="ft">
          <Button autoFocus={danger} onClick={onClose}>
            {t('app.cancel')}
          </Button>
          <Button type="submit" autoFocus={!danger} variant={danger ? 'danger' : 'primary'}>
            {okText ?? t('app.confirm')}
          </Button>
        </div>
      </form>
    </div>,
    document.body,
  )
}

const sections = ['references', 'custom-fields', 'structure', 'employees', 'settings', 'providers', 'audit'] as const

/** The administration area: page heading, its own row of sections, for administrators only. */
export function AdminLayout() {
  const { t } = useTranslation()
  const me = useMe()
  if (!hasRole(me.data, 'ADMIN')) return <Navigate to="/tasks" replace />
  return (
    <div className="stack">
      <PageHead title={t('admin.nav')} sub={t('admin.sub')} img="list" />
      <nav className="adminnav" aria-label={t('admin.nav')}>
        {sections.map((s) => (
          <NavLink key={s} to={`/admin/${s}`} className={({ isActive }) => clsx(isActive && 'on')}>
            {t(`admin.section.${s}`)}
          </NavLink>
        ))}
      </nav>
      <Outlet />
    </div>
  )
}
