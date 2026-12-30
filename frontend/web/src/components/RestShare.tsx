// What the tab writes beside a part that is not pushed and that not only its author reads.
import { SHARE_MARKS, type ShareMark } from '../restShare';
import { useT } from '../i18n';

/** Beside a part or a commit that is not pushed: that teammates read it, or, of a teammate's, what it waits for. */
export function ShareBadge({ mark }: { mark?: ShareMark }) {
  const t = useT();
  return mark ? <span className="ds-b" data-share-mark={mark}>{t(SHARE_MARKS[mark])}</span> : null;
}
