import 'reflect-metadata'
import '@testing-library/jest-dom/vitest'
import { setCsrfToken } from '@/lib/api'

// Tests run in jsdom by default; files marked `@vitest-environment node`
// (WebCrypto) have no window.
const browser = typeof window !== 'undefined'

// jsdom lacks these browser APIs; cmdk and the theme code need them.
if (browser) {
  if (!window.matchMedia) {
    window.matchMedia = (query: string) =>
      ({
        matches: false,
        media: query,
        onchange: null,
        addEventListener() {},
        removeEventListener() {},
        addListener() {},
        removeListener() {},
        dispatchEvent: () => false,
      }) as MediaQueryList
  }
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  Element.prototype.scrollIntoView ??= function scrollIntoView() {}
}

afterEach(() => {
  setCsrfToken('')
  if (browser) localStorage.clear()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})
