// Settings > Deleted: what the reader could have deleted and is still there. They restore it, take people out of it, or,
// after three months and if the server lets them, delete it for good. The e-mails about a deletion link here.
import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT, type MsgKey } from '../i18n';
import { spaceRoleLabel } from '../accountText';
import {
  chosenNames, deletionErrorKey, finalBlock, leftOutUnasked, namesReady, ownerStays, ownPlan, planPayment, plansUntil, refusedNames, restoreBlock,
  type DeletedKind, type Deletion, type DeletionPlan, type FinalBlock,
} from '../deletions';
import { serverTime } from '../serverStatus';
import { useUiStore } from '../store';
import { Failure } from './Failure';
import { Check, Field, Note, useFocusRefused } from './Form';
import { Sheet, useAsk } from './Sheet';
import { useDateFormat } from './SpaceParts';
import { ButtonShape, RowsShape } from './Shapes';
import { Read } from './Skeleton';

const QUERY = ['deletions'];
const KINDS: Record<DeletedKind, MsgKey> = { repository: 'deletions.repository', organization: 'deletions.organization', enterprise: 'deletions.enterprise' };

function DeletionError({ error }: { error: unknown }) {
  const t = useT();
  const key = deletionErrorKey(error);
  return error ? <Failure error={error} message={key && t(key)} /> : null;
}

export function Deletions() {
  const t = useT();
  const query = useQuery({ queryKey: QUERY, queryFn: api.listDeletions });
  const [open, setOpen] = useState<{ id: string; action: 'restore' | 'final' } | null>(null);
  const [done, setDone] = useState<{ text: MsgKey; name: string; leftOut?: boolean } | null>(null);
  const said = useRef<HTMLDivElement>(null);
  const { justDeleted, setJustDeleted } = useUiStore();
  useEffect(() => {
    if (justDeleted === null) return;
    setDone({ text: 'deletions.deleted', name: justDeleted });
    setJustDeleted(null);
  }, [justDeleted, setJustDeleted]);
  // The button that was pressed goes with what it did: the words that say so take the focus, after the sheet gave it back.
  useEffect(() => { if (done) said.current?.focus(); }, [done]);
  const list = query.data?.deletions ?? [];
  // Read from the list, so that a name found taken on the way shows in the open sheet.
  const chosen = open && list.find((deletion) => deletion.id === open.id);
  const start = (id: string, action: 'restore' | 'final') => { setDone(null); setOpen({ id, action }); };
  const close = () => setOpen(null);
  return <div className="ds-stack ds-wide">
    {done && <div ref={said} tabIndex={-1} className="ds-focus-quiet"><Note level={done.leftOut ? 'warn' : 'ok'} word={t('common.noteWord')} role="status"><p>{t(done.text, { name: done.name })}</p>{done.leftOut && <p>{t('deletions.leftOut')}</p>}</Note></div>}
    {query.isPending ? <Read pending shape={<RowsShape rows={8} top name={['ds-h3 ds-any', 'ledger-core']} lines={[`${t('deletions.repository')} · ${t('deletions.deletedOn', { date: 'Dec 22, 2026' })}`, ['ds-small ds-read', t('deletions.finalBy', { date: 'Dec 22, 2026' })]]} acts={<><ButtonShape>{t('deletions.restore')}</ButtonShape><ButtonShape>{t('deletions.forGood')}</ButtonShape></>} />} />
      : query.error && !query.data ? <Failure error={query.error} retry={() => void query.refetch()} />
      : list.length === 0 ? <p className="ds-soft ds-read">{t('deletions.empty')}</p>
      : <ul className="ds-rows ds-rows-top">{list.map((deletion) => <DeletionRow key={deletion.id} deletion={deletion}
          onRestore={() => start(deletion.id, 'restore')} onFinal={() => start(deletion.id, 'final')} />)}</ul>}
    {chosen && open?.action === 'restore' && <RestoreSheet deletion={chosen} onClose={close}
      onDone={(leftOut) => { close(); setDone({ text: 'deletions.restored', name: chosen.name, leftOut }); }} />}
    {chosen && open?.action === 'final' && <FinalSheet deletion={chosen} onClose={close}
      onDone={() => { close(); setDone({ text: 'deletions.finalStarted', name: chosen.name }); }} />}
  </div>;
}

