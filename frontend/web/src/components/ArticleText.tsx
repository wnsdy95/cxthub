// The text of an article: the page draws it (Article.tsx), and so does the build, into the file of its address
// (ArticleStatic.tsx), so that a reader and a search engine have the text before the app is there.
import type { ReactNode } from 'react';
import type { ArticleBlock, ArticleText as Text } from '../articleText';
import { ARTICLES, articlePath } from '../articles';
import { useT } from '../i18n';
import type { MarkdownInline } from '../markdownPresentation';
import { SITE_ORIGIN } from '../pageMeta';
import { AppLink } from './AppLink';
import { CopyCommand } from './CopyCommand';
import { OutMark } from './OutMark';
import { TerminalText } from './TerminalText';
import { WideTable } from './WideTable';

function inline(parts: readonly MarkdownInline[]): ReactNode[] {
  return parts.map((part, at) => {
    switch (part.type) {
      case 'text': return part.text;
      case 'strong': return <strong key={at}>{inline(part.children)}</strong>;
      case 'em': return <em key={at}>{inline(part.children)}</em>;
      case 'code': return <code key={at}>{part.text}</code>;
      case 'link': return part.href.startsWith(`${SITE_ORIGIN}/`)
        ? <AppLink key={at} href={part.href.slice(SITE_ORIGIN.length)}>{inline(part.children)}</AppLink>
        : <a key={at} href={part.href}>{inline(part.children)} <OutMark /></a>;
    }
  });
}

/** What the reader types or puts into a file as it is has a button that copies it. */
const TYPED: readonly (string | undefined)[] = ['bash', 'markdown', 'json'];

function Block({ block, name }: { block: ArticleBlock; name: string }): ReactNode {
  switch (block.type) {
    case 'paragraph': return <p>{inline(block.children)}</p>;
    case 'pre': return TYPED.includes(block.language) ? <CopyCommand lines text={block.text} /> : <div className="doc-screen"><TerminalText text={block.text} /></div>;
    case 'list': {
      const Tag = block.ordered ? 'ol' : 'ul';
      return <Tag>{block.items.map((item, at) => <li key={at}>{inline(item.children)}</li>)}</Tag>;
    }
    case 'table': {
      const wide = block.head.length > 3;
      return <WideTable name={name} ahead={wide}>
        <table className={wide ? 'ds-tbl is-wide' : 'ds-tbl'}>
          <thead><tr>{block.head.map((cell, at) => (cell.length ? <th key={at} scope="col">{inline(cell)}</th> : <td key={at} />))}</tr></thead>
          <tbody>{block.rows.map(([first, ...rest], row) => <tr key={row}>
            <th scope="row">{inline(first)}</th>
            {rest.map((cell, at) => <td key={at}>{inline(cell)}</td>)}
          </tr>)}</tbody>
        </table>
      </WideTable>;
    }
  }
}

/** The articles are in English; the words around them are in the reader's language. */
export function ArticleText({ slug, text }: { slug: string; text: Text }) {
  const t = useT();
  return (
    <main className="doc-body doc-article" aria-labelledby="article-title">
      <header className="doc" lang="en">
        <h1 id="article-title" className="doc-title">{text.title}</h1>
        <p className="doc-lead">{inline(text.lead)}</p>
        <p className="ds-meta">{inline(text.byline)}</p>
      </header>
      <nav className="doc-toc" aria-labelledby="doc-toc-title">
        <h2 id="doc-toc-title" className="ds-lbl">{t('article.contents')}</h2>
        <ol lang="en">{text.sections.map(({ id, title }) => <li key={id}><a href={`#${id}`}>{title}</a></li>)}</ol>
      </nav>
      <div className="doc">
        {text.sections.map(({ id, title, blocks }) => <section key={id} lang="en">
          <h2 id={id}>{title}</h2>
          {blocks.map((block, at) => <Block key={at} block={block} name={title} />)}
        </section>)}
        <nav aria-labelledby="more-articles">
          <h2 id="more-articles">{t('article.more')}</h2>
          <ul>
            {ARTICLES.filter((article) => article.slug !== slug).map((article) => <li key={article.slug}><AppLink href={articlePath(article.slug)} lang="en">{article.title}</AppLink></li>)}
            <li><AppLink href="/guide">{t('landing.guide')}</AppLink></li>
          </ul>
        </nav>
      </div>
    </main>
  );
}
