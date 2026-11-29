// A command or address to paste into a terminal, with a button that copies it.
import { useEffect, useState } from 'react';
import { useT } from '../i18n';

export function CopyButton({ text, label }: { text: string; label?: string }) {
  const t = useT();
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), 1600);
    return () => clearTimeout(timer);
  }, [copied]);
  return (
    <button type="button" className={`copy mini${copied ? ' done' : ''}`} aria-label={label ? `${t('common.copy')}: ${label}` : undefined}
      onClick={() => { void navigator.clipboard?.writeText(text).then(() => setCopied(true), () => {}); }}>
      {copied ? t('common.copied') : t('common.copy')}
    </button>
  );
}

export function CopyCommand({ text }: { text: string }) {
  return (
    <span className="copy-command">
      <code>{text}</code>
      <CopyButton text={text} label={text} />
    </span>
  );
}