function DeletionRow({ deletion, onRestore, onFinal }: { deletion: Deletion; onRestore: () => void; onFinal: () => void }) {
  const t = useT(); const qc = useQueryClient(); const { date, dateTime } = useDateFormat(); const reasonId = useId();
  const [ask, sheet] = useAsk();
  const release = useMutation({ mutationFn: () => api.releaseDeletionHolds(deletion.id), onSettled: () => qc.invalidateQueries({ queryKey: QUERY }) });
  // The button that released the hold is gone with it, or was off while it could not: the focus goes on in the same row.
  const buttons = useRef<HTMLDivElement>(null);
  const released = release.isSuccess && deletion.holds.length === 0;
  useEffect(() => {
    if ((released || release.isError) && (!document.activeElement || document.activeElement === document.body)) {
      buttons.current?.querySelector<HTMLElement>(released ? 'button:enabled' : 'button:last-child')?.focus();
    }
  }, [released, release.isError]);
  const blocked = restoreBlock(deletion);
  const final = finalBlock(deletion, serverTime());
  const planUntil = plansUntil(deletion);
  const [plan] = deletion.plans;
  const inside = deletion.names.filter((name) => name.id !== deletion.subject_id);
  const whose = <span className="ds-vh"> {deletion.name}</span>;
  const reasons: Record<FinalBlock, string> = {
    finalizing: t('deletions.finalizing'), access: t('deletions.accessRefused'), parent: t('deletions.parentDeleted'),
    right: t('deletions.notAllowed'), held: t('deletions.held'), early: t('deletions.finalFrom', { date: dateTime(deletion.final_from) }),
  };
  return <li>
    <div>
      <h2 className="ds-h3 ds-any">{deletion.name}</h2>
      <p className="ds-meta">{t(KINDS[deletion.kind])} · {t('deletions.deletedOn', { date: date(deletion.deleted_at) })}
        {deletion.kind === 'repository' && !blocked && ` ${t(deletion.storage_counted ? 'deletions.storageCounted' : 'deletions.storageNotCounted')}`}</p>
      {final && <p id={reasonId} className="ds-small ds-read">{reasons[final]}</p>}
      {!blocked && deletion.holds.length === 0 && <p className="ds-small ds-read">{t('deletions.finalBy', { date: date(deletion.final_by) })}</p>}
      {planUntil && !deletion.access_refused && <p className="ds-small ds-read">{deletion.plans.length === 1 && !ownPlan(deletion, plan) ? t('deletions.planByInside', { name: plan.name, date: dateTime(planUntil) }) : t('deletions.planBy', { count: deletion.plans.length, date: dateTime(planUntil) })}</p>}
      {deletion.bare && <p className="ds-small ds-read">{t('deletions.bare')}</p>}
      {deletion.email_refused && <p className="ds-small ds-read">{t('deletions.emailRefused')}</p>}
      {inside.length > 0 && <details className="ds-small acct-more"><summary>{t('deletions.inside', { count: inside.length })}</summary>
        <ul className="ds-subs">{inside.map((name) => <li key={name.id}><code>{name.name}</code> <span className="ds-soft">{t(KINDS[name.kind])}</span></li>)}</ul></details>}
      {deletion.people.length > 0 && <details className="ds-small acct-more"><summary>{t('deletions.people', { count: deletion.people.length })}</summary>
        <ul className="ds-subs">{deletion.people.map((person) => <li key={person.user_id}>{person.name || person.username} <span className="ds-soft">@{person.username} · {spaceRoleLabel(t, person.role)}</span></li>)}</ul></details>}
    </div>
    {deletion.state === 'waiting' && <div className="ds-acts" ref={buttons}>
      <button type="button" className="ds-btn ds-btn-s ds-btn-1" disabled={Boolean(blocked)} aria-describedby={blocked ? reasonId : undefined} onClick={onRestore}>{t('deletions.restore')}{whose}</button>
      <button type="button" className="ds-btn ds-btn-s" disabled={Boolean(final)} aria-describedby={final ? reasonId : undefined} onClick={onFinal}>{t('deletions.forGood')}{whose}</button>
      {deletion.holds.length > 0 && deletion.can_release_holds && !deletion.access_refused && <button type="button" className="ds-btn ds-btn-s" disabled={release.isPending} aria-busy={release.isPending || undefined}
        onClick={() => ask({ text: t('deletions.releaseConfirm', { name: deletion.name }), action: t('deletions.release'), keep: t('deletions.releaseKeep'), run: () => release.mutate() })}>{t('deletions.release')}{whose}</button>}
    </div>}
    {release.error && <div className="ds-full"><DeletionError error={release.error} /></div>}
    {sheet}
  </li>;
}

