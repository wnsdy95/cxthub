import { useT } from '../i18n';
import { repositoryPath } from '../route';
import type { Repository } from '../types';
import { AppLink } from './AppLink';

type CardRepository = Pick<Repository, 'id' | 'owner_username' | 'name' | 'slug' | 'visibility'>;

/** Repositories as cards: the name, who sees it, and its address. One the reader may not open is named, not linked. */
export function RepositoryCards<R extends CardRepository>({ repositories, canOpen }: { repositories: readonly R[]; canOpen?: (repository: R) => boolean }) {
  const t = useT();
  return (
    <ul className="ds-cards">
      {repositories.map((repository) => {
        const open = !canOpen || canOpen(repository);
        return (
          <li key={repository.id} className="ds-card">
            <p className="ds-row ds-row-end">{open ? <AppLink className="ds-name" href={repositoryPath(repository)}>{repository.name}</AppLink> : <span className="ds-name">{repository.name}</span>}<span className="ds-b">{t(repository.visibility === 'public' ? 'common.public' : 'common.private')}</span></p>
            <p className="ds-mono ds-soft ds-any">{repository.owner_username}/{repository.slug}</p>
            {!open && <p className="ds-meta">{t('organization.explicitRepositoryRole')}</p>}
          </li>
        );
      })}
    </ul>
  );
}
