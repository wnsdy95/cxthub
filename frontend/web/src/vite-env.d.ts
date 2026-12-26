/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** Sentry DSN of the web app. Unset: no error tracking, and the SDK is not in the build. */
  readonly VITE_SENTRY_DSN?: string;
  readonly VITE_SENTRY_ENVIRONMENT?: string;
  /** Set by vite.config.ts from the commit that Vercel or Cloudflare builds. */
  readonly VITE_SENTRY_RELEASE?: string;
  /** PostHog project key and host. Both set: analytics on. Either unset: no analytics, and the SDK is not in the build. */
  readonly VITE_POSTHOG_KEY?: string;
  readonly VITE_POSTHOG_HOST?: string;
  /** What public/maintenance.json says at build time, put here by vite.config.ts. */
  readonly VITE_PLANNED_MAINTENANCE?: unknown;
}
