// What the parts of a repository's details share: their frame, and what they say of something the person did there.
import type { ReactNode } from 'react';
import { Failure } from './Failure';

/** One part of the details: its name, and at the right the button that opens the sheet that edits it. */
export function Part({ title, badge, edit, onEdit, children }: { title: string; badge?: string; edit?: string | false; onEdit?: () => void; children: ReactNode }) {
  return (
    <section className="app-details-part" aria-label={title}>
      <div className="ds-row ds-row-end">
        <div className="ds-row"><h3 className="ds-h2">{title}</h3>{badge && <span className="ds-b ds-b-ok">{badge}</span>}</div>
        {edit && <button type="button" className="ds-btn ds-btn-s" onClick={onEdit}>{edit}</button>}
      </div>
      {children}
    </section>
  );
}

/** What came of something the person did here: a success in words, or what was wrong. */
export type Outcome = { ok: boolean; text: string; error?: unknown };
export function Said({ outcome }: { outcome: Outcome | null }) {
  if (!outcome) return null;
  if (outcome.error) return <Failure message={outcome.text || undefined} error={outcome.error} />;
  return <p className={outcome.ok ? 'ds-small' : 'ds-err'} role={outcome.ok ? 'status' : 'alert'}>{outcome.text}</p>;
}
/** A mistake this page found itself, already in the reader's words. */
export class Told extends Error {}
export const failed = (error: unknown): Outcome => (error instanceof Told ? { ok: false, text: error.message } : { ok: false, text: '', error });

export type NameOf = (account: string) => string;
