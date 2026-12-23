import { useEffect, useRef, useState, type ComponentType, type ReactNode } from 'react';
import { useT } from '../i18n';
import { waitForPart, type Part } from '../onDemand';
import { reloadAfresh, stayWithout } from '../reload';

/**
 * A page that `file` holds. While the file is read, `Waiting` stands in its place: what the page itself shows while
 * it reads its data, so nothing moves when the file is there. If the file cannot be read, `Waiting` gets what to say.
 */
export function onDemand<F, P extends object>(file: Part<F>, pick: (read: F) => ComponentType<P>, Waiting: ComponentType<{ children?: ReactNode }>): ComponentType<P> {
  return function OnDemand(props: P) {
    const [Page, setPage] = useState(() => file.now && pick(file.now));
    const [failed, setFailed] = useState(false);
    useEffect(() => {
      if (Page) return;
      let here = true;
      const waited = waitForPart();
      file.load().then((read) => { if (here) setPage(() => pick(read)); }, async () => { if (await stayWithout(() => here)) setFailed(true); });
      return () => { here = false; waited(); };
    }, [Page]);
    if (Page) return <Page {...props} />;
    return <Waiting>{failed && <NotLoaded />}</Waiting>;
  };
}

export function NotLoaded() {
  const t = useT();
  const [reloading, setReloading] = useState(false);
  const here = useRef(false);
  useEffect(() => {
    here.current = true;
    return () => { here.current = false; };
  }, []);
  const reload = async () => {
    setReloading(true);
    await reloadAfresh(() => here.current);
    setReloading(false); // Still here if the reader chose to stay with what is not saved.
  };
  return (
    <div role="alert" className="ds-note ds-note-bad">
      <b>{t('common.errorWord')}</b>
      <div>
        <p>{t('common.partFailed')}</p>
        <button type="button" className="ds-btn ds-btn-s" disabled={reloading} onClick={() => void reload()}>{t('common.reloadPage')}</button>
      </div>
    </div>
  );
}
