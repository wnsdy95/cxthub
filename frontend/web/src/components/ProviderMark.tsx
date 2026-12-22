import { ANCHORED_PROVIDERS } from '../anchoredSessions';

/** The coding tool a session was held in: its mark and its name. */
export function ProviderMark({ provider }: { provider: string }) {
  return <span className={`ds-ag ds-mono${provider === 'codex' ? ' ds-ag-codex' : ''}`}>{ANCHORED_PROVIDERS[provider as keyof typeof ANCHORED_PROVIDERS]?.name ?? provider}</span>;
}
