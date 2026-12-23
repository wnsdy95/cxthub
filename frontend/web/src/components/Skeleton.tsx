// What stands in the place of what is still read (SPEC.md section 28): the content's own markup with these pieces in place
// of the words. Nothing of it is seen before --delay-loading, but it takes the content's room from the start.
import { createContext, useContext, useState, type CSSProperties, type ReactNode } from 'react';
import { useT } from '../i18n';
import { useReading, useReadingText, useWaited } from '../reading';

/** A line of words or a number. As wide as the likely words, which are drawn by the sheet and so are not text of the page, or as `w`. */
export function Line({ children, w }: { children?: ReactNode; w?: string }) {
  const words = [children].flat().every((part) => typeof part === 'string' || typeof part === 'number') ? [children].flat().join('') : undefined;
  return <i className="ds-sk-line" data-words={words} style={w ? { '--w': w } as CSSProperties : undefined}>{words === undefined && children}</i>;
}

const Unread = createContext(false);

/**
 * What only the server can say, in markup that draws its own skeleton: given likely words in a `shape`, it is a line
 * there, and the words themselves everywhere else. Fields, buttons and badges need nothing: the sheet makes them frames.
 */
export function Said({ like, children }: { /** The likely words, where the shape has none to give. */ like?: string; children: ReactNode }) {
  return useUnread() ? <Line>{like ?? children}</Line> : <>{children}</>;
}

/** Whether the caller is drawn as a shape. */
export const useUnread = () => useContext(Unread);

/** Words or a number inside a line whose other words are known. */
export function Word({ children, className = '' }: { children: string; className?: string }) {
  const waited = useWaited();
  useReading(true);
  return <span className={`ds-sk${className ? ` ${className}` : ''}`} aria-hidden="true" style={waitedStyle(waited)}><Line>{children}</Line></span>;
}

/** A number beside a heading; two digits wide while it is counted. Never 0: that is an answer. */
export function Count({ of }: { of: number | undefined }) {
  return of === undefined ? <Word className="ds-count">00</Word> : <span className="ds-count">{of}</span>;
}

const waitedStyle = (waited: number) => (waited ? { '--waited': `${Math.round(waited)}ms` } as CSSProperties : undefined);
// React 18 does not know the attribute; as a string it reaches the page.
const INERT = { inert: '' } as object;

/** One skeleton, for a place that waits by itself. Everything in it is out of reach; its fields, buttons and badges are frames. */
function Shape({ className, waited = 0, done, children }: { className: string; waited?: number; done?: boolean; children: ReactNode }) {
  return <div className={`ds-sk ${className}${done ? ' is-done' : ''}`} aria-hidden="true" style={waitedStyle(waited)} {...INERT}><Unread.Provider value>{children}</Unread.Provider></div>;
}

/**
 * A part and its skeleton: `shape` stands in the part's room while `pending`, then the children do. With `keep` the room
 * stays as large as the shape for as long as the part is open, so that what stands under it does not move up when less comes.
 */
export function Read({ pending, shape, keep, page, className = 'ds-stack ds-wide', children }: {
  pending: boolean;
  shape: ReactNode;
  keep?: boolean;
  /** The page's own skeleton: it goes on with the wait of the one before it, for the page's file or for who is here. */
  page?: boolean;
  /** How the shape and what is kept beside it are laid out. */
  className?: string;
  children?: ReactNode;
}) {
  const waited = useWaited();
  const [shown] = useState(pending);
  useReading(pending);
  if (pending) return <div className="ds-sk-room" aria-busy="true"><Shape className={className} waited={page ? waited : 0}>{shape}</Shape></div>;
  if (!keep || !shown) return <>{children}</>;
  return <div className="ds-sk-room"><div className={className}>{children}</div><Shape className={className} done>{shape}</Shape></div>;
}

/** Rows whose shape is not drawn yet: two lines each. A part of a page that says itself that it is read goes without a label. */
export function Skeleton({ label, rows = 3 }: { label?: string; rows?: number }) {
  useReading(label !== undefined, label);
  return <div className="ds-sk-room" aria-busy="true"><Shape className="ds-stack ds-wide">{Array.from({ length: rows }, (_, at) => <p key={at} className="ds-sk-text"><Line w="70%" /><Line w="40%" /></p>)}</Shape></div>;
}

/** The head of a person's, an organization's or an enterprise's page, while it is not known which of them the name in the address is. */
export function HeadShape({ name, badge }: { name: string; badge?: string }) {
  const waited = useWaited();
  useReading(true);
  // Above the page and not beside it, the head of an open tab is one line (SpaceShell).
  const short = new URLSearchParams(location.search).has('tab');
  return <div className="ds-wrap acct-cols ds-sk" aria-hidden="true" style={waitedStyle(waited)} {...INERT}>
    <aside className={`ds-stack${short ? ' is-short' : ''}`}>
      <span className="ds-av ds-av-l" />
      <div className="ds-stack ds-stack-s"><h1 className="ds-any"><Line>{name}</Line></h1><p className="ds-mono ds-soft ds-any">{name}</p></div>
      {badge && <p><span className="ds-b">{badge}</span></p>}
    </aside>
    <main />
  </div>;
}

/** One line of text, where the answer decides what will stand there and so no shape is known. */
export function LoadingNote({ text }: { text?: string }) {
  const t = useT();
  const waited = useWaited();
  useReading(true, text);
  return <p className="ds-soft ds-sk" aria-hidden="true" style={waitedStyle(waited)}>{text ?? t('common.loadingLabel')}</p>;
}

/** The page's one status for what is read. It is there from the start, and empty. */
export function ReadingStatus() {
  const t = useT();
  return <div id="reading" className="ds-vh" role="status">{useReadingText(t('common.loadingLabel'))}</div>;
}
