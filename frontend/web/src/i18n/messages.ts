// The texts of the languages that are read. Each language is a file of its own, and only the reader's is loaded with the
// app (start.ts); the legal pages ask for the other one, and for the documents, which are files of their own. Without React, so that it is there before the app is.
import type { Messages } from './locales/ko';
import type { LegalTexts } from './locales/ko.legal';

export type Locale = 'ko' | 'en';
const FALLBACK: Locale = 'en';

const messages: Partial<Record<Locale, Messages>> = {};
const FILES: Record<Locale, () => Promise<Messages>> = {
  ko: async () => (await import('./locales/ko')).ko,
  en: async () => (await import('./locales/en')).en,
};

/** The texts of a language, if they are read. */
export const messagesOf = (locale: Locale): Messages | undefined => messages[locale];
export function addMessages(locale: Locale, texts: Messages): void { messages[locale] = texts; }

/** Reads the texts of a language once; after a failure the next call tries again. */
export async function loadLocale(locale: Locale): Promise<void> {
  messages[locale] ??= await FILES[locale]();
}

const documents: Partial<Record<Locale, LegalTexts>> = {};
const DOCUMENT_FILES: Record<Locale, () => Promise<LegalTexts>> = {
  ko: async () => (await import('./locales/ko.legal')).koLegal,
  en: async () => (await import('./locales/en.legal')).enLegal,
};

/** The legal documents in a language, if they are read. */
export const legalTextsOf = (locale: Locale): LegalTexts | undefined => documents[locale];
export function addLegalTexts(locale: Locale, texts: LegalTexts): void { documents[locale] = texts; }

/** Reads what a legal page shows in a language: the documents, and the texts around them. */
export async function loadLegal(locale: Locale): Promise<void> {
  const [texts] = await Promise.all([documents[locale] ?? DOCUMENT_FILES[locale](), loadLocale(locale)]);
  documents[locale] = texts;
}

/** The language of the browser: its first preference decides, whatever comes after it. */
export function browserLocale(): Locale {
  if (typeof navigator === 'undefined') return FALLBACK;
  const first = navigator.languages?.[0] ?? navigator.language ?? '';
  return /^ko(-|$)/i.test(first) ? 'ko' : FALLBACK;
}

/** The language the app is in: the browser's, except while the texts of a new one cannot be read. */
let reader: Locale | undefined;
export const readerLocale = (): Locale => reader ?? browserLocale();
export function setReaderLocale(locale: Locale): void { reader = locale; }
