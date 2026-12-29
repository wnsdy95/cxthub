// A command or address to paste into a terminal, with a button that copies it.
import { Fragment, useEffect, useState } from 'react';
import { useT } from '../i18n';
import { copyOrSelect, type CopyOutcome } from '../copyText';

/**
 * The longest "scheme://host/" a phone's copy box holds on one line (about 24 characters at 320 px). A longer one
 * may also wrap after the dots of its host, so the box never has to cut a name in the middle.
 */
const ONE_LINE_HOST = 24;

/**
 * Where a long command or address may wrap: after a slash inside a path, never inside "//", and, in a host too
 * long for one line, after a dot before the next name ("raw." "githubusercontent." "com/").
 */
export function commandBreaks(text: string): string[] {
  const parts: string[] = [];
  let start = 0;
  const cut = (end: number) => { parts.push(text.slice(start, end)); start = end; };
  for (let i = 1; i < text.length - 1; i++) {
    if (text[i] === '/' && text[i - 1] === '/') {
      // The host runs from here to the next slash or space; the address, from the space before it.
      const address = text.lastIndexOf(' ', i) + 1;
      const end = text.slice(i + 1).search(/[/\s]/);
      const hostEnd = end < 0 ? text.length : i + 1 + end;
      if (hostEnd + 1 - address > ONE_LINE_HOST) {
        for (let dot = text.indexOf('.', i + 1); dot >= 0 && dot < hostEnd; dot = text.indexOf('.', dot + 1)) {
          if (/[a-z]/i.test(text[dot + 1] ?? '')) cut(dot + 1);
        }
      }
      continue;
    }
    if (text[i] === '/' && text[i - 1] !== ':' && text[i + 1] !== '/') cut(i + 1);
  }
  parts.push(text.slice(start));
  return parts;
}

/**
 * Copies `text`. Where the browser does not allow it (a server reached over plain http, a denied
 * permission), the text on the page is selected and the button says how to copy it with the keyboard.
 * `target` finds that text from the button; by default it is the `code` beside the button.
 */
export function CopyButton({ text, label, target, onCopy }: { text: string; label?: string; target?: (button: HTMLButtonElement) => Element | null; onCopy?: (outcome: CopyOutcome) => void }) {
  const t = useT();
  const [outcome, setOutcome] = useState<CopyOutcome | null>(null);
  useEffect(() => {
    if (!outcome) return;
    const timer = setTimeout(() => setOutcome(null), outcome === 'copied' ? 1600 : 8000);
    return () => clearTimeout(timer);
  }, [outcome]);
  return (
    <>
      <button type="button" className={`ds-btn ds-btn-s copy-btn${outcome === 'copied' ? ' done' : ''}`} aria-label={label ? `${t('common.copy')}: ${label}` : undefined}
        onClick={(event) => {
          const button = event.currentTarget;
          const element = target ? target(button) : button.parentElement?.querySelector('code') ?? null;
          void copyOrSelect(text, element).then((result) => { setOutcome(result); onCopy?.(result); });
        }}>
        {outcome === 'copied' ? t('common.copied') : t('common.copy')}
      </button>
      <span className={outcome === 'selected' ? 'ds-meta copy-manual' : 'ds-vh'} role="status">
        {outcome === 'copied' ? t('common.copied') : outcome === 'selected' ? t('common.copyManual') : ''}
      </span>
    </>
  );
}

/**
 * A command in its own box: it wraps after slashes on a narrow screen, and Copy stays beside it. With `lines` it may be
 * several, which stay apart also for those that read the page without its styles.
 */
export function CopyCommand({ text, lines = false, onCopy }: { text: string; lines?: boolean; onCopy?: (outcome: CopyOutcome) => void }) {
  const Box = lines ? 'div' : 'span';
  const code = <code>{commandBreaks(text).map((part, index) => <Fragment key={index}>{index > 0 && <wbr />}{part}</Fragment>)}</code>;
  return (
    <Box className="ds-cmd copy-command">
      {lines ? <pre>{code}</pre> : code}
      <CopyButton text={text} label={text} onCopy={onCopy} />
    </Box>
  );
}
