import clsx from 'clsx'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CalendarIcon, Icon } from './icons'
import { inputClass } from './ui'

const iso = /^(\d{4})-(\d{2})-(\d{2})$/

/** 2026-12-31 → 31.12.2026 */
function show(value: string): string {
  const m = iso.exec(value)
  return m ? `${m[3]}.${m[2]}.${m[1]}` : ''
}

/** 31.12.2026 (also 31/12/2026, 31-12-2026, 31122026) → 2026-12-31, or null when it is not a real date. */
function parse(text: string): string | null {
  const digits = text.replace(/\D/g, '')
  if (digits.length !== 8) return null
  const d = Number(digits.slice(0, 2))
  const m = Number(digits.slice(2, 4))
  const y = Number(digits.slice(4))
  const date = new Date(y, m - 1, d)
  if (date.getFullYear() !== y || date.getMonth() !== m - 1 || date.getDate() !== d) return null
  return `${y}-${String(m).padStart(2, '0')}-${String(d).padStart(2, '0')}`
}

/** A date field shown as dd.mm.yyyy whatever the browser's language (BR-073), with a
 *  calendar button that opens the browser's own picker. The value is yyyy-mm-dd, like
 *  a native date input, or '' when empty. `bare` leaves out the button and the frame (inside
 *  a date range, which has its own). */
export function DateInput({
  value,
  onChange,
  className,
  min,
  required,
  placeholder,
  bare,
  pickerRef,
  'aria-label': ariaLabel,
}: {
  value: string
  onChange: (value: string) => void
  className?: string
  min?: string
  required?: boolean
  placeholder?: string
  bare?: boolean
  pickerRef?: React.RefObject<HTMLInputElement | null>
  'aria-label'?: string
}) {
  const { t } = useTranslation()
  const own = useRef<HTMLInputElement>(null)
  const picker = pickerRef ?? own
  const [text, setText] = useState(show(value))
  const [shown, setShown] = useState(value)
  const [bad, setBad] = useState(false)
  if (value !== shown) {
    setShown(value)
    setText(show(value))
    setBad(false)
  }

  const commit = (typed: string) => {
    if (typed.trim() === '') {
      setBad(false)
      if (value !== '') onChange('')
      return
    }
    const parsed = parse(typed)
    const tooEarly = parsed !== null && min !== undefined && parsed < min
    setBad(parsed === null || tooEarly)
    if (parsed && !tooEarly && parsed !== value) onChange(parsed)
  }

  return (
    <span className={clsx('dinp', className)}>
      <input
        type="text"
        inputMode="numeric"
        className={clsx(inputClass, 'dt tabular-nums', bad && 'inv')}
        placeholder={placeholder ?? t('app.datePlaceholder')}
        title={t('app.datePlaceholder')}
        aria-label={ariaLabel}
        aria-invalid={bad || undefined}
        required={required}
        value={text}
        maxLength={10}
        onChange={(e) => {
          let v = e.target.value.replace(/[^\d./-]/g, '')
          if (/^[\d.]+$/.test(v)) {
            const d = v.replace(/\./g, '').slice(0, 8)
            v = d.length > 4 ? `${d.slice(0, 2)}.${d.slice(2, 4)}.${d.slice(4)}` : d.length > 2 ? `${d.slice(0, 2)}.${d.slice(2)}` : d
          }
          setText(v)
          if (v.length === 10) commit(v)
          else setBad(false)
        }}
        onBlur={(e) => commit(e.target.value)}
        onKeyDown={(e) => e.key === 'Enter' && commit(e.currentTarget.value)}
      />
      {!bare && (
        <button type="button" aria-label={t('app.pickDate')} title={t('app.pickDate')} onClick={() => picker.current?.showPicker?.()}>
          <CalendarIcon />
        </button>
      )}
      {/* The browser's own calendar; never shown itself, only its picker. */}
      <input ref={picker} type="date" tabIndex={-1} aria-hidden value={value} min={min} onChange={(e) => onChange(e.target.value)} />
    </span>
  )
}

/** Two dates in one frame, «С → По», with one calendar button: it opens the calendar of the
 *  first date while that is empty, then of the second. */
export function DateRange({
  label,
  from,
  to,
  onChange,
  fromPlaceholder,
  toPlaceholder,
}: {
  label: string
  from: string
  to: string
  onChange: (from: string, to: string) => void
  fromPlaceholder?: string
  toPlaceholder?: string
}) {
  const { t } = useTranslation()
  const a = useRef<HTMLInputElement>(null)
  const b = useRef<HTMLInputElement>(null)
  return (
    <span className="drange" role="group" aria-label={label} title={label}>
      <DateInput bare pickerRef={a} value={from} onChange={(v) => onChange(v, to)} placeholder={fromPlaceholder ?? t('dash.from')} aria-label={`${label}: ${t('dash.from')}`} />
      <span className="drange-sep">
        <Icon name="right" />
      </span>
      <DateInput bare pickerRef={b} value={to} min={from || undefined} onChange={(v) => onChange(from, v)} placeholder={toPlaceholder ?? t('dash.to')} aria-label={`${label}: ${t('dash.to')}`} />
      <button
        type="button"
        className="drange-ic"
        tabIndex={-1}
        aria-label={t('app.pickDate')}
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => (from ? b : a).current?.showPicker?.()}
      >
        <Icon name="calLine" />
      </button>
    </span>
  )
}
