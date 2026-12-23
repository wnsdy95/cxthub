// Error tracking for the web app: Sentry, and nothing else, and only if this build was given a DSN.
//
// Without VITE_SENTRY_DSN nothing here loads, runs or reaches the network: the Sentry SDK is a separate chunk
// that is imported only when the DSN is set, and a build without one does not contain it. A fork or a
// self-hosted build stays silent by leaving the variable unset. What is sent is listed in docs/TELEMETRY.md.

export interface ErrorTrackingConfig {
  dsn: string;
  environment: string;
  release: string | undefined;
  /** The share of page loads and navigations that are traced: 0.1 in production, 1.0 elsewhere. */
  tracesSampleRate: number;
}

type Env = Partial<Record<'VITE_SENTRY_DSN' | 'VITE_SENTRY_ENVIRONMENT' | 'VITE_SENTRY_RELEASE', string>>;

/** The configuration the build was given, or null when error tracking is off. */
export function errorTrackingConfig(env: Env): ErrorTrackingConfig | null {
  const dsn = env.VITE_SENTRY_DSN?.trim();
  if (!dsn) return null;
  const environment = env.VITE_SENTRY_ENVIRONMENT?.trim() || 'development';
  return {
    dsn,
    environment,
    release: env.VITE_SENTRY_RELEASE?.trim() || undefined,
    tracesSampleRate: environment.toLowerCase() === 'production' ? 0.1 : 1.0,
  };
}

interface Loaded {
  captureRenderError(error: unknown, componentStack: string | null | undefined): void;
}

let loaded: Loaded | undefined;
/** What the app's boundary caught before the SDK had loaded, kept to be reported once it has. */
const waiting: Array<[unknown, string | null | undefined]> = [];
const MAX_WAITING = 10;
let startedLoading = false;

/**
 * Starts error tracking if the build has a DSN. Call it once, first thing, before the app renders.
 * It never throws and never waits: errors the page raises before the SDK has loaded are not reported (the boundary's
 * are kept until it has), and if its chunk cannot load (offline, blocked) the app runs without it.
 */
export function startErrorTracking(): void {
  // Written against the variable itself, so that a build without it removes the import below.
  if (!import.meta.env.VITE_SENTRY_DSN) return;
  // Each variable is read by name, so that the build replaces each by its value, or by nothing.
  const config = errorTrackingConfig({
    VITE_SENTRY_DSN: import.meta.env.VITE_SENTRY_DSN,
    VITE_SENTRY_ENVIRONMENT: import.meta.env.VITE_SENTRY_ENVIRONMENT,
    VITE_SENTRY_RELEASE: import.meta.env.VITE_SENTRY_RELEASE,
  });
  if (!config) return;
  startedLoading = true;
  void import('./sentry')
    .then((module) => {
      module.initSentry(config);
      loaded = module;
      for (const [error, componentStack] of waiting.splice(0)) module.captureRenderError(error, componentStack);
    })
    .catch(() => {
      // The chunk could not load (offline, blocked): the app runs without it.
      startedLoading = false;
      waiting.length = 0;
    });
}

/** Reports that the app could not begin. Nothing has started error tracking then; if its files are not there either, nobody hears of it. */
export function reportStartError(error: unknown): void {
  if (!startedLoading) startErrorTracking();
  reportRenderError(error, null);
}

/**
 * Reports an error the app's boundary caught while rendering. It does nothing while error tracking is off, and
 * keeps the error, up to a few, if the SDK is still loading.
 */
export function reportRenderError(error: unknown, componentStack: string | null | undefined): void {
  if (loaded) loaded.captureRenderError(error, componentStack);
  else if (startedLoading && waiting.length < MAX_WAITING) waiting.push([error, componentStack]);
}
