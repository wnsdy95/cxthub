import { useMutation, useQuery } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import { useT } from '../i18n';
import { enterprisePath } from '../route';
import { AppLink } from './AppLink';
import { LoadingNote } from './SpaceParts';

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
 return <main className="invitation-page enterprise-join-page">
  <h1>{join ? t('enterpriseJoin.title', { name: join.name }) : t('enterpriseJoin.titleGeneric')}</h1>
  {query.isLoading && <LoadingNote />}
  {query.error && <p className="err" role="alert">{query.error instanceof ApiError && query.error.status === 404 ? t('enterpriseJoin.missing') : query.error.message}</p>}
  {join && <>
   <p>{t('enterpriseJoin.note')}</p>
   {join.member && <p className="hint">{t('enterpriseJoin.member')} <AppLink href={enterprisePath(join.slug)}>{t('enterpriseJoin.open')}</AppLink></p>}
   {!join.oidc && !join.saml && <p className="hint">{t('enterpriseJoin.noConnection')}</p>}
   <p>
    {join.oidc && <button type="button" disabled={verify.isPending} onClick={() => verify.mutate('oidc')}>{t('enterpriseJoin.oidc')}</button>}{' '}
    {join.saml && <button type="button" disabled={verify.isPending} onClick={() => verify.mutate('saml')}>{t('enterpriseJoin.saml')}</button>}
   </p>
   {verify.error && <p className="err" role="alert">{verify.error.message}</p>}
  </>}
 </main>;
}
