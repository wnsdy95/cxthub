// Home: what CXTHub is, how a team starts with it, what it does, and what it costs.
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { arriveAtSection } from '../arrival';
import { articleOf, articlePath, type ArticleSlug } from '../articles';
import { DEFAULT_CATALOG, bytesLabel, cycleTotal, planOf, usd, type BillingTier } from '../billing';
import { useMe } from '../hooks';
import { guidePath } from '../guidePages';
import { useT, Rich } from '../i18n';
import { repositoryCreationPath } from '../route';
import { copiedCommand } from '../telemetry/events';
import { AppLink } from './AppLink';
import { CopyCommand } from './CopyCommand';
import { LandingGraph } from './LandingGraph';
import { LandingHero } from './LandingHero';
import { MarketingFooter, MarketingHeader, SOURCE_URL, type OpenSignIn } from './MarketingChrome';
import { OutMark } from './OutMark';
import { ProviderMark } from './ProviderMark';

const INSTALL =
  'curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh';
/** The same on Windows, in PowerShell (distrib/install.ps1). */
const INSTALL_WINDOWS = 'irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex';

/** The server this page is served from: the host the setup command names. */
function currentOrigin(): string {
  return typeof window === 'undefined' ? 'https://cxthub.io' : window.location.origin;
}

/** Whether a drawing was seen yet: it draws itself once, when it is first seen. Without the means to know, it is simply there. */
function useSeen() {
  const svg = useRef<SVGSVGElement>(null);
  const [seen, setSeen] = useState(() => typeof IntersectionObserver === 'undefined');
  useEffect(() => {
    if (seen || !svg.current) return;
    const observer = new IntersectionObserver((entries) => { if (entries.some((entry) => entry.isIntersecting)) setSeen(true); }, { threshold: 0.2 });
    observer.observe(svg.current);
    return () => observer.disconnect();
  }, [seen]);
  return { svg, seen };
}

function Drawing({ label, height, paths, nodes }: { label: string; height: number; paths: string[]; nodes: [number, number][] }) {
  const { svg, seen } = useSeen();
  return (
    <svg ref={svg} className={`pub-drawing${seen ? ' is-seen' : ''}`} viewBox={`0 0 400 ${height}`} role="img" aria-label={label}>
      {paths.map((d) => <path key={d} d={d} pathLength={1} />)}
      {nodes.map(([cx, cy]) => <circle key={`${cx} ${cy}`} cx={cx} cy={cy} r={3.5} />)}
    </svg>
  );
}

/** The two parts of sessions behind the commit in the drawing: who asked which agent what, and the answer. */
const PARTS = [
  { agent: 'claude', name: 'Claude Code', who: 'alex', ask: 'landing.figAsk1', answer: 'landing.figAnswer1' },
  { agent: 'codex', name: 'Codex', who: 'mina', ask: 'landing.figAsk2', answer: 'landing.figAnswer2' },
] as const;

/** A pushed commit, as a chosen commit row, and under it the parts of the sessions that made it. Nothing in it is pressed. */
function CommitFigure() {
  const t = useT();
  const { svg, seen } = useSeen();
  return (
    <svg ref={svg} className={`pub-fig${seen ? ' is-seen' : ''}`} viewBox="0 0 400 304" role="img" aria-label={t('landing.figLabel')}>
      <rect className="pub-fig-commit" y={16} width={400} height={64} />
      <g className="pub-fig-in" data-turn={1}>
        <path className="pub-fig-stem" d="M 24 43 L 24 80" />
        <circle className="pub-fig-node" cx={24} cy={43} r={5.5} />
        <text className="pub-fig-title" x={48} y={44}>{t('landing.figCommit')}</text>
        <text className="pub-fig-sha" x={48} y={65}>d3a91f0c2b · main</text>
      </g>
      <path className="pub-fig-line" pathLength={1} d="M 24 80 L 24 126 Q 24 142 40 142 L 48 142" />
      <path className="pub-fig-line" pathLength={1} d="M 24 126 L 24 238 Q 24 254 40 254 L 48 254" />
      {PARTS.map((part, index) => (
        <g key={part.agent} className="pub-fig-in" data-turn={index + 2} transform={`translate(0 ${index * 112})`}>
          <rect className="pub-fig-card" x={48.5} y={96} width={351} height={92} />
          <rect className={`pub-fig-${part.agent}`} x={64} y={116} width={7} height={7} />
          <text className="pub-fig-agent" x={80} y={124}>{part.name}</text>
          <text className="pub-fig-who" x={384} y={124} textAnchor="end">{part.who}</text>
          <text x={64} y={149}>{t(part.ask)}</text>
          <text className="pub-fig-soft" x={64} y={171}>{t(part.answer)}</text>
        </g>
      ))}
    </svg>
  );
}

