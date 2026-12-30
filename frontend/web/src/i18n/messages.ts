// The texts of the languages that are read. Each language is a file of its own, and only the reader's is loaded with the
// app (start.ts); the legal pages ask for the other one, and for the documents, which are files of their own. Without React, so that it is there before the app is.
import type { Messages } from './locales/ko';
import type { LegalTexts } from './locales/ko.legal';
import type { PrivacyEdition } from '../privacyEditions';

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

/** The documents in force, or an earlier version of the privacy policy alone. */
export type DocumentTexts = LegalTexts | Pick<LegalTexts, 'privacy'>;
/** `now` is what is in force. */
type Edition = PrivacyEdition | 'now';
const documents: Partial<Record<`${Locale} ${Edition}`, DocumentTexts>> = {};
const DOCUMENT_FILES: Record<`${Locale} ${Edition}`, () => Promise<DocumentTexts>> = {
  'ko now': async () => (await import('./locales/ko.legal')).koLegal,
  'en now': async () => (await import('./locales/en.legal')).enLegal,
  'ko 2027-01-01': async () => (await import('./locales/ko.privacy-2027-01-01')).koPrivacy,
  'en 2027-01-01': async () => (await import('./locales/en.privacy-2027-01-01')).enPrivacy,
};

/** The legal documents in a language, or the `edition` of the privacy policy, if they are read. */
export const legalTextsOf = (locale: Locale, edition: Edition = 'now'): DocumentTexts | undefined => documents[`${locale} ${edition}`];
export function addLegalTexts(locale: Locale, texts: DocumentTexts, edition: Edition = 'now'): void { documents[`${locale} ${edition}`] = texts; }

/** Reads what a legal page shows in a language: the documents, or the `edition` of the privacy policy, and the texts around them. */
export async function loadLegal(locale: Locale, edition: Edition = 'now'): Promise<void> {
  const [texts] = await Promise.all([legalTextsOf(locale, edition) ?? DOCUMENT_FILES[`${locale} ${edition}`](), loadLocale(locale)]);
  addLegalTexts(locale, texts, edition);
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
