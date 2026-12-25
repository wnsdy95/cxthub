// Leaving an organization by oneself, on its page or by the link of an e-mail, and coming back to one whose GitHub
// team would add the person again.
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import { useT } from '../i18n';
import { useMe } from '../hooks';
import { trackedOutcome } from '../telemetry/events';
import { accountPath, navigate, replacePath } from '../route';
import type { Organization } from '../types';
import { AvatarSpace } from './Avatar';
import { Note } from './Form';
import { useAsk } from './Sheet';
import { ErrorText, useDateFormat } from './SpaceParts';

type Leaving = Pick<Organization, 'id' | 'name'> & { effective_role?: string };
const LEFT = ['organizations', 'left'];

const useLeft = () => useQuery({ queryKey: LEFT, queryFn: api.leftOrganizations });

function useRefresh() {
  const qc = useQueryClient();
  return () => Promise.all([['organizations'], ['publicNamespace'], ['repositories'], ['github-connections'], ['enterprises']].map((queryKey) => qc.invalidateQueries({ queryKey })));
}

/** Asks and leaves. Returns the function that asks, what to draw (the question, or why it was refused), whether it runs, and whether it can: undefined while that is read. */
export function useLeaveOrganization(): { leave: (organization: Leaving) => void; parts: ReactNode; busy: boolean; offered: boolean | undefined } {
  const t = useT();
  const refresh = useRefresh();
  const [ask, sheet] = useAsk();
  // A server from before leaving does not know what a person left either.
  const left = useLeft();
  const offered = left.isPending ? undefined : left.isSuccess;
  const run = useMutation({
    mutationFn: (organization: Leaving) => api.leaveOrganization(organization.id),
    ...trackedOutcome('member_changed', { scope: 'organization', action: 'removed' }),
    // The list says what came of it, and offers the way back.
    onSuccess: async () => { navigate(accountPath('organizations')); await refresh(); },
  });
  const refused = run.error instanceof ApiError && run.error.status === 409
    ? run.error.code === 'managed_by_group' ? t('organization.leaveManaged') : run.variables?.effective_role === 'owner' ? t('organization.leaveLastOwner') : null : null;
  return {
    busy: run.isPending, offered,
    leave: (organization) => { run.reset(); ask({ text: t('organization.leaveConfirm', { organization: organization.name }), action: t('organization.leave'), keep: t('organization.leaveKeep'), run: () => run.mutate(organization) }); },
    parts: <>{refused ? <Note level="warn" word={t('common.noteWord')} role="alert"><p>{refused}</p></Note> : <ErrorText error={run.error} />}{sheet}</>,
  };
}

/** The room of the button while it is read whether this server knows leaving. */
function LeaveShape({ small }: { small?: boolean }) {
  const t = useT();
  return <span className={`ds-sk ds-sk-box ds-btn${small ? ' ds-btn-s' : ''}`} aria-hidden="true">{t('organization.leave')}</span>;
}

/** For a member: under the role on the organization's page. */
export function LeaveOrganization({ organization }: { organization: Leaving }) {
  const t = useT();
  const { leave, parts, busy, offered } = useLeaveOrganization();
  if (offered === false) return null;
  if (!offered) return <p><LeaveShape small /></p>;
  return <><p><button type="button" className="ds-btn ds-btn-s" disabled={busy} onClick={() => leave(organization)}>{t('organization.leave')}</button></p>{parts}</>;
}

/** For an owner: a row of the danger zone, as the organization is theirs to run. */
export function LeaveOrganizationRow({ organization }: { organization: Leaving }) {
  const t = useT();
  const { leave, parts, busy, offered } = useLeaveOrganization();
  if (offered === false) return null;
  return <li>
    <div><p className="ds-name">{t('organization.leave')}</p><div className="ds-meta ds-read">{t('organization.leaveRow')}</div>{parts}</div>
    <div className="ds-acts">{offered ? <button type="button" className="ds-btn" aria-haspopup="dialog" disabled={busy} onClick={() => leave(organization)}>{t('organization.leave')}</button> : <LeaveShape />}</div>
  </li>;
}

/**
 * The e-mail to a person whom a GitHub team added leads to the list with `?leave=<id>`: the question opens there, once.
 * Returns what to draw where there is nothing to leave: the person left before, or is signed in with another account.
 */
export function useLeaveFromAddress(organizations: Leaving[] | undefined, leave: (organization: Leaving) => void): ReactNode {
  const t = useT();
  const me = useMe().data;
  const left = useLeft();
  const asked = useRef(false);
  const [missing, setMissing] = useState<string | null>(null);
  useEffect(() => {
    const id = new URLSearchParams(location.search).get('leave');
    if (!organizations || !id || asked.current) return;
    asked.current = true;
    replacePath(location.pathname);
    const organization = organizations.find((each) => each.id === id);
    if (organization) leave(organization); else setMissing(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [organizations]);
  // Back in it, by the button of the list below: nothing is missing any more.
  if (!missing || !me || left.isPending || organizations?.some((each) => each.id === missing)) return null;
  const before = left.data?.find((each) => each.id === missing);
  return <Note level="info" word={t('common.noteWord')} role="status"><p>{before ? t('organization.leaveAlready', { organization: before.name }) : t('organization.leaveNotMember', { username: me.username })}</p></Note>;
}

/** The organizations the person left and that a GitHub team would add them to again. */
export function LeftOrganizations() {
  const t = useT();
  const { date } = useDateFormat();
  const refresh = useRefresh();
  const left = useLeft();
  const back = useMutation({ mutationFn: (id: string) => api.returnToOrganization(id), onSuccess: refresh });
  if (!left.data?.length) return <ErrorText error={back.error} />;
  return <section className="ds-sec ds-sec-2" aria-labelledby="left-organizations"><header><h2 id="left-organizations">{t('organization.leftTitle')}</h2><p className="ds-meta">{t('organization.leftNote')}</p></header>
    <div className="ds-stack ds-wide"><ul className="ds-rows">{left.data.map((organization) => <li key={organization.id}>
      <div className="ds-row"><AvatarSpace size="m" name={organization.name} logo={organization.logo} /><div className="ds-row-text"><p className="ds-name ds-any">{organization.name}</p>
        <p className="ds-meta">{t('organization.leftAt')} <time dateTime={organization.left_at}>{date(organization.left_at)}</time></p></div></div>
      <div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" disabled={back.isPending} aria-busy={(back.isPending && back.variables === organization.id) || undefined} onClick={() => back.mutate(organization.id)}>{t('organization.comeBack')}<span className="ds-vh"> {organization.name}</span></button></div>
    </li>)}</ul><ErrorText error={back.error} /></div></section>;
}
