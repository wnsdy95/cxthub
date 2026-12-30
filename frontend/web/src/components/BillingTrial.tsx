// What the pages of a plan say of a trial. The server names a trial only once it offers them: until then nothing here is
// drawn, and its words are not even read (i18n/trial.ts).
import { isTrying, planOf, tierFor, type BillingSpace, type PaidTier } from '../billing';
import { guidePath } from '../guidePages';
import { useMe } from '../hooks';
import { useT } from '../i18n';
import { useTrialT } from '../i18n/trial';
import { OPERATOR } from '../legal';
import { accountCreationPath } from '../route';
import { UNTOLD } from '../telemetry/routeTemplate';
import { useUntold } from '../telemetry/untold';
import { daysLeft, endedLately, endsSoon, nameOf, overFree } from '../trial';
import { firstPages, type TrialAnswers } from '../trialAnswers';
import { AppLink } from './AppLink';
import { Note } from './Form';
import { useBillingCatalogState } from './Pricing';
import { useDateFormat } from './SpaceParts';

/** How long a trial of a plan is here; undefined where none can be started. */
export function useTrialDays(): (tier: PaidTier) => number | undefined {
  const { catalog, state } = useBillingCatalogState();
  return (tier) => (state === 'ready' ? planOf(catalog, tier).trial_days : undefined);
}

/** A running trial: what is left of it, and that it ends by itself. */
export function TrialStatus({ space }: { space: BillingSpace }) {
  const tt = useTrialT(true);
  const { date } = useDateFormat();
  const ends = space.trial?.ends_at;
  if (!tt || !ends) return null;
  const left = daysLeft(ends);
  return <>
    <p className="ds-row ds-small"><span className={`ds-b ds-b-${endsSoon(ends) ? 'warn' : 'info'}`}>{tt('badge')}</span><span>{left ? tt('daysLeft', { count: left }) : tt('lastDay')}</span></p>
    <p className="ds-small">{tt('endsItself', { date: date(ends) })}</p>
  </>;
}

/** A trial of the space gives its repositories more for a while: a repository's own plan goes on beside it. */
export function CoveredByTrial({ space }: { space: BillingSpace }) {
  const tt = useTrialT(true);
  const { date } = useDateFormat();
  return tt ? <p className="ds-meta ds-read">{tt('covered', { date: date(space.covered_until) })}</p> : null;
}

/** What follows a trial, in its last days: the owners have to know it before anything else. */
export function TrialNote({ space, repositories = [] }: { space: BillingSpace; repositories?: BillingSpace[] }) {
  const ends = space.trial?.ends_at;
  const soon = isTrying(space) && endsSoon(ends);
  const tt = useTrialT(soon);
  const { date } = useDateFormat();
  if (!tt || !ends || !soon) return null;
  const { over, full } = overFree(space, repositories);
  return <Note level="warn" word={tt('badge')}>
    <p>{tt('lastDays', { date: date(ends), name: nameOf(space) })}{over > 0 && ` ${tt('lastOver', { count: over })}`}{full > 0 && ` ${tt('lastFull', { count: full })}`}</p>
  </Note>;
}

/** That there was a trial, where nothing took its place: for two weeks with what became of things. */
export function TrialEnded({ space }: { space: BillingSpace }) {
  const t = useT();
  const ends = space.trial?.ends_at, tier = tierFor(space);
  const over = space.trial?.state === 'ended' && space.entitlement.tier === 'free';
  const tt = useTrialT(over);
  const { date } = useDateFormat();
  if (!tt || !tier || !ends || !over) return null;
  const vars = { plan: t(`pricing.name_${tier}`), date: date(ends) };
  return <p className="ds-meta ds-read">{tt(endedLately(ends) ? 'ended' : 'endedOn', vars)}</p>;
}

