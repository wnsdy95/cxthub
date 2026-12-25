// The guide for teams (/guide). It is read with its texts in the reader's language, and only when it is opened (parts.ts).
import { createContext, useContext, useEffect, type CSSProperties, type ReactNode } from 'react';
import { arriveAtSection } from '../arrival';
import type { GuideBlock, GuideCommand, GuideScreen, GuideShot, GuideShots, GuideText } from '../guide';
import { Rich, useLocale } from '../i18n';
import { useMediaQuery } from '../mediaQuery';
import { useTheme } from '../theme';
import { AppLink } from './AppLink';
import { CopyCommand } from './CopyCommand';
import { Note } from './Form';
import { MarketingFooter, PublicBar, type OpenSignIn } from './MarketingChrome';

function Command({ command }: { command: GuideCommand }) {
  if (typeof command === 'string') return <CopyCommand text={command} />;
  return <>{command.map(([use, text]) => <div key={text} className="doc-command"><p>{use}</p><CopyCommand text={text} /></div>)}</>;
}

const Shots = createContext<GuideShots>({ url: {}, size: {} });

/** A picture of the app in the reader's theme and at the width of the window, read when it comes near. */
function Shot({ shot, alt, points }: GuideShot) {
  const { url, size } = useContext(Shots);
  const system = useMediaQuery('(prefers-color-scheme: dark)');
  const theme = useTheme((state) => state.theme);
  const shade = theme === 'auto' ? (system ? 'dark' : 'light') : theme;
  const [phoneWidth, phoneHeight] = size[shot].phone, [width, height] = size[shot].wide;
  return (
    <figure className="doc-shot" style={{ '--wide': `${width}px`, '--phone': `${phoneWidth}px` } as CSSProperties}>
      <picture>
        <source media="(max-width: 600px)" srcSet={url[`${shot}-${shade}-phone`]} width={phoneWidth} height={phoneHeight} />
        <img src={url[`${shot}-${shade}-wide`]} width={width} height={height} alt={alt} loading="lazy" decoding="async" />
      </picture>
      {points && <figcaption><ol>{points.map((point, at) => <li key={point}><b className="doc-point">{at + 1}</b><span><Rich>{point}</Rich></span></li>)}</ol></figcaption>}
    </figure>
  );
}

/** What a terminal shows, in text: it can be selected, and it is read aloud. */
function Screen({ screen, text }: GuideScreen) {
  return (
    <figure className="doc-screen">
      <figcaption>{screen}</figcaption>
      <pre>{text.split('\n').map((line, at, all) => {
        // A line that wraps goes on two characters further in; a paragraph of an answer is set in already.
        // "\u203a 1. …" is the chosen line of a menu, not something typed.
        const set = line.search(/[^ ]|$/), paragraph = set === 2 && all[at - 1] === '';
        return (
          <span key={at} className={/^[$\u276f\u203a] (?!\d+\. )/.test(line) ? 'doc-typed' : line.startsWith('\u22ef') ? 'doc-cut' : undefined}
            style={{ '--in': `${paragraph ? set : set + 2}ch`, '--first': paragraph ? '0' : '-2ch' } as CSSProperties}>{line.trimStart()}{'\n'}</span>
        );
      })}</pre>
    </figure>
  );
}

function Block({ block, see }: { block: GuideBlock; see: string }): ReactNode {
  if (typeof block === 'string') return <p><Rich>{block}</Rich></p>;
  if ('title' in block) return <h3>{block.title}</h3>;
  if ('list' in block) return <ul>{block.list.map((line) => <li key={line}><Rich>{line}</Rich></li>)}</ul>;
  if ('steps' in block) return (
    <ol className="ds-steps">
      {block.steps.map((step) => <li key={step.do}>
        <p><Rich>{step.do}</Rich></p>
        {step.run && <Command command={step.run} />}
        {step.see && <p className="ds-soft"><b>{see}</b> <Rich>{step.see}</Rich></p>}
        {step.look?.map((look) => <Block key={'shot' in look ? look.shot : look.screen} block={look} see={see} />)}
      </li>)}
    </ol>
  );
  if ('run' in block) return <div className="doc-command"><p><Rich>{block.use}</Rich></p><CopyCommand text={block.run} /></div>;
  if ('shot' in block) return <Shot {...block} />;
  if ('screen' in block) return <Screen {...block} />;
  if ('table' in block) return (
    <table className="ds-tbl">
      <caption className="ds-vh">{block.table.name}</caption>
      <thead><tr>{block.table.head.map((cell) => <th key={cell} scope="col">{cell}</th>)}</tr></thead>
      <tbody>{block.table.rows.map(([first, ...rest]) => <tr key={first}>
        <th scope="row"><Rich>{first}</Rich></th>
        {rest.map((cell) => <td key={cell}><Rich>{cell}</Rich></td>)}
      </tr>)}</tbody>
    </table>
  );
  if ('ask' in block) return <>{block.ask.map(([prompt, does]) => <div key={prompt} className="doc-command"><CopyCommand text={prompt} /><p className="ds-soft">{does}</p></div>)}</>;
  if ('note' in block) return <Note level="info" word={block.note}>{block.text.map((line) => <p key={line}><Rich>{line}</Rich></p>)}</Note>;
  return <p><AppLink href={block.to}>{block.link}</AppLink></p>;
}

/** The guide in the language of `text`, with the pictures of that language. */
export function guideIn(text: GuideText, shots: GuideShots) {
  return function GuidePage({ onSignIn }: { onSignIn?: OpenSignIn }) {
    const locale = useLocale();
    useEffect(() => {
      const end = arriveAtSection();
      if (!end) window.scrollTo({ top: 0, left: 0 });
      return end;
    }, []);
    return (
      <div className="ds doc-page" lang={locale}>
        <PublicBar onSignIn={onSignIn} crumb={<span className="app-crumb"><span className="app-crumb-name">{text.title}</span></span>} />
        <div className="doc-body">
          <nav className="doc-toc" aria-labelledby="doc-toc-title">
            <h2 id="doc-toc-title" className="ds-lbl">{text.contents}</h2>
            <ol>{text.sections.map(({ id, title }) => <li key={id}><a href={`#${id}`}>{title}</a></li>)}</ol>
          </nav>
          <Shots.Provider value={shots}><main className="doc" aria-labelledby="guide-title">
            <h1 id="guide-title" className="doc-title">{text.title}</h1>
            <p className="doc-lead">{text.lead}</p>
            {text.sections.map(({ id, title, blocks }) => <section key={id} aria-labelledby={id}>
              <h2 id={id}>{title}</h2>
              {blocks.map((block, at) => <Block key={at} block={block} see={text.see} />)}
            </section>)}
          </main></Shots.Provider>
        </div>
        <MarketingFooter current="guide" />
      </div>
    );
  };
}
