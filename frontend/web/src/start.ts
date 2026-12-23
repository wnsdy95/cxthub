// The first script of the page. It is small, and reads the app and the texts of the reader's language side by side: which
// language that is, only the browser knows. index.html names the app's files, so they do not wait for this one.
import { browserLocale, loadLocale, type Locale } from './i18n/messages';
import './billingPart';
import { warm } from './onDemand';
import './parts';
import { reportStartError } from './telemetry/errorTracking';
import './ui/index.css';

const page = document.documentElement;
/** public/start-watch.js reads this: a start script that is gone never sets it. */
page.dataset.start = 'begun';

/** A legal page can be asked for in one language, whatever the reader's is. It begins in it. If not, it says so itself. */
async function asked(): Promise<void> {
  const lang = location.pathname.startsWith('/legal/') && new URLSearchParams(location.search).get('lang');
  if (lang === 'ko' || lang === 'en') await loadLocale(lang).catch(() => undefined);
}

async function start(language: Locale): Promise<void> {
  page.lang = language;
  // The file of the page the address names, beside the app and not after it. The page asks again if this fails.
  warm(location.pathname + location.search);
  try {
    const [app] = await Promise.all([import('./main'), loadLocale(language), asked()]);
    app.draw(language);
  } catch (error) {
    reportStartError(error);
    page.dataset.start = 'failed';
    window.dispatchEvent(new Event('cxt:start-failed'));
  }
}

void start(browserLocale());
