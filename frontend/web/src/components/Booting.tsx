import mark from '../assets/cxt-mark-dark-theme.svg';
import { useT } from '../i18n';
import { useServerStatus } from './Maintenance';

/** The app's bar with nothing on it yet, while it is not known who is here or what they may open. */
export function Booting() {
  const t = useT();
  const checking = useServerStatus().phase === 'checking';
  return (
    <div className="app ds" aria-busy={!checking}>
      <div className="app-bar"><div className="app-bar-row"><span className="app-bar-logo"><img src={mark} alt="" /><span>CXTHub</span></span></div></div>
      <p className={checking ? 'app-checking' : 'ds-vh'} role="status">{t(checking ? 'maintenance.checking' : 'common.loadingPage')}</p>
    </div>
  );
}
