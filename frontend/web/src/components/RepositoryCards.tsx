import { useT } from '../i18n';
import { repositoryPath } from '../route';
import type { Repository } from '../types';
import type { ReactNode } from 'react';
import { AppLink } from './AppLink';
import { Line } from './Skeleton';

type CardRepository = Pick<Repository, 'id' | 'owner_username' | 'name' | 'slug' | 'visibility'>;

function Card({ name, badge, address, children }: { name: ReactNode; badge: ReactNode; address: ReactNode; children?: ReactNode }) {
  return <li className="ds-card">
    <p className="ds-row ds-row-end">{name}<span className="ds-b">{badge}</span></p>
    <p className="ds-mono ds-soft ds-any">{address}</p>
    {children}
  </li>;
}

/** One row of cards while it is not known which repositories there are. */
export function CardsShape() {
  const t = useT();
  return <ul className="ds-cards">{['ledger-core', 'website', 'mobile-app'].map((name) => <Card key={name} name={<span className="ds-name"><Line>{name}</Line></span>} badge={t('common.private')} address={<Line>{`acme-labs/${name}`}</Line>} />)}</ul>;
}

/** Repositories as cards: the name, who sees it, and its address. One the reader may not open is named, not linked. */
export function RepositoryCards<R extends CardRepository>({ repositories, canOpen }: { repositories: readonly R[]; canOpen?: (repository: R) => boolean }) {
  const t = useT();
  return (
    <ul className="ds-cards">
      {repositories.map((repository) => {
        const open = !canOpen || canOpen(repository);
        return (
          <Card key={repository.id} name={open ? <AppLink className="ds-name" href={repositoryPath(repository)}>{repository.name}</AppLink> : <span className="ds-name">{repository.name}</span>}
            badge={t(repository.visibility === 'public' ? 'common.public' : 'common.private')} address={<>{repository.owner_username}/{repository.slug}</>}>
            {!open && <p className="ds-meta">{t('organization.explicitRepositoryRole')}</p>}
          </Card>
        );
      })}
    </ul>
  );
}
