import type { ReactNode } from 'react';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { parseRoute } from '../route';
import { AppBar } from './AppBar';
import { HeaderActions } from './HeaderActions';
import { HeadShape } from './Skeleton';

/** The bar over an enterprise's page. It stays while the page's file and its data are read. */
export function EnterpriseFrame({ children }: { children: ReactNode }) {
  const me = useMe().data;
  return <div className="app ds"><AppBar home={me ? `/${encodeURIComponent(me.username)}` : '/'}>{me && <HeaderActions user={me} />}</AppBar>{children}</div>;
}

export function EnterpriseWaiting({ children }: { children?: ReactNode }) {
  const t = useT();
  const route = parseRoute();
  return children ? <div className="ds-wrap ds-page-main">{children}</div> : <HeadShape name={route?.kind === 'enterprise' ? route.slug : ''} badge={t('enterprise.label')} />;
}
