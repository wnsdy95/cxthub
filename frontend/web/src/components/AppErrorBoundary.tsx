// The last place a rendering error lands: a plain page instead of a blank one, and a report if error tracking is on.
import { Component, useEffect, useRef, type ErrorInfo, type ReactNode } from 'react';
import mark from '../assets/cxt-mark-dark-theme.svg';
import { useT } from '../i18n';
import { reportRenderError } from '../telemetry/errorTracking';

/**
 * It stands on its own: no router, no query client and no account, since any of them may be what failed. It uses
 * only the app's styles and its language.
 */
function Fallback() {
  const t = useT();
  const said = useRef<HTMLDivElement>(null);
  useEffect(() => { said.current?.focus(); }, []);
  return (
    <div className="ds doc-page">
      {/* A plain link: the page loads again from the start. */}
      <header className="app-bar"><div className="app-bar-row"><a className="app-bar-logo" href="/" aria-label={`CXTHub, ${t('common.home')}`}><img src={mark} alt="" /><span>CXTHub</span></a></div></header>
      <main className="not-found">
        <div className="ds-stack ds-focus-quiet" role="alert" tabIndex={-1} ref={said}>
          <h1>{t('common.errorTitle')}</h1>
          <p className="ds-soft ds-read">{t('common.errorBody')}</p>
          <button type="button" className="ds-btn ds-btn-1 ds-btn-l" onClick={() => location.reload()}>{t('common.reloadPage')}</button>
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
