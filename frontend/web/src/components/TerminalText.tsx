import type { CSSProperties } from 'react';

/** What a terminal shows, or a text as it is typed: every line wraps, and what is set in stays set in. */
export function TerminalText({ text }: { text: string }) {
  return (
    <pre>{text.split('\n').map((line, at, all) => {
      // A line that wraps goes on two characters further in; a paragraph of an answer is set in already.
      // "\u203a 1. …" is the chosen line of a menu, not something typed.
      const set = line.search(/[^ ]|$/), paragraph = set === 2 && all[at - 1] === '';
      return (
        <span key={at} className={/^[$\u276f\u203a] (?!\d+\. )/.test(line) ? 'doc-typed' : line.startsWith('\u22ef') ? 'doc-cut' : undefined}
          style={{ '--in': `${paragraph ? set : set + 2}ch`, '--first': paragraph ? '0' : '-2ch' } as CSSProperties}>{line.trimStart()}{'\n'}</span>
      );
    })}</pre>
  );
}