/** The button that opens the form of a trial, where this account may start one. */
export function TryPlan({ space, small, onTry }: { space: BillingSpace; small?: boolean; onTry: (space: BillingSpace) => void }) {
  const t = useT();
  const tt = useTrialT(space.trial?.state === 'offered');
  const daysOf = useTrialDays();
  const tier = tierFor(space);
  const days = tier && daysOf(tier);
  if (!tt || !days || space.trial?.state !== 'offered') return null;
  return <div className="ds-row">
    <button type="button" className={`ds-btn${small ? ' ds-btn-s' : ''}`} onClick={() => onTry(space)}>{tt('tryPlan', { plan: t(`pricing.name_${tier}`), days })}<span className="ds-vh"> ({space.slug})</span></button>
    <span className="ds-meta">{tt('noCard')}</span>
  </div>;
}

/** The same in a space's own settings, as a link to the form on the billing page. */
export function TryPlanLink({ space, href }: { space: BillingSpace; href: string }) {
  const t = useT();
  const tt = useTrialT(true);
  const tier = tierFor(space);
  const days = useTrialDays()(tier ?? 'pro');
  return tt && tier && days ? <p><AppLink href={href}>{tt('tryPlan', { plan: t(`pricing.name_${tier}`), days })}</AppLink> <span className="ds-meta">{tt('noCard')}</span></p> : null;
}

/** Said where a trial has just started. */
export function TrialStarted({ space, said }: { space: BillingSpace; /** What was changed about advertising by e-mail in the form. */ said?: boolean }) {
  const t = useT();
  const tt = useTrialT(true);
  const { date } = useDateFormat();
  const tier = tierFor(space);
  const consent = useMe().data?.marketing_consent;
  if (!tt || !tier || !isTrying(space)) return null;
  return <Note level="ok" word={tt('badge')} role="status">
    <p>{tt('started', { plan: t(`pricing.name_${tier}`), date: date(space.trial?.ends_at) })}</p>
    {consent && consent.consented === said && <p>{t(said ? 'accountUI.marketingAgreed' : 'accountUI.marketingWithdrawn', { date: date(consent.at), operator: OPERATOR.name })}</p>}
  </Note>;
}

/** The pages of the guide that fit what this person answered, while they try a plan. */
export function WhereToBegin({ answers }: { answers: TrialAnswers }) {
  const tt = useTrialT(true);
  useUntold();
  return tt ? <section className="bill-row">
    <h3>{tt('begin')}</h3>
    <div>
      <p className="ds-meta">{tt('beginWhy')}</p>
      <ul className="ds-rows">{firstPages(answers).map((page) => <li key={page}><div>
        <AppLink href={`${guidePath(page)}?${UNTOLD}`} rel="noreferrer">{tt(`pages.${page}.name`)}</AppLink>
        <p className="ds-meta">{tt(`pages.${page}.line`)}</p>
      </div></li>)}</ul>
    </div>
  </section> : null;
}

/** What a purchase does to a running trial. */
export function TrialEnds({ space }: { space: BillingSpace }) {
  const tt = useTrialT(true);
  const count = daysLeft(space.trial?.ends_at);
  return tt ? <p className="ds-small ds-read">{count ? tt('buyingDays', { count }) : tt('buying')}</p> : null;
}

/** Said to whoever came to try a plan and manages nothing it can be tried on. */
export function NothingToTry({ spaces, tier }: { spaces: readonly BillingSpace[]; tier: PaidTier }) {
  const t = useT();
  const tt = useTrialT(true);
  if (!tt) return null;
  const plan = t(`pricing.name_${tier}`);
  const mine = spaces.filter((space) => tierFor({ ...space, covered_by: undefined }) === tier);
  const used = mine.filter((space) => space.trial?.state === 'account_used');
  const personal = (list: readonly BillingSpace[]) => list.every((space) => space.kind === 'user');
  const alone = !used.length && tier === 'pro' && personal(mine);
  const text = used.length ? personal(used) ? 'usedAlone' : 'used' : alone ? 'none_pro' : tier === 'basic' && !mine.length ? 'none_basic' : 'none';
  return <Note level="info" word={plan}><p>{tt(text, { plan })}{alone && <> <AppLink href={accountCreationPath('organizations')}>{t('billing.createOrganization')}</AppLink></>}</p></Note>;
}