const PAYMENTS = { renews: 'deletions.planRenews', ends: 'deletions.planEnds', payerGone: 'deletions.planPayerGone', payerLeftOut: 'deletions.planPayerLeftOut' } as const satisfies Record<ReturnType<typeof planPayment>, MsgKey>;

/** What becomes of the plans; it changes with the people left out, so it is read out again. */
function RestoredPlans({ deletion, without }: { deletion: Deletion; without: ReadonlySet<string> }) {
  const t = useT(); const { date } = useDateFormat();
  const own = (plan: DeletionPlan) => ownPlan(deletion, plan);
  function text(plan: DeletionPlan): string {
    const what = own(plan) ? t('deletions.planOwn') : t('deletions.planOf', { name: plan.name });
    const tier = t(`pricing.name_${plan.tier}`);
    if (!plan.until) return t('deletions.planStays', { what, tier });
    const payer = deletion.people.find((person) => person.user_id === plan.renews_with);
    return t(PAYMENTS[planPayment(plan, without)], { what, tier, date: date(plan.until), person: payer ? payer.name || payer.username : '' });
  }
  return <div className="ds-stack ds-stack-s" aria-live="polite">
    {deletion.plans.map((plan) => <p key={`${plan.kind}/${plan.name}`} className="ds-read">{text(plan)}</p>)}
    {!deletion.plans.some(own) && <p className="ds-small ds-read">{t(deletion.plans.length > 0 ? 'deletions.planRest' : 'deletions.noPlan')}</p>}
  </div>;
}

