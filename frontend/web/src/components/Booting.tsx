import type { ReactNode } from 'react';
import mark from '../assets/cxt-mark-dark-theme.svg';
import { useT } from '../i18n';
import { useReading } from '../reading';
import { useServerStatus } from './Maintenance';

/**
 * The app's bar with nothing on it yet, while it is not known who is here or what they may open, or while the page's file
 * is read. If that fails, the children say so.
 */
export function Booting({ children }: { children?: ReactNode }) {
  const t = useT();
  const checking = useServerStatus().phase === 'checking';
  useReading(!checking && !children);
  return (
    <div className="app ds" aria-busy={!checking && !children}>
      <div className="app-bar"><div className="app-bar-row"><span className="app-bar-logo"><img src={mark} alt="" /><span>CXTHub</span></span></div></div>
      {children ? <main className="ds-wrap ds-page-main">{children}</main> : checking && <p className="app-checking" role="status">{t('maintenance.checking')}</p>}
    </div>
  );
}
