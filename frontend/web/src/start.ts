// The first script of the page. It is small, and reads the app and the texts of the reader's language side by side: which
// language that is, only the browser knows. index.html names the app's files, so they do not wait for this one.
import { browserLocale, loadLegal, loadLocale, type Locale } from './i18n/messages';
import './billingPart';
import { drawHangul } from './hangul';
import { warm } from './onDemand';
import './parts';
import { reportStartError } from './telemetry/errorTracking';
import './ui/index.css';

const page = document.documentElement;
/** public/start-watch.js reads this: a start script that is gone never sets it. */
page.dataset.start = 'begun';

/**
 * A legal page begins with its document, in the language it is asked for in, whatever the reader's is. If the document
 * cannot be read, the page says so itself.
 */
async function asked(language: Locale): Promise<void> {
  if (!location.pathname.startsWith('/legal/')) return;
  const lang = new URLSearchParams(location.search).get('lang');
  await loadLegal(lang === 'ko' || lang === 'en' ? lang : language).catch(() => undefined);
}

async function start(language: Locale): Promise<void> {
  page.lang = language;
  // The file of the page the address names, beside the app and not after it. The page asks again if this fails.
  warm(location.pathname + location.search);
  try {
    const [app] = await Promise.all([import('./main'), loadLocale(language), asked(language), language === 'ko' && drawHangul()]);
    app.draw(language);
    // A title or a conversation in Korean can stand on a page in English.
    if (language !== 'ko') setTimeout(() => void drawHangul(), 0);
  } catch (error) {
    reportStartError(error);
    page.dataset.start = 'failed';
    window.dispatchEvent(new Event('cxt:start-failed'));
  }
}

void start(browserLocale());
