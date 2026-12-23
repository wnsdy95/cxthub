import { useEffect, useState, type ComponentType, type ReactNode } from 'react';
import { useT } from '../i18n';
import { mayReload, part } from '../onDemand';
import type { Route } from '../route';

/**
 * A page in a file of its own. While the file is read, `Waiting` stands in its place: what the page itself shows while
 * it reads its data, so nothing moves when the file is there. If the file cannot be read, `Waiting` gets what to say.
 */
export function onDemand<P extends object>(at: (route: Route) => boolean, read: () => Promise<ComponentType<P>>, Waiting: ComponentType<{ children?: ReactNode }>): ComponentType<P> {
  const file = part(at, read);
  return function OnDemand(props: P) {
    const [Page, setPage] = useState(() => file.now);
    const [failed, setFailed] = useState(false);
    useEffect(() => {
      if (Page) return;
      let here = true;
      file.load().then((page) => { if (here) setPage(() => page); }, async () => {
        const reload = here && await mayReload();
        if (!here) return;
        if (reload) location.reload();
        else setFailed(true);
      });
      return () => { here = false; };
    }, [Page]);
    if (Page) return <Page {...props} />;
    return <Waiting>{failed && <NotLoaded />}</Waiting>;
  };
}

function NotLoaded() {
  const t = useT();
  return (
    <div role="alert" className="ds-note ds-note-bad">
      <b>{t('common.errorWord')}</b>
      <div>
        <p>{t('common.partFailed')}</p>
        <button type="button" className="ds-btn ds-btn-s" onClick={() => location.reload()}>{t('common.reloadPage')}</button>
      </div>
    </div>
  );
}
