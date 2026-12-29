// The texts of the guide: the page draws them (Guide.tsx), and so does the build, into the files of their addresses
// (StaticPages.tsx), so that a reader and a search engine have the text before the app is there.
import { useMemo, type ReactNode } from 'react';
import { ARTICLES, articlePath } from '../articles';
import { ARTICLE_HEADS } from '../guideHeads';
import type { GuideBlock, GuideCommand, GuideHeading, GuideList, GuideScreen, GuideStory, GuideText } from '../guide';
import { GUIDE_PAGES, guidePath, type GuideSlug } from '../guidePages';
import { Rich, useT } from '../i18n';
import { AppLink } from './AppLink';
import { CopyCommand } from './CopyCommand';
import { Note } from './Form';
import { Figure } from './GuideFigures';
import { GuideFrame, type Heading } from './GuideFrame';
import { TerminalText } from './TerminalText';

/** What is known of the guide in one language. */
export interface GuideTexts { guide: GuideText; story: GuideStory; list: GuideList }

const TITLE = 'guide-title';

/** `code`, **bold** and [a link](/guide/…). */
function Words({ children }: { children: string }): ReactNode {
  return children.split(/(\[[^\]]+\]\([^)]+\))/).map((part, at) => {
    const link = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(part);
    return link ? <AppLink key={at} href={link[2]!}>{link[1]}</AppLink> : part && <Rich key={at}>{part}</Rich>;
  });
}

function Command({ command }: { command: GuideCommand }) {
  if (typeof command === 'string') return <CopyCommand text={command} />;
  return <>{command.map(([use, text]) => <div key={text} className="doc-command"><p>{use}</p><CopyCommand text={text} /></div>)}</>;
}

/** What a terminal shows, in text: it can be selected, and it is read aloud. */
function Screen({ screen, text }: GuideScreen) {
  return (
    <figure className="doc-screen">
      <figcaption>{screen}</figcaption>
      <TerminalText text={text} />
    </figure>
  );
}

const isHeading = (block: GuideBlock): block is GuideHeading => typeof block !== 'string' && 'title' in block;

function Block({ block, texts }: { block: GuideBlock; texts: GuideTexts }): ReactNode {
  if (typeof block === 'string') return <p><Words>{block}</Words></p>;
  if ('title' in block) return block.under ? <h3 id={block.id}>{block.title}</h3> : <h2 id={block.id}>{block.title}</h2>;
  if ('list' in block) return <ul>{block.list.map((line) => <li key={line}><Words>{line}</Words></li>)}</ul>;
  if ('steps' in block) return (
    <ol className="ds-steps">
      {block.steps.map((step) => <li key={step.do}>
        <p><Words>{step.do}</Words></p>
        {step.run && <Command command={step.run} />}
        {step.see && <p className="ds-soft"><b>{texts.guide.see}</b> <Words>{step.see}</Words></p>}
        {step.look?.map((look) => <Block key={'figure' in look ? look.figure : look.screen} block={look} texts={texts} />)}
      </li>)}
    </ol>
  );
  if ('run' in block) return <div className="doc-command"><p><Words>{block.use}</Words></p><CopyCommand text={block.run} /></div>;
  if ('figure' in block) return <Figure {...block} story={texts.story} />;
  if ('screen' in block) return <Screen {...block} />;
  if ('table' in block) return (
    <table className="ds-tbl">
      <caption className="ds-vh">{block.table.name}</caption>
      <thead><tr>{block.table.head.map((cell) => <th key={cell} scope="col">{cell}</th>)}</tr></thead>
      <tbody>{block.table.rows.map(([first, ...rest]) => <tr key={first}>
        <th scope="row"><Words>{first!}</Words></th>
        {rest.map((cell) => <td key={cell}><Words>{cell}</Words></td>)}
      </tr>)}</tbody>
    </table>
  );
  if ('ask' in block) return <>{block.ask.map(([prompt, does]) => <div key={prompt} className="doc-command"><CopyCommand text={prompt} /><p className="ds-soft">{does}</p></div>)}</>;
  return <Note level="info" word={block.note}>{block.text.map((line) => <p key={line}><Words>{line}</Words></p>)}</Note>;
}

