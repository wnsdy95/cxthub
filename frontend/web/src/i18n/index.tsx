// Lightweight type-safe i18n — no dependencies. Infers key types from ko.ts tree, catches missing keys or typos at compile time.
//
// Locale: the browser's. Korean when its first preferred language is Korean, English for every other language. There is no
// setting and no saved choice.
import { createContext, useCallback, useContext, useEffect, useState, useSyncExternalStore, type ReactNode } from 'react';
import type { Messages } from './locales/ko';
import type { LegalTexts } from './locales/ko.legal';
import type { TrialTexts } from './locales/ko.trial';
import type { PrivacyEdition } from '../privacyEditions';
import { browserLocale, legalTextsOf, loadLegal, loadLocale, messagesOf, readerLocale, setReaderLocale, type DocumentTexts, type Locale } from './messages';
import { stayWithout } from '../reload';

export { browserLocale, type Locale } from './messages';

// Derives point path key union from ko tree — t('common.save') is OK, t('common.svae') is compile error.
export type Leaves<T> = {
  [K in keyof T & string]: T[K] extends string ? K : T[K] extends object ? `${K}.${Leaves<T[K]>}` : never;
}[keyof T & string];
export type MsgKey = Leaves<Messages>;
/** The texts of the legal documents. Only a legal page has them (translateLegal). */
export type LegalKey = `legal.${Leaves<LegalTexts>}`;
export type Vars = Record<string, string | number>;

/**
 * Before the app is drawn or anything is counted: declares the page's language, and removes the choice that the language
 * switcher of earlier versions saved.
 */
export function startLanguage(language: Locale = browserLocale()): void {
  setReaderLocale(language);
  document.documentElement.lang = language;
  try {
    localStorage.removeItem('cxt.locale');
  } catch {
    /* Storage blocked: nothing was saved */
  }
}

export function lookup(texts: Messages | DocumentTexts | TrialTexts | undefined, key: string): string | undefined {
  let cur: unknown = texts;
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
export function format(tmpl: string, vars?: Vars): string {
  let s = tmpl;
  if (s.includes('|') && vars && typeof vars.count === 'number') {
    const [one, other] = s.split('|');
    s = vars.count === 1 ? one : other ?? one;
  }
  if (!vars) return s;
  return s.replace(/\{(\w+)\}/g, (_, k: string) => (k in vars ? String(vars[k]) : `{${k}}`));
}

export function translate(locale: Locale, key: MsgKey, vars?: Vars): string {
  return format(lookup(messagesOf(locale), key) ?? key, vars);
}

/** A text of the legal documents, or of the `edition` of the privacy policy, which loadLegal has read. */
export function translateLegal(locale: Locale, key: LegalKey, vars?: Vars, edition?: PrivacyEdition): string {
  return format(lookup(legalTextsOf(locale, edition), key.slice('legal.'.length)) ?? key, vars);
}

interface Ctx {
  locale: Locale;
  t: (key: MsgKey, vars?: Vars) => string;
}
const I18nContext = createContext<Ctx | null>(null);

/**
 * The browser says so when its preferences change: the page follows without a reload, once the texts are read. If they
 * cannot be read, it stays in its language.
 */
function onLanguageChange(changed: () => void): () => void {
  const follow = () => {
    const wanted = browserLocale();
    loadLocale(wanted).then(() => {
      if (wanted !== browserLocale()) return; // It changed again meanwhile.
      setReaderLocale(wanted);
      document.documentElement.lang = wanted;
      changed();
    }, () => undefined);
  };
  window.addEventListener('languagechange', follow);
  return () => window.removeEventListener('languagechange', follow);
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const locale = useSyncExternalStore(onLanguageChange, readerLocale, readerLocale);
  return <LocaleScope locale={locale}>{children}</LocaleScope>;
}

/** Shows what is inside in one language, whatever the browser's is: a legal document in its original or its translation. */
export function LocaleScope({ locale, children }: { locale: Locale; children: ReactNode }) {
  const t = useCallback((key: MsgKey, vars?: Vars) => translate(locale, key, vars), [locale]);
  return <I18nContext.Provider value={{ locale, t }}>{children}</I18nContext.Provider>;
}

const legalRead = (locale: Locale, edition?: PrivacyEdition) => Boolean(messagesOf(locale) && legalTextsOf(locale, edition));

/**
 * The language to show the legal documents, or the `edition` of the privacy policy, in when `wanted` is asked for: until, or unless, it is read, the reader's own,
 * or else the other one, or else none: `documents` is false while there is nothing to show yet.
 */
export function useLegalLanguage(wanted: Locale, edition?: PrivacyEdition): { shown: Locale; documents: boolean; state: 'read' | 'reading' | 'failed' } {
  const locale = useLocale();
  const [failed, setFailed] = useState<Locale>();
  const [, setRead] = useState<Locale>();
  const read = legalRead(wanted, edition);
  useEffect(() => {
    if (read) return;
    let here = true;
    loadLegal(wanted, edition).then(() => { if (here) setRead(wanted); }, async () => { if (await stayWithout(() => here)) setFailed(wanted); });
    return () => { here = false; };
  }, [wanted, edition, read]);
  if (read) return { shown: wanted, documents: true, state: 'read' };
  const shown = [locale, 'ko' as const, 'en' as const].find((each) => legalRead(each, edition));
  return { shown: shown ?? locale, documents: Boolean(shown), state: failed === wanted ? 'failed' : 'reading' };
}

/** Declares the page to be in a language of its own while it is shown. */
export function usePageLanguage(shown: Locale): void {
  const locale = useLocale();
  useEffect(() => {
    document.documentElement.lang = shown;
    return () => { document.documentElement.lang = readerLocale(); };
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
