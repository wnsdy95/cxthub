import React from 'react';
import { useT } from '../i18n';
import { parseMarkdownPresentation, type MarkdownBlock, type MarkdownInline } from '../markdownPresentation';
import { safeHttpUrl } from '../urls';
import { WideTable } from './WideTable';

function renderInline(children: MarkdownInline[]): React.ReactNode[] {
  return children.map((child, index) => {
    switch (child.type) {
      case 'text':
        return child.text;
      case 'strong':
        return <strong key={index}>{renderInline(child.children)}</strong>;
      case 'em':
        return <em key={index}>{renderInline(child.children)}</em>;
      case 'code':
        return <code key={index}>{child.text}</code>;
      case 'link': {
        const href = safeHttpUrl(child.href);
        return href ? (
          <a key={index} href={href} target="_blank" rel="noopener noreferrer">{renderInline(child.children)}</a>
        ) : <React.Fragment key={index}>{renderInline(child.children)}</React.Fragment>;
      }
    }
  });
}

function MarkdownTable({ children }: { children: React.ReactNode }) {
  return <WideTable name={useT()('common.table')} className="md-table ds-tbl-box">{children}</WideTable>;
}

function renderBlock(block: MarkdownBlock, index: number): React.ReactNode {
  switch (block.type) {
    case 'paragraph':
      return <p key={index}>{renderInline(block.children)}</p>;
    case 'pre':
      return <pre key={index}>{block.text}</pre>;
    case 'heading': {
      // Headings sit inside a message, so they start three levels down; the fourth to sixth are drawn as the third.
      const Tag = (['h4', 'h5', 'h6'] as const)[Math.min(block.level, 3) - 1];
      return <Tag key={index} className={block.level > 3 ? 'md-minor' : undefined}>{renderInline(block.children)}</Tag>;
    }
    case 'list': {
      const Tag = block.ordered ? 'ol' : 'ul';
      return (
        <Tag key={index} start={block.start}>
          {block.items.map((item, itemIndex) => <li key={itemIndex}>{renderInline(item.children)}{item.blocks?.map(renderBlock)}</li>)}
        </Tag>
      );
    }
    case 'table':
      return (
        <MarkdownTable key={index}>
          <table className="ds-tbl">
            <thead><tr>{block.head.map((cell, column) => <th key={column} style={{ textAlign: block.align[column] ?? undefined }}>{renderInline(cell)}</th>)}</tr></thead>
            <tbody>
              {block.rows.map((row, rowIndex) => (
                <tr key={rowIndex}>{row.map((cell, column) => <td key={column} style={{ textAlign: block.align[column] ?? undefined }}>{renderInline(cell)}</td>)}</tr>
              ))}
            </tbody>
          </table>
        </MarkdownTable>
      );
    case 'quote':
      return <blockquote key={index}>{block.blocks.map(renderBlock)}</blockquote>;
    case 'rule':
      return <hr key={index} />;
  }
}

export function Markdown({ text }: { text: string }) {
  return <div className="md ds-md">{parseMarkdownPresentation(text).map(renderBlock)}</div>;
}
