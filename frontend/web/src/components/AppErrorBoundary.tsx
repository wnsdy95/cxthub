// The last place a rendering error lands: a plain page instead of a blank one, and a report if error tracking is on.
import { Component, type ErrorInfo, type ReactNode } from 'react';
import { useT } from '../i18n';
import { reportRenderError } from '../telemetry/errorTracking';

/**
 * It stands on its own: no router, no query client and no account, since any of them may be what failed. It uses
 * only the app's styles and its language.
 */
function Fallback() {
  const t = useT();
  return (
    <div className="landing not-found-page">
      <main className="not-found" role="alert">
        <h1>{t('common.errorTitle')}</h1>
        <p>{t('common.errorBody')}</p>
        <div className="landing-actions">
          <button className="btn-primary lg" onClick={() => location.reload()}>
            {t('common.reloadPage')}
          </button>
        </div>
      </main>
    </div>
  );
}

export class AppErrorBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError(): { failed: boolean } {
    return { failed: true };
  }

  componentDidCatch(error: unknown, info: ErrorInfo): void {
    reportRenderError(error, info.componentStack);
  }

  render(): ReactNode {
    return this.state.failed ? <Fallback /> : this.props.children;
  }
}
