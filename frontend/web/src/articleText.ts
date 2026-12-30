// What the Markdown of an article is made of: its title, the paragraph that answers the question, the line that says who
// checked it and with what, and its sections, with smaller headings in them. A text in another form is an error: the build reads every article.
import { parseMarkdownPresentation, type MarkdownBlock, type MarkdownInline } from './markdownPresentation';

/** The kinds of block an article is written with. A heading within a section is one of the third level. */
export type ArticleBlock = Extract<MarkdownBlock, { type: 'paragraph' | 'pre' | 'list' | 'table' }> | { type: 'under'; id: string; title: string };
export interface ArticleSection { id: string; title: string; blocks: ArticleBlock[] }
export interface ArticleText { title: string; lead: MarkdownInline[]; byline: MarkdownInline[]; sections: ArticleSection[] }

/** Where the files are that an article offers (public/data/). The web host answers them; the app has no page for them. */
export const FILES = '/data/';

/** The words alone. */
export const plain = (parts: readonly MarkdownInline[]): string => parts.map((part) => ('text' in part ? part.text : plain(part.children))).join('');

/** A heading, and its place in the address. */
const named = (children: readonly MarkdownInline[]) => {
  const title = plain(children);
  return { id: title.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, ''), title };
};

const written = (block: MarkdownBlock): block is Extract<MarkdownBlock, ArticleBlock> => block.type === 'paragraph' || block.type === 'pre' || block.type === 'list' || block.type === 'table';

export function readArticle(source: string): ArticleText {
  const [title, lead, byline, ...rest] = parseMarkdownPresentation(source);
  if (title?.type !== 'heading' || title.level !== 1 || lead?.type !== 'paragraph' || byline?.type !== 'paragraph' || byline.children[0]?.type !== 'em') {
    throw new Error('An article begins with its title, the answer in a paragraph, and a line in italics that says who checked it.');
  }
  const sections: ArticleSection[] = [];
  for (const block of rest) {
    if (block.type === 'heading' && block.level === 2) {
      sections.push({ ...named(block.children), blocks: [] });
      continue;
    }
    const section = sections.at(-1);
    if (section && block.type === 'heading' && block.level === 3) {
      section.blocks.push({ type: 'under', ...named(block.children) });
      continue;
    }
    if (!section || !written(block) || (block.type === 'list' && block.items.some((item) => item.blocks))) throw new Error(`An article cannot be drawn with this: ${JSON.stringify(block).slice(0, 80)}`);
    section.blocks.push(block);
  }
  return { title: plain(title.children), lead: lead.children, byline: byline.children[0].children, sections };
}
