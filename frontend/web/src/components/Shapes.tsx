// The shapes that more than one page waits in (SPEC.md section 28), each in the markup of what comes.
import type { ReactNode } from 'react';
import { useT } from '../i18n';
import { spaceRoleLabel } from '../accountText';
import { Line } from './Skeleton';

/** Likely words, with a class of their own or in the class the place has; `code` where they are set as code. */
type Words = string | readonly [className: string, words: string, code?: 'code'];
function said(words: Words, own: string, key?: number) {
  const [className, text, code] = typeof words === 'string' ? [own, words] : words;
  const line = <Line>{text}</Line>;
  return <p key={key} className={className}>{code ? <code className="ds-any">{line}</code> : line}</p>;
}

/**
 * The rows of a list (.ds-rows). Eight where the list ends the page, three where something stands under it. `lines` are
 * the likely words under the name; one with a class of its own comes as [class, words].
 */
export function RowsShape({ rows = 3, top, avatar, name, badge, lines = [], acts, end, meta, full }: {
  rows?: number;
  /** The buttons stand at the top of a tall row (.ds-rows-top). */
  top?: boolean;
  avatar?: boolean;
  name: Words;
  lines?: readonly Words[];
  /** A badge beside the name. */
  badge?: string;
  /** The row's badge and buttons. */
  acts?: ReactNode;
  /** What stands at the row's end and is no action, as a time. */
  end?: string;
  /** Quiet words at the row's end. */
  meta?: string;
  /** What takes the row's whole width under the rest. */
  full?: ReactNode;
}) {
  const text = <>{badge ? <div className="ds-row">{said(name, 'ds-name')}<span className="ds-b">{badge}</span></div> : said(name, 'ds-name')}{lines.map((line, at) => said(line, 'ds-meta', at))}</>;
  return <ul className={top ? 'ds-rows ds-rows-top' : 'ds-rows'}>{Array.from({ length: rows }, (_, at) => <li key={at}>
    {avatar ? <div className="ds-row"><span className="ds-av ds-av-m" /><div className="ds-row-text">{text}</div></div> : <div>{text}</div>}
    {acts && <div className="ds-acts">{acts}</div>}
    {end && <span className="ds-mono ds-soft"><Line>{end}</Line></span>}
    {meta && <p className="ds-meta"><Line>{meta}</Line></p>}
    {full}
  </li>)}</ul>;
}

/** The address line under a name. */
export const ADDRESS = 'ds-mono ds-soft ds-any';

/** A button of a row as a frame, as wide as its word. */
export function ButtonShape({ children }: { children: string }) {
  return <button type="button" className="ds-btn ds-btn-s">{children}</button>;
}

/** The badge that says a role. */
export function RoleShape() {
  const t = useT();
  return <span className="ds-b">{spaceRoleLabel(t, 'member')}</span>;
}