/** One of the six steps from nothing to a commit a teammate can read. */
function Step({ title, children }: { title: string; children: ReactNode }) {
  return <li className="pub-cell"><h3 className="pub-h">{title}</h3><div className="pub-cell-body">{children}</div></li>;
}

const FEATURES = ['f1', 'f2', 'f3', 'f4', 'f5', 'f6'] as const;
const TIERS: BillingTier[] = ['free', 'basic', 'pro', 'enterprise'];
const PRICE_UNIT = { free: null, basic: 'pricing.perSeatMonth', pro: 'pricing.perSeatMonth', enterprise: 'pricing.perBundleMonth' } as const;

/** The price list built into the page. The launch offer is left to the pricing page, which asks the server what is on sale. */
function PricingBand() {
  const t = useT();
  return (
    <section className="pub-band pub-halves" aria-labelledby="landing-pricing">
      <div>
        <h2 id="landing-pricing" className="pub-h">{t('pricing.title')}</h2>
        <p className="pub-after">{t('pricing.subtitle')}</p>
        <AppLink className="pub-btn pub-btn-ink pub-apart" href="/pricing">{t('landing.ctaPricing')}</AppLink>
        <ul className="pub-list pub-apart">
          <li>{t('pricing.peopleUnlimited')}</li>
          <li>{t('pricing.seatMeans')}</li>
          <li>{t('pricing.includeAgents')}</li>
          <li>{t('pricing.publicFreeShort')}</li>
        </ul>
      </div>
      <ul className="pub-plans-short" aria-label={t('pricing.planAria')}>
        {TIERS.map((tier) => {
          const plan = planOf(DEFAULT_CATALOG, tier);
          const base = usd(plan.monthly ? cycleTotal(plan.monthly.regular, 1) : 0);
          const unit = PRICE_UNIT[tier];
          return (
            <li key={tier}>
              <h3 className="pub-h">{t(`pricing.name_${tier}`)}</h3>
              <p>{t(`pricing.summary_${tier}`)}</p>
              <p className="pub-price">{base}{unit && <small>{t(unit)}</small>}</p>
              <p>{t(`pricing.unit_${tier}`, { size: bytesLabel(plan.terms.storage_bytes), bundle: base, period: t('pricing.perMonth') })}</p>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/** The articles for who does not know CXTHub yet: what they came to look for, a comparison and a test. */
const READ_FIRST: ArticleSlug[] = ['claude-code-shared-memory', 'share-claude-code-sessions', 'entire-cli-alternative', 'raw-context-vs-summary'];

/** The guide, and a few of the articles beside it by the names its own list gives them. Only the articles are in English everywhere: the line that says so is theirs. */
function GuideBand() {
  const t = useT();
  return (
    <section className="pub-band pub-halves" aria-labelledby="landing-guide">
      <h2 id="landing-guide" className="pub-h"><AppLink href={guidePath()}>{t('landing.guide')}</AppLink></h2>
      <div>
        <h3 className="pub-h">{t('article.more')}</h3>
        <p className="pub-after pub-soft">{t('article.about')}</p>
        <ul className="pub-list pub-apart" lang="en">
          {READ_FIRST.map((slug) => <li key={slug}><AppLink href={articlePath(slug)}>{articleOf(slug)!.name}</AppLink></li>)}
        </ul>
      </div>
    </section>
  );
}

export function Landing({ onSignIn }: { onSignIn?: OpenSignIn }) {
  const t = useT();
  const me = useMe().data;

  useEffect(() => {
    // A link from another page names a section: open the page there.
    const end = arriveAtSection();
    if (!end) window.scrollTo({ top: 0, left: 0 });
    return end;
  }, []);

  return (
    <div className="ds pub">
      <MarketingHeader onSignIn={onSignIn} page="landing" />
      <main>
        <LandingHero onSignIn={onSignIn} />
        <div className="pub-in">
          <section className="pub-band pub-thirds" aria-labelledby="landing-what">
            <div>
              <h2 id="landing-what" className="pub-h">{t('landing.eyebrow')}</h2>
              <p className="pub-after pub-soft">{t('landing.heroSub')}</p>
              <a className="pub-btn pub-btn-ink pub-apart" href="#workflow">{t('landing.propLead')}</a>
              <ul className="pub-list pub-apart">
                <li>{t('landing.proofCapture')}</li>
                <li>{t('landing.proofHistory')}</li>
                <li>{t('landing.proofSecurity')}</li>
              </ul>
            </div>
            <div>
              <CommitFigure />
              <h3 className="pub-h">{t('landing.propWork')}</h3>
              <pre className="pub-typed" aria-label={t('landing.propWorkCommands')}><code>$ git push</code></pre>
            </div>
            <div>
              <Drawing label={t('landing.propCutFigure')} height={190} nodes={[[32, 95], [278, 19], [368, 95]]}
                paths={['M 32 95 L 368 95', 'M 32 95 L 76 95 Q 96 95 96 75 L 96 39 Q 96 19 116 19 L 278 19', 'M 32 95 L 76 95 Q 96 95 96 115 L 96 151 Q 96 171 116 171 L 284 171 Q 304 171 304 151 L 304 115 Q 304 95 324 95 L 368 95']} />
              <h3 className="pub-h">{t('landing.propCut')}</h3>
              <pre className="pub-typed" aria-label={t('landing.propWorkCommands')}><code>$ cxt segments</code></pre>
            </div>
          </section>

          <section className="pub-band" id="timeline" aria-labelledby="landing-graph-title"><LandingGraph /></section>

          <section className="pub-band pub-halves" aria-labelledby="landing-why">
            <div>
              <h2 id="landing-why" className="pub-h">{t('landing.storyTitle')}</h2>
              <p className="pub-after pub-soft">{t('landing.storyBody')}</p>
            </div>
            <div>
              <Drawing label={t('landing.heldFigure')} height={190} nodes={[[32, 95], [258, 19], [368, 95]]}
                paths={['M 32 95 L 368 95', 'M 32 95 L 76 95 Q 96 95 96 75 L 96 39 Q 96 19 116 19 L 258 19', 'M 32 95 L 76 95 Q 96 95 96 115 L 96 151 Q 96 171 116 171 L 284 171 Q 304 171 304 151 L 304 115 Q 304 95 324 95 L 368 95']} />
              <h3 className="pub-h">{t('landing.heldTitle')}</h3>
              <p className="pub-after pub-soft">{t('landing.heldBody')}</p>
            </div>
          </section>

          <section className="pub-band pub-steps" id="workflow" aria-labelledby="landing-steps">
            <h2 id="landing-steps" className="ds-vh">{t('landing.stepsLabel')}</h2>
            <ol>
              <Step title={t('landing.stepRepositoryTitle')}>
                <p>{t(me ? 'landing.stepRepositorySignedIn' : 'landing.stepRepository')}</p>
                {me
                  ? <AppLink className="pub-btn pub-btn-ink" href={repositoryCreationPath()}>{t('landing.createRepository')}</AppLink>
                  : <button type="button" className="pub-btn pub-btn-ink" onClick={() => onSignIn?.('signup', 'cta_bottom')}>{t('landing.ctaSignUp')}</button>}
              </Step>
              <Step title={t('landing.stepGithubTitle')}><p>{t('landing.stepGithub')}</p></Step>
              <Step title={t('landing.stepInstallTitle')}>
                <p>{t('landing.stepInstall')}</p>
                <div className="pub-install"><b>{t('landing.installUnix')}</b><CopyCommand text={INSTALL} onCopy={copiedCommand('install_unix')} /></div>
                <div className="pub-install"><b>{t('landing.installWindows')}</b><CopyCommand text={INSTALL_WINDOWS} onCopy={copiedCommand('install_windows')} /></div>
              </Step>
              <Step title={t('landing.stepSetupTitle')}>
                <p>{t('landing.stepSetup')}</p>
                <p><code>{`cxt setup ${currentOrigin()}/<creator>/<repository>`}</code></p>
                <p className="pub-soft">{t('landing.stepSetupMore')}</p>
              </Step>
              <Step title={t('landing.stepWorkTitle')}><p>{t('landing.stepWork')}</p></Step>
              <Step title={t('landing.stepReadTitle')}><p>{t('landing.stepRead')}</p></Step>
            </ol>
          </section>

          <section className="pub-band" aria-labelledby="landing-features">
            <h2 id="landing-features" className="ds-vh">{t('landing.featuresLabel')}</h2>
            <div className="pub-matrix">
              {FEATURES.map((feature) => (
                <section key={feature} id={feature === 'f5' ? 'security' : undefined} aria-labelledby={`landing-${feature}`}>
                  <h3 id={`landing-${feature}`} className="pub-h">{t(`landing.${feature}Title`)}</h3>
                  <p><Rich>{t(`landing.${feature}Body`)}</Rich></p>
                  {feature === 'f5' && <p>{t('landing.f5Why')}</p>}
                </section>
              ))}
            </div>
          </section>

          <PricingBand />

          <section className="pub-band">
            <dl className="pub-facts">
              <div><dt>{t('landing.sourceLabel')}</dt><dd>{t('landing.sourceBody')}</dd></div>
              <div><dt>{t('landing.agentsLabel')}</dt><dd>
                <ul>
                  <li><ProviderMark provider="claude" /> · {t('landing.pillClaude')}</li>
                  <li><ProviderMark provider="codex" /> · {t('landing.pillCodex')}</li>
                </ul>
                <p className="pub-soft">{t('landing.pillNote')}</p>
              </dd></div>
            </dl>
            <a className="pub-btn pub-btn-ink pub-apart" href={SOURCE_URL} target="_blank" rel="noreferrer">{t('landing.sourceLink')} <OutMark /></a>
          </section>

          <GuideBand />
        </div>
      </main>
      <MarketingFooter />
    </div>
  );
}
