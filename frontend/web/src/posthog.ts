import posthog from 'posthog-js';

const projectToken = import.meta.env.VITE_POSTHOG_KEY;
const apiHost = import.meta.env.VITE_POSTHOG_HOST;

export const isPostHogEnabled = Boolean(projectToken && apiHost);
const missingVariable = projectToken ? 'VITE_POSTHOG_HOST' : 'VITE_POSTHOG_KEY';

if (isPostHogEnabled) {
  posthog.init(projectToken!, {
    api_host: apiHost,
    defaults: '2026-08-30',
    logs: {
      serviceName: 'cxthub-web',
      environment: import.meta.env.MODE,
    },
    capture_exceptions: {
      capture_unhandled_errors: true,
      capture_unhandled_rejections: true,
      capture_console_errors: false,
    },
  });
} else if (import.meta.env.DEV) {
  console.error(new Error(
    `${missingVariable} variable required by PostHog is missing or un-configured, this causes events to be silently missed. This error stops appearing once ${missingVariable} is configured`,
  ));
}

// This dedicated logger exports only records intentionally added for PostHog Logs.
export const posthogLog = {
  info(message: string, attributes: Record<string, string | number | boolean>) {
    if (isPostHogEnabled) posthog.logger.info(message, attributes);
  },
};

export { posthog };