function RestoreSheet({ deletion, onClose, onDone }: { deletion: Deletion; onClose: () => void; onDone: (leftOut: boolean) => void }) {
  const t = useT(); const qc = useQueryClient();
  const [without, setWithout] = useState<ReadonlySet<string>>(new Set());
  const [names, setNames] = useState<Record<string, string>>({});
  const restore = useMutation({
    mutationFn: (sent: Record<string, string>) => api.restoreDeletion(deletion.id, sent, [...without]),
    // What is back shows in every list of the app.
    onSuccess: (restored) => { onDone(leftOutUnasked(restored, without.size)); void qc.invalidateQueries(); },
    onError: () => qc.invalidateQueries({ queryKey: QUERY }),
  });
  const refused = deletionErrorKey(restore.error) === 'deletions.errorNameTaken' ? refusedNames(deletion, restore.variables ?? {}) : [];
  const taken = refused.length > 0;
  const form = useFocusRefused(taken);
  const owner = ownerStays(deletion, without);
  const ready = owner && namesReady(deletion, names) && !restore.isPending;
  const close = () => { if (!restore.isPending) onClose(); };
  const pays = (id: string) => deletion.plans.some((plan) => plan.renews && plan.renews_with === id);
  function submit(event: FormEvent) { event.preventDefault(); if (ready) restore.mutate(chosenNames(deletion, names)); }
  function toggle(id: string, back: boolean) {
    setWithout((before) => { const next = new Set(before); if (back) next.delete(id); else next.add(id); return next; });
  }
  return <Sheet title={t('deletions.restoreTitle', { name: deletion.name })} onClose={close}><form ref={form} className="ds-form" onSubmit={submit}>
    {deletion.names.filter((name) => name.taken).map((name) => <Field key={name.id} label={t('deletions.nameTaken', { name: name.name })} error={refused.includes(name.id) && t('deletions.errorNameTaken')}>{(control) => (
      <input {...control} className="ds-input" value={names[name.id] ?? ''} disabled={restore.isPending} autoComplete="off" spellCheck={false}
        onChange={(event) => { restore.reset(); setNames({ ...names, [name.id]: event.target.value }); }} />)}</Field>)}
    {deletion.people.length > 0 ? <>
      <p className="ds-read">{t('deletions.restoreLead')}</p>
      <fieldset className="ds-choices" disabled={restore.isPending} aria-label={t('deletions.people', { count: deletion.people.length })}>
        {deletion.people.map((person) => <Check key={person.user_id} label={person.name || person.username} hint={<>@{person.username} · {spaceRoleLabel(t, person.role)}{pays(person.user_id) && <><br />{t('deletions.payerHint')}</>}</>}
          checked={!without.has(person.user_id)} onChange={(event) => toggle(person.user_id, event.target.checked)} />)}
      </fieldset></> : <p className="ds-read">{t(deletion.bare ? 'deletions.bare' : 'deletions.restoreAlone')}</p>}
    {!owner && <p className="ds-err" role="alert">{t('deletions.errorNoOwner')}</p>}
    <RestoredPlans deletion={deletion} without={without} />
    {!deletion.bare && <p className="ds-small ds-read">{t('deletions.notBack')}</p>}
    {!taken && <DeletionError error={restore.error} />}
    <div className="ds-row">
      <button className="ds-btn ds-btn-1 ds-btn-l" disabled={!ready} aria-busy={restore.isPending || undefined}>{t(restore.isPending ? 'deletions.restoring' : 'deletions.restore')}</button>
      <button type="button" className="ds-btn ds-btn-l" disabled={restore.isPending} onClick={close}>{t('common.cancel')}</button>
    </div>
  </form></Sheet>;
}

function FinalSheet({ deletion, onClose, onDone }: { deletion: Deletion; onClose: () => void; onDone: () => void }) {
  const t = useT(); const qc = useQueryClient();
  const [confirm, setConfirm] = useState('');
  const remove = useMutation({
    mutationFn: () => api.deleteForGood(deletion.id, confirm),
    onSuccess: onDone,
    onSettled: () => qc.invalidateQueries({ queryKey: QUERY }),
  });
  const ready = confirm === deletion.name && !remove.isPending;
  const close = () => { if (!remove.isPending) onClose(); };
  return <Sheet title={t('deletions.finalTitle', { name: deletion.name })} onClose={close}><form className="ds-form" onSubmit={(event) => { event.preventDefault(); if (ready) remove.mutate(); }}>
    <p className="ds-read">{t('deletions.finalLead')}</p>
    <Field label={t('namespace.deleteConfirm', { name: deletion.name })}>{(control) => (
      <input {...control} className="ds-input" value={confirm} disabled={remove.isPending} autoComplete="off" spellCheck={false} onChange={(event) => setConfirm(event.target.value)} />)}</Field>
    <DeletionError error={remove.error} />
    <div className="ds-row">
      <button className="ds-btn ds-btn-l" disabled={!ready} aria-busy={remove.isPending || undefined}>{t(remove.isPending ? 'namespace.deleting' : 'deletions.forGood')}</button>
      <button type="button" className="ds-btn ds-btn-1 ds-btn-l" disabled={remove.isPending} onClick={close}>{t('deletions.keep')}</button>
    </div>
  </form></Sheet>;
}
