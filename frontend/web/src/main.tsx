import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { ahead } from './ahead';
import { App } from './App';
import { noteText } from './arrival';
import { AppErrorBoundary } from './components/AppErrorBoundary';
import { ConsentBanner } from './components/ConsentBanner';
import { I18nProvider, startLanguage, type Locale } from './i18n';
import { workspace } from './parts';
import { upgradeLegacyHash } from './route';
import { startServerStatus } from './serverStatus';
import { startAnalytics } from './telemetry/analytics';
import { startErrorTracking } from './telemetry/errorTracking';
import { startScrollbars } from './scrollbars';
import { startTheme } from './theme';

/** Starts the app and draws it, once the texts of its language are read (start.ts). */
export function draw(language: Locale): void {
  // First, so that nothing is drawn in the other theme.
  startTheme();
  startLanguage(language);
  startScrollbars();

  // Does nothing unless this build was given VITE_SENTRY_DSN.
  startErrorTracking();
  // Requests that get no answer of our server are looked into from here on (serverStatus.ts).
  startServerStatus();
  // Does nothing unless this build was given VITE_POSTHOG_KEY and VITE_POSTHOG_HOST.
  startAnalytics();

  // Convert old hash links (#/…) to actual paths (bookmark and share link compatibility).
  upgradeLegacyHash();

  const el = document.getElementById('root');
  if (!el) throw new Error('#root not found');
  noteText(el);
  createRoot(el).render(
    <StrictMode>
      <I18nProvider>
        <AppErrorBoundary>
          <App />
        </AppErrorBoundary>
        <ConsentBanner />
      </I18nProvider>
    </StrictMode>,
  );
  // From a page that does without them, the next click leads to the others.
  ahead(workspace.load);
}
