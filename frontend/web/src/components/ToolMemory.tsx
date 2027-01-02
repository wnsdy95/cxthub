// The memory the coding tool itself wrote of a session when it compacted the conversation: the newest one, above the
// conversation it stands in, where it would be found only by reading as far as it.
import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { AnchoredProvider } from '../types';
import { api } from '../api';
import { ANCHORED_PROVIDERS, type AnchoredPart } from '../anchoredSessions';
import { DocumentEventReaderContext, type DocumentEventReader } from '../documentEventReader';
import { useT } from '../i18n';
import { documentReadRetry } from '../readRetry';
import { when } from '../timeFormat';
import { ToolMemoryText } from './EventStream';

// A shorter conversation is hardly ever compacted: no line is kept free above it.
const OFTEN_COMPACTED = 200;

/**
 * Says nothing where the tool wrote none, where the reader may read none, and where the server is one that does not
 * find them yet. The line above a long conversation is kept free meanwhile, so that what is below it does not move.
 */
export function ToolMemory({ repoId, provider, sessionId, revision, parts, events }: {
  repoId: string; provider: AnchoredProvider; sessionId: string; revision: number; parts: AnchoredPart[]; events: number;
}) {
  const t = useT();
  const [open, setOpen] = useState(false);
  // A push opens more of another member's session, and with it a newer memory; the report stays the same.
  const readable = parts.reduce((sum, part) => sum + (part.hidden ? 0 : part.events), 0);
  const { data: memory } = useQuery({
    queryKey: ['anchored-tool-memory', repoId, provider, sessionId, revision, readable],
    queryFn: ({ signal }) => api.anchoredToolMemory(repoId, provider, sessionId, signal),
    ...documentReadRetry,
    staleTime: Infinity,
    // A session that goes on is reported again and again: what is open of its memory stays open meanwhile.
    placeholderData: (known, query) => (query?.queryKey[3] === sessionId ? known : undefined),
  });
  const hash = `anchored-memory:${provider}/${sessionId}`;
  const reader = useMemo<DocumentEventReader>(() => ({
    key: hash,
    event: (position, signal) => api.anchoredEvent(repoId, provider, sessionId, position, signal),
    fragment: (position, offset, signal) => api.anchoredEventFragment(repoId, provider, sessionId, position, offset, signal),
  }), [hash, repoId, provider, sessionId]);
  const tool = ANCHORED_PROVIDERS[provider].name;
  if (!memory && events < OFTEN_COMPACTED) return null;
  return (
    <div className="anchor-memory">{memory && <details className="anchor-fold" onToggle={event => { if (event.target === event.currentTarget) setOpen(event.currentTarget.open); }}>
      <summary>{t('anchored.memory', { tool })}{memory.written_at && <> · <time dateTime={memory.written_at}>{when(memory.written_at)}</time></>}</summary>
      <div className="anchor-memory-text">
        <p className="anchor-card-meta">{t('anchored.memoryWhat', { tool })}</p>
        {open && <DocumentEventReaderContext.Provider value={reader}>
          <ToolMemoryText key={memory.event} repoId={repoId} hash={hash} index={memory.event} />
        </DocumentEventReaderContext.Provider>}
      </div>
    </details>}</div>
  );
}
