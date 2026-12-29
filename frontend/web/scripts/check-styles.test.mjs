import assert from 'node:assert/strict';
import { test } from 'node:test';
import { componentProblems, readTokens, sheetProblems } from './check-styles.mjs';

const tokens = readTokens('/* breakpoint-phone: 600px @media (max-width: 600px) */ :root { --ref-ink: #111111; --color-ink: var(--ref-ink); --space-2: var(--ref-8); --layout-width-5: var(--ref-size-720); --lane-1: var(--ref-ink); --lane-1-on-ink: var(--ref-ink); }');
const sheet = (css) => sheetProblems(css, tokens, new Set(['own'])).map(([line, message]) => `${line} ${message}`);
const component = (tsx) => componentProblems(tsx, tokens, new Set(['own'])).map(([, message]) => message);

test('a sheet of tokens passes', () => {
  assert.deepEqual(sheet('.a { color: var(--color-ink); padding: 0 calc(var(--space-2) * -1); width: 100%; flex: 1 0 0; line-height: 1; z-index: 0; }\n@media (max-width: 600px) { .a { gap: var(--own, var(--space-2)); max-height: 50vh; } }\n@container (width < 720px) { .a { gap: 0; } }\n.on { --lane-1: var(--lane-1-on-ink); } /* 14px of #fff */'), []);
});
test('a raw value is found where it stands', () => {
  for (const [css, said] of [
    ['.a { color: #fff; }', 'raw color #fff'], ['.a { color: rgba(0, 0, 0, 0.5); }', 'raw color rgba('], ['.a { background: white; }', 'raw color white'],
    ['.a { font-size: 0.85rem; }', 'raw size 0.85rem'], ['.a { padding: 0 12px; }', 'raw size 12px'], ['.a { transition: opacity 150ms; }', 'raw duration 150ms'],
    ['.a { transition: opacity var(--own) ease-in; }', 'raw easing'], ['.a { font-weight: 600; }', 'raw number in font-weight'], ['.a { z-index: 40; }', 'raw number in z-index'],
    ['.a { line-height: 1.5; }', 'raw number in line-height'], ['.a { color: var(--ref-ink); }', 'names the primitive --ref-ink'], ['.a { color: var(--muted); }', '--muted is not a token'],
    ['.a { --color-ink: var(--own); }', 'redefines the token --color-ink'], ['@media (max-width: 700px) { .a { width: 0; } }', '700px, which is no breakpoint'],
    ['@media (max-width: 720px) { .a { width: 0; } }', '720px, which is no breakpoint'], ['@container (width < 700px) { .a { width: 0; } }', '700px, which is no breakpoint'],
  ]) assert.match(sheet(`.b { width: 0; }\n${css}`).join('\n'), new RegExp(`^2 .*${said.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}`), css);
});
test('a column that grows with its longest word is found', () => {
  for (const css of ['.a { display: grid; gap: 0; }', '.a { gap: 0; display: inline-grid; }', '.a { display: grid; grid-template-rows: auto 1fr; }',
    '.a { grid-template-columns: auto 1fr; }', '.a { grid-template-columns: minmax(0, 1fr) 2.5fr; }', '.a { grid-template-columns: repeat(3, 1fr); }'])
    assert.match(sheet(css).join('\n'), /^1 .*longest word/, css);
  for (const css of ['.a { display: grid; grid-template-columns: minmax(0, 1fr); }', '.a { display: grid; place-items: center; }', '.a { display: grid; grid-auto-flow: column; }',
    '.a { grid-template-columns: repeat(auto-fill, minmax(min(100%, var(--own)), 1fr)); }', '.a { grid-template-rows: auto 1fr; }'])
    assert.deepEqual(sheet(css), [], css);
});
test('a component draws with tokens too', () => {
  assert.deepEqual(component(`<i style={{ width: \`\${n}%\` }} /><path fill="none" stroke="var(--color-ink)" />`), []);
  assert.equal(component(`<i style={{ color: '#fff' }} />`).length, 1);
  assert.equal(component(`<i style={{ fontSize: 13 }} />`).length, 1);
  assert.equal(component(`<path fill="#fff" />`).length, 1);
  assert.equal(component(`const c = 'var(--muted)';`).length, 1);
});
