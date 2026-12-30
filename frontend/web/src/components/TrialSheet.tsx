// The form that starts a trial: what the trial is, five questions about who tries it, and whether CXTHub may send advertising.
import { useId, useState, type FormEvent, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import { errorText } from '../accountText';
import type { BillingOverview, BillingSpace, TrialTier } from '../billing';
import { meQuery } from '../hooks';
import { Rich, useT } from '../i18n';
import type { TrialT } from '../i18n/trial';
import { leave } from '../leaving';
import { LEGAL_PATHS, OPERATOR } from '../legal';
import { errorCategory, track } from '../telemetry/events';
import { useUntold } from '../telemetry/untold';
import { nameOf, trialEnd } from '../trial';
import { ANSWER_LENGTH, COMPANY_SIZES, JOB_LEVELS, PURPOSES, ROLES, answersOf, openingForm, toggled, unanswered, type TrialAnswers, type TrialForm } from '../trialAnswers';
import { Failure } from './Failure';
import { Check, Field, Note, Select, useFocusRefused, useLeaveGuard } from './Form';
import { Sheet } from './Sheet';
import { useDateFormat } from './SpaceParts';

/** What a refusal to start says, where trying again changes nothing: the plans have to be read again. */
export function trialRefusal(error: unknown, kind?: BillingSpace['kind']): 'refused_used' | 'refused_running' | 'refused_covered' | 'refused_covered_repository' | 'refused_closed' | undefined {
  switch (error instanceof ApiError ? error.code : '') {
    case 'trial_used': return 'refused_used';
    case 'subscription_exists': return 'refused_running';
    case 'conflict': return kind === 'repository' ? 'refused_covered_repository' : 'refused_covered';
    case 'billing_unavailable': case 'billing_plan_unverified': return 'refused_closed';
    default: return undefined;
  }
}

export function TrialSheet({ tt, spaces, tier, days, last, paysBelow, basicBelow, onStarted, onReload, onClose }: {
  tt: TrialT;
  /** What the plan can be tried on, the same as long as the form is open. With several, the first is chosen until the reader chooses another. */
  spaces: BillingSpace[];
  tier: TrialTier;
  days: number;
  /** What this account answered when it last started a trial. */
  last?: TrialAnswers;
  /** Whether plans under a space are paid for, which a trial above does not end. */
  paysBelow: (space: BillingSpace) => boolean;
  /** Whether a repository of the space has a Basic that is no trial: beside it the space shares no limit, and each private repository has its own. */
  basicBelow: (space: BillingSpace) => boolean;
  /** `said`: the answer about advertising by e-mail, if it was changed. */
  onStarted: (overview: BillingOverview, space: BillingSpace, said?: boolean) => void;
  /** Closes the form, reads the plans again and shows the one of this space. */
  onReload: (space: BillingSpace) => void;
  onClose: () => void;
}) {
  const t = useT();
  const { date } = useDateFormat();
  const qc = useQueryClient();
  // Read again as the form opens: the consent below may have been given or taken back in another window since.
  const me = useQuery({ ...meQuery, refetchOnMount: 'always' }).data;
  const [chosen, setChosen] = useState(0);
  const space = spaces[chosen]!;
  const [opened] = useState(() => openingForm(last, me?.name ?? ''));
  const [form, setForm] = useState(opened);
  // What the account says of advertising by e-mail, which the box shows until it is pressed. A box left as it was says nothing new, and nothing is sent.
  const agreed = me?.marketing_consent?.consented ?? false;
  const [ticked, setTicked] = useState<boolean>();
  const marketing = ticked ?? agreed;
  const said = marketing === agreed ? undefined : marketing;
  const change = (part: Partial<TrialForm>) => setForm((now) => ({ ...now, ...part }));
  const [refusals, setRefusals] = useState(0);
  const missing = refusals ? unanswered(form) : [];
  const box = useFocusRefused(refusals);
  const uses = useId();
  // `said` goes with the request: what is told once it is answered is what was sent.
  const start = useMutation({
    // Without a connection it fails, and says so. Otherwise it would wait, and start the trial after the form was given up.
    networkMode: 'always',
    mutationFn: (said: boolean | undefined) => api.billingTrial(space.subject, tier, answersOf(form), said),
    onSuccess: (overview, said) => {
      track('trial_started', { plan: tier, subject_type: space.subject.kind === 'repository' ? 'repository' : 'space' });
      onStarted(overview, space, said);
    },
    onError: (error) => track('trial_failed', { plan: tier, error_category: errorCategory(error) }),
    // The account settings show the way to take the consent back only once the account holds one. A request that was cut off may have stored it.
    onSettled: () => { void qc.invalidateQueries({ queryKey: ['me'] }); },
  });
  useUntold();
  const guard = useLeaveGuard(start.isPending || said !== undefined || JSON.stringify(form) !== JSON.stringify(opened), start.isPending ? tt('closeSent') : undefined);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (start.isPending) return;
    if (unanswered(form).length) { setRefusals((count) => count + 1); return; }
    // The fields are closed while it is sent, and one of them may have the focus.
    (event.nativeEvent as SubmitEvent).submitter?.focus();
    start.mutate(said);
  };
  const choice = (question: 'job_level' | 'role' | 'company_size', label: string, codes: readonly string[], word: (code: string) => string, hint?: string): ReactNode => (
    <Field label={label} hint={hint} error={missing.includes(question) && tt('chooseOne')}>{(control) => (
      <Select {...control} required disabled={start.isPending} value={form[question]} onChange={(event) => change({ [question]: event.target.value })}>
        <option value="">{tt('choose')}</option>
        {codes.map((code) => <option key={code} value={code}>{word(code)}</option>)}
      </Select>
    )}</Field>
  );
  const where = (each: BillingSpace) => `${t(`billing.kind_${each.kind}`)} \u00b7 ${each.slug}`;
  const refusal = trialRefusal(start.error, space.kind);
  const none = missing.includes('purposes');
  return <Sheet title={tt('tryPlan', { plan: t(`pricing.name_${tier}`), days })} onClose={() => leave(onClose)}>
    <form ref={box} className="ds-form" noValidate onSubmit={submit}>
      {spaces.length > 1
        ? <Field label={tt('for')}>{(control) => <Select {...control} value={chosen} disabled={start.isPending} onChange={(event) => { setChosen(Number(event.target.value)); start.reset(); }}>{spaces.map((each, at) => <option key={each.subject.id} value={at}>{where(each)}</option>)}</Select>}</Field>
        : <p>{t(`billing.kind_${space.kind}`)}{' \u00b7 '}<code className="ds-any">{space.slug}</code></p>}
      <ul className="ds-bullets ds-small ds-read">
        <li>{tt('noCharge')}</li>
        <li>{tt('ends', { date: date(trialEnd(days)), name: nameOf(space) })}</li>
        <li>{tt('kept')}</li>
        <li>{tt(tier === 'pro' && basicBelow(space) ? 'holds_pro_each' : `holds_${tier}`)}</li>
        {paysBelow(space) && <li>{tt('below')}</li>}
      </ul>
      <p className="ds-meta ds-read">{tt('later')}</p>
      <h3>{tt('questions')}</h3>
      <Field label={tt('name')} hint={tt('nameHint')} error={missing.includes('name') && tt('nameMissing')}>{(control) => (
        <input {...control} className="ds-input" required disabled={start.isPending} autoComplete="name" maxLength={ANSWER_LENGTH} value={form.name} onChange={(event) => change({ name: event.target.value })} />
      )}</Field>
      {choice('job_level', tt('jobLevel'), JOB_LEVELS, (code) => tt(`jobLevels.${code as (typeof JOB_LEVELS)[number]}`))}
      {choice('role', tt('role'), ROLES, (code) => tt(`roles.${code as (typeof ROLES)[number]}`))}
      {choice('company_size', tt('companySize'), COMPANY_SIZES, (code) => tt(`companySizes.${code as (typeof COMPANY_SIZES)[number]}`), tt('companySizeHint'))}
      <fieldset className="ds-field" disabled={start.isPending} aria-describedby={`${uses}-hint${none ? ` ${uses}-error` : ''}`}>
        <legend className="ds-lab">{tt('purposes')}</legend>
        <p className="ds-hint" id={`${uses}-hint`}>{tt('purposesHint')}</p>
        <div className="bill-uses">
          {PURPOSES.map((code) => (
            <Check key={code} label={tt(`uses.${code}`)} aria-invalid={none || undefined}
              checked={form.purposes.includes(code)} onChange={() => change({ purposes: toggled(form.purposes, code) })} />
          ))}
        </div>
        {none && <p className="ds-err" id={`${uses}-error`}>{tt('chooseSome')}</p>}
      </fieldset>
      {form.purposes.includes('other') && <Field label={tt('other')} hint={tt('otherHint')} error={missing.includes('purpose_other') && tt('otherMissing')}>{(control) => (
        <input {...control} className="ds-input" required disabled={start.isPending} autoComplete="off" maxLength={ANSWER_LENGTH} value={form.purpose_other} onChange={(event) => change({ purpose_other: event.target.value })} />
      )}</Field>}
      <p className="ds-small ds-read">{tt('notice')} <a href={LEGAL_PATHS.privacy} target="_blank" rel="noopener noreferrer">{t('pricing.legalPrivacy')}</a></p>
      <div className="ds-field">
        <Check label={tt('marketing')} aria-describedby={`${uses}-advertising`} checked={marketing} disabled={start.isPending} onChange={(event) => setTicked(event.target.checked)} />
        <p className="ds-small" id={`${uses}-advertising`}><Rich>{tt('marketingHow', { operator: OPERATOR.name })}</Rich></p>
      </div>
      {refusal ? <Note level="bad" word={t('common.errorWord')} role="alert"><p>{tt(refusal)}</p><button type="button" className="ds-btn ds-btn-s" onClick={() => onReload(space)}>{tt('readAgain')}</button></Note>
        : start.error && <Failure message={`${errorText(t, start.error)} ${tt('typedStays')}`} error={start.error} />}
      <div className="ds-row">
        <button type="submit" className="ds-btn ds-btn-1 ds-btn-l" aria-busy={start.isPending || undefined}>{tt(start.isPending ? 'starting' : 'start')}</button>
        <button type="button" className="ds-btn ds-btn-l" onClick={() => leave(onClose)}>{t('common.cancel')}</button>
      </div>
    </form>
    {guard}
  </Sheet>;
}
