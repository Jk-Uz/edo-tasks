import clsx from 'clsx'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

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
 *  a native date input, or '' when empty. */
export function DateInput({
  value,
  onChange,
  className,
  min,
  required,
  'aria-label': ariaLabel,
}: {
  value: string
  onChange: (value: string) => void
  className?: string
  min?: string
  required?: boolean
  'aria-label'?: string
}) {
  const { t } = useTranslation()
  const picker = useRef<HTMLInputElement>(null)
  const [text, setText] = useState(show(value))
  const [shown, setShown] = useState(value)
  const [bad, setBad] = useState(false)
  // A new value from outside (a reset, a picked date) replaces what is typed.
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
    <span className={clsx('relative flex items-center', className)}>
      <input
        type="text"
        inputMode="numeric"
        className={clsx(inputClass, 'pr-9 tabular-nums', bad && 'border-bad focus:border-bad')}
        placeholder={t('app.datePlaceholder')}
        aria-label={ariaLabel}
        aria-invalid={bad || undefined}
        required={required}
        value={text}
        maxLength={10}
        onChange={(e) => {
          // The dots are placed for the person, typed or pasted: 3112 → 31.12, 31122026 →
          // 31.12.2026. Another separator (31/12/2026) is left as typed and read on blur.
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
      <button
        type="button"
        className="absolute right-1 grid h-6 w-7 place-items-center rounded text-muted hover:bg-chip hover:text-primary"
        aria-label={t('app.pickDate')}
        title={t('app.pickDate')}
        onClick={() => picker.current?.showPicker?.()}
      >
        <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden>
          <rect x="2" y="3" width="12" height="11" rx="1.5" />
          <path d="M2 6.5h12M5.5 1.5v3M10.5 1.5v3" />
        </svg>
      </button>
      {/* The browser's own calendar; never shown itself, only its picker. */}
      <input
        ref={picker}
        type="date"
        tabIndex={-1}
        aria-hidden
        className="pointer-events-none absolute right-0 bottom-0 h-0 w-0 opacity-0"
        value={value}
        min={min}
        onChange={(e) => onChange(e.target.value)}
      />
    </span>
  )
}
