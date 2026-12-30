// The first script of the page. It is small, and reads the app and the texts of the reader's language side by side: which
// language that is, only the browser knows. index.html names the app's files, so they do not wait for this one.
import { browserLocale, loadLegal, loadLocale, type Locale } from './i18n/messages';
import './billingPart';
import { drawHangul } from './hangul';
import { warm } from './onDemand';
import { articles, guide } from './parts';
import { parseRoute } from './route';
import { reportStartError } from './telemetry/errorTracking';
import './ui/index.css';

const page = document.documentElement;
/** public/start-watch.js reads this: a start script that is gone never sets it. */
page.dataset.start = 'begun';

/**
 * A legal page begins with its document, in the language it is asked for in, whatever the reader's is; the guide and an article
 * with their text. If that cannot be read, the page says so itself. But the text of the last two may be on the page before the
 * app: then it stays, and the app does not begin without what it draws in its place.
 */
async function asked(language: Locale): Promise<void> {
  const route = parseRoute(location.pathname, location.search);
  if (route?.kind === 'legal') await loadLegal(route.lang ?? language, route.edition).catch(() => undefined);
  if (route?.kind !== 'guide' && route?.kind !== 'article') return;
  try {
    await (route.kind === 'guide' ? guide[language] : articles.find(({ slug }) => slug === route.slug)?.file)?.load();
  } catch (error) {
    if (document.querySelector('#root main')) throw error;
  }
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
