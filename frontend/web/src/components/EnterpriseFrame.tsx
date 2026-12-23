import type { ReactNode } from 'react';
import { useMe } from '../hooks';
import { AppBar } from './AppBar';
import { HeaderActions } from './HeaderActions';
import { LoadingNote } from './SpaceParts';

/** The bar over an enterprise's page. It stays while the page's file and its data are read. */
export function EnterpriseFrame({ children }: { children: ReactNode }) {
  const me = useMe().data;
  return <div className="app ds"><AppBar home={me ? `/${encodeURIComponent(me.username)}` : '/'}>{me && <HeaderActions user={me} />}</AppBar>{children}</div>;
}

export function EnterpriseWaiting({ children }: { children?: ReactNode }) {
  return <div className="ds-wrap ds-page-main">{children || <LoadingNote />}</div>;
}
