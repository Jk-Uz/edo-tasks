import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'

import { setApiLanguage } from '@/api/client'

import ru from './locales/ru.json'
import uzCyrl from './locales/uz-Cyrl.json'
import uz from './locales/uz.json'

/** The three interface languages; the backend uses the same codes. */
export const LANGUAGES = [
  { code: 'uz', label: "O'zbekcha" },
  { code: 'uz-Cyrl', label: 'Ўзбекча' },
  { code: 'ru', label: 'Русский' },
] as const

const KEY = 'edo.lang'

function initial(): string {
  const saved = localStorage.getItem(KEY)
  return LANGUAGES.some((l) => l.code === saved) ? (saved as string) : 'uz'
}

void i18n.use(initReactI18next).init({
  resources: { uz: { translation: uz }, 'uz-Cyrl': { translation: uzCyrl }, ru: { translation: ru } },
  lng: initial(),
  fallbackLng: 'uz',
  interpolation: { escapeValue: false }, // React escapes already
})

function apply(lang: string) {
  setApiLanguage(lang)
  document.documentElement.lang = lang
}
apply(i18n.language)

/** Switches the interface language and remembers it on this device. */
export function setLanguage(lang: string) {
  localStorage.setItem(KEY, lang)
  apply(lang)
  void i18n.changeLanguage(lang)
}

export default i18n
