// The line at the head of a segment that says which MCP servers, skills and plugins it used, and opens to their names.
import { Fragment, useEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { AnchoredProvider } from '../types';
import { api } from '../api';
import type { AnchoredPart } from '../anchoredSessions';
import { useT } from '../i18n';
import { documentReadRetry } from '../readRetry';
import { readToolsUsed } from '../toolsUsed';

const KINDS = ['mcp', 'skills', 'plugins'] as const;

/**
 * Says nothing until all of the segment is counted, where nothing was used, and where the server is one that does not
 * count yet; its line stays empty then, so that the conversation below does not move. A segment is counted once its head
 * is on screen and the conversation is `ready`: a long one is read as far as the reader goes, not counted as a whole.
 */
export function ToolsUsed({ repoId, provider, sessionId, revision, open, part, ready }: {
  repoId: string; provider: AnchoredProvider; sessionId: string; revision: number; part: AnchoredPart; ready: boolean;
  /** What can be read of the session (openMark). */ open: string;
}) {
  const t = useT();
  const { firstEvent, events, spans } = part;
  const counts = spans.length > 0;
  const head = useRef<HTMLDivElement>(null);
  const [seen, setSeen] = useState(typeof IntersectionObserver === 'undefined');
  useEffect(() => {
    if (seen || !head.current) return;
    const observer = new IntersectionObserver(entries => { if (entries.some(entry => entry.isIntersecting)) setSeen(true); });
    observer.observe(head.current);
    return () => observer.disconnect();
  }, [seen, counts]);
  const { data } = useQuery({
    queryKey: ['anchored-tools', repoId, provider, sessionId, revision, firstEvent, events, ...(open ? [open] : [])],
    queryFn: ({ signal }) => readToolsUsed((offset, end) => api.anchoredTools(repoId, provider, sessionId, offset, end, signal), spans),
    enabled: counts && ready && seen,
    ...documentReadRetry,
    staleTime: Infinity,
  });
  const used = KINDS.flatMap(kind => (data?.[kind].length ? [{ kind, label: t(`anchored.used_${kind}`), uses: data[kind] }] : []));
  if (!counts) return null;
  return (
    <div ref={head} className="anchor-used">{used.length > 0 && <details className="anchor-fold">
      <summary>{t('anchored.used')} {used.map(({ label, uses }) => `${label} ${uses.length}`).join(' · ')}</summary>
      <div className="anchor-facts">
        <dl>
          {used.map(({ kind, label, uses }) => (
            <Fragment key={kind}>
              <dt>{label}</dt>
              <dd><ul>{uses.map(({ name, calls }) => <li key={name}><code>{name}</code> {t('anchored.usedCalls', { count: calls })}</li>)}</ul></dd>
            </Fragment>
          ))}
        </dl>
      </div>
    </details>}</div>
  );
}
