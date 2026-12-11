import { Fragment, type ReactNode } from 'react'
import { useLang } from './index'

/** Remounts what it wraps when the language changes, so every text is read again. */
export function I18nBoundary({ children }: { children: ReactNode }) {
  const lang = useLang()
  return <Fragment key={lang}>{children}</Fragment>
}
