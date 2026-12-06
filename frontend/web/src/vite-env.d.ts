/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** Sentry DSN of the web app. Unset: no error tracking, and the SDK is not in the build. */
  readonly VITE_SENTRY_DSN?: string;
  readonly VITE_SENTRY_ENVIRONMENT?: string;
  /** Set by vite.config.ts from the Vercel commit SHA at build time. */
  readonly VITE_SENTRY_RELEASE?: string;
}
