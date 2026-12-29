// The text of an article: the page draws it (Article.tsx), and so does the build, into the file of its address
// (StaticPages.tsx), so that a reader and a search engine have the text before the app is there.
import { useMemo, type ReactNode } from 'react';
import { FILES, type ArticleBlock, type ArticleText as Text } from '../articleText';
import { articlePath, type ArticleSlug } from '../articles';
import type { GuideList } from '../guide';
import type { MarkdownInline } from '../markdownPresentation';
import { SITE_ORIGIN } from '../pageMeta';
import { AppLink } from './AppLink';
import { CopyCommand } from './CopyCommand';
import { GuideFrame, type Heading } from './GuideFrame';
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
      case 'link': {
        if (!part.href.startsWith(`${SITE_ORIGIN}/`)) return <a key={at} href={part.href}>{inline(part.children)} <OutMark /></a>;
        const href = part.href.slice(SITE_ORIGIN.length);
        return href.startsWith(FILES) ? <a key={at} href={href} download>{inline(part.children)}</a> : <AppLink key={at} href={href}>{inline(part.children)}</AppLink>;
      }
    }
  });
}

/** What the reader types or puts into a file as it is has a button that copies it. */
const TYPED: readonly (string | undefined)[] = ['bash', 'markdown', 'json'];

function Block({ block, name }: { block: ArticleBlock; name: string }): ReactNode {
  switch (block.type) {
    case 'paragraph': return <p>{inline(block.children)}</p>;
    case 'under': return <h3 id={block.id}>{block.title}</h3>;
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

const TITLE = 'article-title';

/** The articles are in English; the words around them are in the reader's language. */
export function ArticleText({ slug, text, list }: { slug: ArticleSlug; text: Text; list: GuideList }) {
  const headings = useMemo((): Heading[] => [{ id: TITLE, title: text.title, level: 1 }, ...text.sections.flatMap(({ id, title, blocks }): Heading[] => [
    { id, title, level: 2 },
    ...blocks.flatMap((block) => (block.type === 'under' ? [{ id: block.id, title: block.title, level: 3 as const }] : [])),
  ])], [text]);
  return (
    <GuideFrame list={list} here={articlePath(slug)} headings={headings} lang="en" lead={<><p className="doc-lead">{inline(text.lead)}</p><p className="ds-meta">{inline(text.byline)}</p></>}>
      {text.sections.map(({ id, title, blocks }) => <section key={id} lang="en">
        <h2 id={id}>{title}</h2>
        {blocks.map((block, at) => <Block key={at} block={block} name={title} />)}
      </section>)}
    </GuideFrame>
  );
}
