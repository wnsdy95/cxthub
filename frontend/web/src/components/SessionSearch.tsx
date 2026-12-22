import { navigate, type AnchoredSelection } from '../route';
import { useT } from '../i18n';

/** The search of a repository's sessions, on the app bar. The query is in the address; an empty one leaves the search. */
export function SessionSearch({ selection, href }: { selection?: AnchoredSelection; href: (selection?: AnchoredSelection) => string }) {
  const t = useT();
  const query = selection?.kind === 'search' ? selection.query : '';
  return (
    <form role="search" onSubmit={(event) => {
      event.preventDefault();
      const asked = String(new FormData(event.currentTarget).get('q') ?? '').trim();
      navigate(href(asked ? { kind: 'search', query: asked } : undefined));
    }}>
      <input key={query} type="search" name="q" defaultValue={query} maxLength={256} placeholder={t('anchored.searchPlaceholder')} aria-label={t('anchored.search')} />
    </form>
  );
}
