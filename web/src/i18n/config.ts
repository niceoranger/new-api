/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import i18n, { type BackendModule, type ReadCallback } from 'i18next'
import LanguageDetector from 'i18next-browser-languagedetector'
import { initReactI18next } from 'react-i18next'

import { convertDetectedLanguage } from './languages'
import en from './locales/en.json'

type LocaleResource = { translation: Record<string, string> }

const localeLoaders: Record<string, () => Promise<{ default: LocaleResource }>> =
  {
    zhCN: () => import('./locales/zh.json'),
    zhTW: () => import('./locales/zh-TW.json'),
    fr: () => import('./locales/fr.json'),
    ru: () => import('./locales/ru.json'),
    ja: () => import('./locales/ja.json'),
    vi: () => import('./locales/vi.json'),
  }

async function readLocaleBundle(
  language: string,
  namespace: string,
  callback: ReadCallback
) {
  if (namespace !== 'translation') {
    callback(null, {})
    return
  }
  if (language === 'en') {
    callback(null, en.translation)
    return
  }
  const loader = localeLoaders[language]
  if (!loader) {
    callback(null, {})
    return
  }
  try {
    const mod = await loader()
    callback(null, mod.default?.translation ?? {})
  } catch (error) {
    callback(error instanceof Error ? error : new Error(String(error)), false)
  }
}

const lazyLocaleBackend: BackendModule = {
  type: 'backend',
  init() {
    // No initialization needed.
  },
  read(language, namespace, callback) {
    void readLocaleBundle(language, namespace, callback)
  },
}

// Keep English bundled as the immediate fallback while loading other locales
// on demand so the initial JS entry bundle stays lean for global visitors.
export const resources = {
  en,
} as const

i18n
  .use(lazyLocaleBackend)
  .use(LanguageDetector)
  .use(initReactI18next)
  .init({
    resources,
    partialBundledLanguages: true,
    fallbackLng: 'en',
    supportedLngs: ['en', 'zhCN', 'fr', 'ru', 'ja', 'vi', 'zhTW'],
    load: 'currentOnly',
    nsSeparator: false, // Allow literal colons in keys (e.g., URLs, labels)
    debug: import.meta.env.DEV,
    react: {
      bindI18n: 'languageChanged loaded',
      useSuspense: false,
    },
    interpolation: {
      escapeValue: false, // not needed for react as it escapes by default
    },
    detection: {
      order: ['localStorage', 'navigator'],
      caches: ['localStorage'],
      // Browsers report `zh-CN`/`zh-TW`/`zh`; map them onto our `zhCN`/`zhTW`
      // codes (non-Chinese codes pass through for normal supportedLngs matching).
      convertDetectedLanguage,
    },
  })

export default i18n
