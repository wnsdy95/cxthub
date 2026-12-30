// The questions asked before a trial starts: what can be answered, and what is still missing. The server has the same lists
// and refuses anything else; the words are in i18n/locales/*.trial.ts, by the same codes.
import type { GuideSlug } from './guidePages';

export const JOB_LEVELS = ['member', 'senior', 'lead', 'manager', 'director', 'executive', 'founder', 'independent'] as const;
export const ROLES = ['engineering', 'platform', 'data_ai', 'security', 'it', 'product', 'design', 'business', 'education', 'other'] as const;
export const COMPANY_SIZES = ['s1', 's2_10', 's11_50', 's51_200', 's201_1000', 's1001'] as const;
export const PURPOSES = ['software', 'design_system', 'documents', 'memory', 'review', 'onboarding', 'audit', 'research', 'exploring', 'other'] as const;
/** The longest name, and the longest text beside "Other". */
export const ANSWER_LENGTH = 100;

export interface TrialAnswers {
  name: string;
  job_level: string;
  role: string;
  company_size: string;
  purposes: string[];
  /** With the purpose "other", and only with it. */
  purpose_other?: string;
}

/** A question left without an answer is an empty text, or no purpose. */
export type TrialForm = Required<TrialAnswers>;

const known = (list: readonly string[], code = ''): string => (list.includes(code) ? code : '');

/**
 * What the form opens with: the answers of the last trial, else the account's name alone. An account without a name has its
 * e-mail address as one, which nobody would write here. An answer that is no longer on its list is asked again.
 */
export function openingForm(last: TrialAnswers | undefined, accountName: string): TrialForm {
  return {
    name: last?.name ?? (accountName.includes('@') ? '' : accountName.trim().slice(0, ANSWER_LENGTH)),
    job_level: known(JOB_LEVELS, last?.job_level),
    role: known(ROLES, last?.role),
    company_size: known(COMPANY_SIZES, last?.company_size),
    purposes: (last?.purposes ?? []).filter((code) => known(PURPOSES, code)),
    purpose_other: last?.purpose_other ?? '',
  };
}

/** The purposes after one was ticked or cleared. */
export const toggled = (purposes: readonly string[], code: string): string[] => (purposes.includes(code) ? purposes.filter((each) => each !== code) : [...purposes, code]);

/** The questions without an answer, in the order they are asked. What "Other" is for is one of them once it is ticked. */
export function unanswered(form: TrialForm): (keyof TrialForm)[] {
  return (['name', 'job_level', 'role', 'company_size', 'purposes', 'purpose_other'] as const)
    .filter((question) => (question === 'purposes' ? !form.purposes.length : !form[question].trim() && (question !== 'purpose_other' || form.purposes.includes('other'))));
}

/** What is sent. The text beside "Other" goes only with it: it may have been cleared after something was written. */
export function answersOf(form: TrialForm): TrialAnswers {
  const { purpose_other, ...answers } = form;
  return { ...answers, name: form.name.trim(), ...(form.purposes.includes('other') && { purpose_other: purpose_other.trim() }) };
}

// The page of the guide that shows how to do what was answered.
const BY_PURPOSE = {
  software: 'a-day-in-a-team', design_system: 'agents-in-the-team', documents: 'read-the-history', memory: 'agents-in-the-team', review: 'hand-over-and-review',
  onboarding: 'three-people-one-week', audit: 'what-cxthub-keeps', research: 'agents-in-the-team', exploring: 'what-cxthub-keeps', other: 'a-day-in-a-team',
} as const satisfies Record<(typeof PURPOSES)[number], GuideSlug>;
const BY_ROLE = { security: 'secrets', it: 'setup', product: 'read-the-history', design: 'read-the-history', business: 'read-the-history' } as const satisfies Partial<Record<(typeof ROLES)[number], GuideSlug>>;
// Those who lead people or run the company.
const LEADS: readonly string[] = ['lead', 'manager', 'director', 'executive', 'founder'] satisfies (typeof JOB_LEVELS)[number][];
type FirstPage = (typeof BY_PURPOSE)[keyof typeof BY_PURPOSE] | (typeof BY_ROLE)[keyof typeof BY_ROLE] | 'invite-your-team';

/**
 * Where to begin in the guide, two or three pages. How to share with a team comes first for whoever leads one; then the first
 * purpose, the role, the other purposes, and the size of the team. So each question has a say in it.
 */
export function firstPages({ purposes: [purpose = '', ...others], job_level, role, company_size }: Pick<TrialAnswers, 'purposes' | 'job_level' | 'role' | 'company_size'>): FirstPage[] {
  const by: Partial<Record<string, FirstPage>> = BY_PURPOSE, own: Partial<Record<string, FirstPage>> = BY_ROLE;
  const pages = [LEADS.includes(job_level) ? 'invite-your-team' as const : undefined, by[purpose], own[role], ...others.map((code) => by[code]), company_size === 's1' ? 'setup' as const : 'invite-your-team' as const];
  return [...new Set(pages.filter((page) => page !== undefined))].slice(0, 3);
}
