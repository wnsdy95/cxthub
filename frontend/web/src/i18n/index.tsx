// Lightweight type-safe i18n — no dependencies. Infers key types from ko.ts tree, catches missing keys or typos at compile time.
//
// Locale: the browser's. Korean when its first preferred language is Korean, English for every other language. There is no
// setting and no saved choice. Fallback (key missing): en.
import { createContext, useCallback, useContext, useEffect, useSyncExternalStore, type ReactNode } from 'react';
import { ko, type Messages } from './locales/ko';
import { en } from './locales/en';

export type Locale = 'ko' | 'en';
const MESSAGES: Record<Locale, Messages> = { ko, en };
const FALLBACK: Locale = 'en';

// Derives point path key union from ko tree — t('common.save') is OK, t('common.svae') is compile error.
type Leaves<T> = {
  [K in keyof T & string]: T[K] extends string ? K : T[K] extends object ? `${K}.${Leaves<T[K]>}` : never;
}[keyof T & string];
export type MsgKey = Leaves<Messages>;
export type Vars = Record<string, string | number>;

/** The language of the browser: its first preference decides, whatever comes after it. */
export function browserLocale(): Locale {
  if (typeof navigator === 'undefined') return FALLBACK;
  const first = navigator.languages?.[0] ?? navigator.language ?? '';
  return /^ko(-|$)/i.test(first) ? 'ko' : FALLBACK;
}

/**
 * Before the app is drawn or anything is counted: declares the page's language, and removes the choice that the language
 * switcher of earlier versions saved.
 */
export function startLanguage(): void {
  document.documentElement.lang = browserLocale();
  try {
    localStorage.removeItem('cxt.locale');
  } catch {
    /* Storage blocked: nothing was saved */
  }
}

function lookup(locale: Locale, key: string): string | undefined {
  let cur: unknown = MESSAGES[locale];
  for (const part of key.split('.')) {
    if (cur && typeof cur === 'object' && part in (cur as Record<string, unknown>)) {
      cur = (cur as Record<string, unknown>)[part];
    } else {
      return undefined;
    }
  }
  return typeof cur === 'string' ? cur : undefined;
}

// {name} interpolation + plurality ("singular|plural" selected by vars.count).
function format(tmpl: string, vars?: Vars): string {
  let s = tmpl;
  if (s.includes('|') && vars && typeof vars.count === 'number') {
    const [one, other] = s.split('|');
    s = vars.count === 1 ? one : other ?? one;
  }
  if (!vars) return s;
  return s.replace(/\{(\w+)\}/g, (_, k: string) => (k in vars ? String(vars[k]) : `{${k}}`));
}

export function translate(locale: Locale, key: MsgKey, vars?: Vars): string {
  const raw = lookup(locale, key) ?? lookup(FALLBACK, key) ?? key;
  return format(raw, vars);
}

interface Ctx {
  locale: Locale;
  t: (key: MsgKey, vars?: Vars) => string;
}
const I18nContext = createContext<Ctx | null>(null);

/** The browser says so when its preferences change: the page follows without a reload. */
function onLanguageChange(changed: () => void): () => void {
  const follow = () => {
    document.documentElement.lang = browserLocale();
    changed();
  };
  window.addEventListener('languagechange', follow);
  return () => window.removeEventListener('languagechange', follow);
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const locale = useSyncExternalStore(onLanguageChange, browserLocale, browserLocale);
  return <LocaleScope locale={locale}>{children}</LocaleScope>;
}

/** Shows what is inside in one language, whatever the browser's is: a legal document in its original or its translation. */
export function LocaleScope({ locale, children }: { locale: Locale; children: ReactNode }) {
  const t = useCallback((key: MsgKey, vars?: Vars) => translate(locale, key, vars), [locale]);
  return <I18nContext.Provider value={{ locale, t }}>{children}</I18nContext.Provider>;
}

/** Declares the page to be in a language of its own while it is shown. */
export function usePageLanguage(shown: Locale): void {
  const locale = useLocale();
  useEffect(() => {
    document.documentElement.lang = shown;
    return () => { document.documentElement.lang = browserLocale(); };
  }, [shown, locale]);
}

export function useT() {
  const c = useContext(I18nContext);
  if (!c) throw new Error('useT must be used within <I18nProvider>');
  return c.t;
}

export function useLocale(): Locale {
  const c = useContext(I18nContext);
  if (!c) throw new Error('useLocale must be used within <I18nProvider>');
  return c.locale;
}

// Rich — renders `code`·**bold** segments of i18n strings as <code>/<strong> (simple markdown).
// Helper for inline emphasis in sentences across languages with different word orders.
export function Rich({ children }: { children: string }) {
  const parts = children.split(/(`[^`]+`|\*\*[^*]+\*\*)/g);
  return (
    <>
      {parts.map((p, i) => {
        if (p.startsWith('`') && p.endsWith('`')) return <code key={i}>{p.slice(1, -1)}</code>;
        if (p.startsWith('**') && p.endsWith('**')) return <strong key={i}>{p.slice(2, -2)}</strong>;
        return <span key={i}>{p}</span>;
      })}
    </>
  );
}
