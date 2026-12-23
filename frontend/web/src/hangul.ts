// Hangul for both typefaces (fonts/hangul.css, made by scripts/hangul-fonts.py). The sheet names many files by the
// syllables they hold, and a browser fetches only the ones a page draws. The app does not wait for it to begin.
import bold from './fonts/hangul-app-700.woff2?url';
import regular from './fonts/hangul-app-400.woff2?url';

/** Reads the sheet and, for a reader in Korean, the two files of the app's own texts beside it. It never fails: without them the text is drawn in the system's font. */
export async function drawHangul(texts = document.documentElement.lang === 'ko'): Promise<void> {
  if (texts) for (const href of [regular, bold]) document.head.append(Object.assign(document.createElement('link'), { rel: 'preload', as: 'font', type: 'font/woff2', crossOrigin: 'anonymous', href }));
  await import('./fonts/hangul.css').catch(() => undefined);
}
