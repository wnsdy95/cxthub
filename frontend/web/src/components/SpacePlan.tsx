// The plan of an organization or an enterprise in its own settings, for those who manage it. A plan is bought, changed and
// cancelled in one place, the billing page: here it is named, with the way there.
import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { billingAnchor, coveredFor, sameSubject, tierFor, type BillingSpace, type BillingSubject } from '../billing';
import { useT } from '../i18n';
import { accountPath } from '../route';
import { AppLink } from './AppLink';
import { PlanReason, PlanStatus } from './BillingParts';
import { TryPlanLink } from './BillingTrial';
import { Section } from './Form';

/** Undefined where the reader does not manage the plan, and on a server without billing. */
export function useSpacePlan(subject: BillingSubject, shown: boolean): BillingSpace | undefined {
  const overview = useQuery({ queryKey: ['billing'], queryFn: ({ signal }) => api.billing(signal), enabled: shown, retry: false });
  return overview.data?.spaces.find((space) => sameSubject(space.subject, subject));
}

export function SpacePlan({ space }: { space: BillingSpace }) {
  const t = useT();
  const above = coveredFor(space);
  const tier = above && above !== 'operator' ? above : space.entitlement.tier;
  return <Section anchor="plan" title={t('billing.planTitle')} lead={t('billing.planLead')}>
    <div className="ds-stack">
      <p><b>{t(`pricing.name_${tier}`)}</b></p>
      <PlanStatus space={space} />
      <PlanReason space={space} />
      {space.trial?.state === 'offered' && <TryPlanLink space={space} href={`${accountPath('billing')}?tier=${tierFor(space)}&trial=1#${billingAnchor(space)}`} />}
      <p><AppLink href={`${accountPath('billing')}#${billingAnchor(space)}`}>{t('billing.planOpen')}</AppLink></p>
    </div>
  </Section>;
}
