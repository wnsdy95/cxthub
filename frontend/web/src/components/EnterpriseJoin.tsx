import { useMutation, useQuery } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import { useT } from '../i18n';
import { accountPath, enterprisePath, type VerificationRefusal } from '../route';
import { AppLink } from './AppLink';
import { EntryCard } from './EntryCard';
import { Failure } from './Failure';
import { ErrorText } from './SpaceParts';
import { LoadingNote } from './Skeleton';

/**
 * The page a person the enterprise's identity provider provisioned opens: they verify
 * with the provider (OIDC or SAML), and only a verified subject the provider
 * provisioned links their account and makes it a member. E-mail never links.
 */
export function EnterpriseJoinPage({ slug }: { slug: string }) {
 const t = useT();
 const query = useQuery({ queryKey: ['enterpriseJoin', slug], queryFn: () => api.enterpriseJoin(slug), retry: false });
 const verify = useMutation({
  mutationFn: (protocol: 'oidc' | 'saml') => protocol === 'oidc' ? api.oidcAuthorize(query.data!.enterprise_id) : api.samlAuthorize(query.data!.enterprise_id),
  onSuccess: ({ url }) => window.location.assign(url),
 });
 const join = query.data;
 return <EntryCard title={join ? t('enterpriseJoin.title', { name: join.name }) : t('enterpriseJoin.titleGeneric')}>
  {query.isLoading && <LoadingNote />}
  {query.error && (query.error instanceof ApiError && query.error.status === 404 ? <Failure message={t('enterpriseJoin.missing')} error={query.error} /> : <ErrorText error={query.error} />)}
  {join && <>
   <p>{t('enterpriseJoin.note')}</p>
   {join.member && <p className="ds-small">{t('enterpriseJoin.member')} <AppLink href={enterprisePath(join.slug)}>{t('enterpriseJoin.open')}</AppLink></p>}
   {!join.oidc && !join.saml && <p className="ds-soft">{t('enterpriseJoin.noConnection')}</p>}
   {join.oidc && <button type="button" className="ds-btn ds-btn-1 ds-btn-l" disabled={verify.isPending} onClick={() => verify.mutate('oidc')}>{t('enterpriseJoin.oidc')}</button>}
   {join.saml && <button type="button" className={`ds-btn ds-btn-l${join.oidc ? '' : ' ds-btn-1'}`} disabled={verify.isPending} onClick={() => verify.mutate('saml')}>{t('enterpriseJoin.saml')}</button>}
   <ErrorText error={verify.error} />
  </>}
 </EntryCard>;
}

/**
 * Where a refused verification ends, whichever page it began on. The address names a reason and the enterprise's ID; the
 * way back needs its name in addresses, which only the list of the person's own enterprises has. Somebody who is not a
 * member yet started from a link of their company, so they get the list and the words.
 */
export function VerificationRefusedPage({ reason, enterprise }: { reason: VerificationRefusal; enterprise?: string }) {
 const t = useT();
 const query = useQuery({ queryKey: ['enterprises'], queryFn: api.listEnterprises, retry: false });
 const from = query.data?.find((each) => each.id === enterprise);
 return <EntryCard title={t('verificationRefused.title')}>
  <p>{t(`verificationRefused.${reason}`)}</p>
  {query.isPending ? <LoadingNote /> : from
   ? <AppLink className="ds-btn ds-btn-1 ds-btn-l" href={`${enterprisePath(from.slug)}?tab=identity`}>{t('verificationRefused.back', { name: from.name })}</AppLink>
   : <>
    <p className="ds-small">{t('verificationRefused.link')}</p>
    <AppLink className="ds-btn ds-btn-l" href={accountPath('enterprises')}>{t('verificationRefused.enterprises')}</AppLink>
   </>}
 </EntryCard>;
}