/** The blocks under each heading of the second level, and what comes before the first. */
function sectionsOf(blocks: readonly GuideBlock[]): GuideBlock[][] {
  const sections: GuideBlock[][] = [];
  for (const block of blocks) {
    if (!sections.length || (isHeading(block) && !block.under)) sections.push([]);
    sections.at(-1)!.push(block);
  }
  return sections;
}

/** Whether a page holds a screen of the app or a terminal, whose people and words are made up. */
const shows = (blocks: readonly GuideBlock[]): boolean => blocks.some((block) => typeof block !== 'string' && ('figure' in block || 'screen' in block || ('steps' in block && block.steps.some(({ look }) => look?.length))));

/** One page of the guide, with the way to the one before it and the one after it. */
export function GuidePage({ slug, texts }: { slug: GuideSlug; texts: GuideTexts }) {
  const { guide, list } = texts;
  const { title, lead, blocks } = guide.pages[slug];
  const headings = useMemo((): Heading[] => [{ id: TITLE, title, level: 1 }, ...blocks.filter(isHeading).map((block): Heading => ({ id: block.id, title: block.title, level: block.under ? 3 : 2 }))], [title, blocks]);
  const at = GUIDE_PAGES.findIndex((page) => page.slug === slug);
  const turn = (to: number, word: string) => {
    const page = GUIDE_PAGES[to];
    return page && <AppLink href={guidePath(page.slug)} rel={to < at ? 'prev' : 'next'}><span className="ds-meta">{word}</span> <b>{guide.pages[page.slug].title}</b></AppLink>;
  };
  return (
    <GuideFrame list={list} here={guidePath(slug)} headings={headings} lead={<p className="doc-lead"><Words>{lead}</Words></p>}>
      {sectionsOf(blocks).map((section, nth) => <section key={nth}>{section.map((block, each) => <Block key={each} block={block} texts={texts} />)}</section>)}
      {shows(blocks) && <section><p className="ds-soft">{guide.about}</p></section>}
      <nav className="doc-turn" aria-label={`${list.previous}, ${list.next}`}>{turn(at - 1, list.previous)}{turn(at + 1, list.next)}</nav>
    </GuideFrame>
  );
}

/** Where the guide was one page, each of its sections had this name in the address (/guide#setup). */
export const FORMER_SECTIONS: Record<GuideSlug, string> = {
  'what-cxthub-keeps': 'keeps', setup: 'setup', 'invite-your-team': 'team', 'a-day-in-a-team': 'day', 'three-people-one-week': 'week',
  'agents-in-the-team': 'agents', 'read-the-history': 'history', 'hand-over-and-review': 'review', secrets: 'secrets', habits: 'habits',
};

/** /guide: every page and every article, each with what it answers. */
export function GuideOverview({ texts }: { texts: GuideTexts }) {
  const t = useT();
  const { guide, list } = texts;
  const headings = useMemo((): Heading[] => [{ id: TITLE, title: guide.title, level: 1 }, { id: 'pages', title: guide.inGuide, level: 2 }, { id: 'articles', title: t('article.more'), level: 2 }], [guide, t]);
  return (
    <GuideFrame list={list} here={guidePath()} headings={headings} lead={<p className="doc-lead">{guide.lead}</p>}>
      <section>
        <h2 id="pages">{guide.inGuide}</h2>
        <ol className="doc-index">{GUIDE_PAGES.map(({ slug }) => <li key={slug} id={FORMER_SECTIONS[slug]}><AppLink href={guidePath(slug)}>{guide.pages[slug].title}</AppLink><p>{guide.pages[slug].line}</p></li>)}</ol>
        <p className="ds-soft">{guide.about}</p>
      </section>
      <section>
        <h2 id="articles">{t('article.more')}</h2>
        <p>{t('article.about')}</p>
        <ul className="doc-index" lang="en">{ARTICLES.map(({ slug }) => <li key={slug}><AppLink href={articlePath(slug)}>{ARTICLE_HEADS[slug].title}</AppLink><p>{ARTICLE_HEADS[slug].description}</p></li>)}</ul>
      </section>
    </GuideFrame>
  );
}
