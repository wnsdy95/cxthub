import type { Repo, Repository } from '../types';
import { atLeast, canWriteAsset, type Role } from '../roles';
import { useT } from '../i18n';
import { useMembers } from '../hooks';
import { About, TeamSettings } from './About';
import { SecretsPanel } from './SecretsPanel';

/** What the repository is about and, for whoever may pull, the team's settings and secrets: a view of the side menu. */
export function RepositoryDetails({ repo, repositoryMetadata, role }: {
  repo: Repo;
  repositoryMetadata: Pick<Repository, 'visibility'> & Partial<Pick<Repository, 'id' | 'settings_policy' | 'secrets_policy'>>;
  role: Role | null;
}) {
  const t = useT();
  // Who uploaded the team defaults and secrets is named as the member list names them; only a member reads that list.
  const members = useMembers(atLeast(role, 'puller') ? repositoryMetadata.id ?? null : null).data ?? [];
  const nameOf = (account: string) => {
    const member = members.find((entry) => entry.user_id === account);
    return member?.user?.nickname || member?.user?.name || t('anchored.aMember');
  };
  return <section id="repository-details" className="app-details" aria-labelledby="repository-details-title">
    <h2 id="repository-details-title" className="ds-h1">{t('repositorySidebar.title')}</h2>
    <About repo={repo} canEdit={canWriteAsset(role, undefined)} />
    {atLeast(role, 'puller') && <>
      <TeamSettings repoId={repo.id} canWrite={canWriteAsset(role, repositoryMetadata.settings_policy)} showLockedControl={repositoryMetadata.visibility === 'public'} nameOf={nameOf} />
      <SecretsPanel key={repo.id} repoId={repo.id} canWrite={canWriteAsset(role, repositoryMetadata.secrets_policy)} showLockedControl={repositoryMetadata.visibility === 'public'} nameOf={nameOf} />
    </>}
  </section>;
}
