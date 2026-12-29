// Before the text in the file of an article or of a page of the guide is drawn (scripts/page-files.mjs), what would change it
// when the app starts.
try {
  // The theme the reader holds, as src/theme.ts: light and dark by the system need no script.
  const theme = localStorage.getItem('cxt:theme');
  if (theme === 'light' || theme === 'dark') document.documentElement.setAttribute('data-theme', theme);
} catch (_) {
  // Storage is blocked: the system decides.
}
// As src/scrollbars.ts: where the app draws the scrollbar itself, the browser's would take its width from the page until then.
if (matchMedia('(hover: hover) and (pointer: fine)').matches && !matchMedia('(forced-colors: active)').matches) document.documentElement.classList.add('own-bars');
// As browserLocale in src/i18n/messages.ts. The guide is there in Korean too, but its files hold the English: a reader of Korean
// is not shown that first (index.html).
if (/^ko(-|$)/i.test((navigator.languages && navigator.languages[0]) || navigator.language)) document.documentElement.classList.add('reads-ko');
