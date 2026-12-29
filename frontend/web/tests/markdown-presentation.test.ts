import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { test } from 'node:test';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { Markdown } from '../src/components/Markdown';
import { I18nProvider } from '../src/i18n/index.tsx';
import { parseMarkdownPresentation, type MarkdownBlock, type MarkdownInline } from '../src/markdownPresentation';
import { loadDisplayFixture, loadMarkdownDisplayFixture } from './markdownDisplayFixture';

const text = (value: string): MarkdownInline => ({ type: 'text', text: value });
const strong = (...children: MarkdownInline[]): MarkdownInline => ({ type: 'strong', children });
const em = (...children: MarkdownInline[]): MarkdownInline => ({ type: 'em', children });
const code = (value: string): MarkdownInline => ({ type: 'code', text: value });
const link = (href: string, ...children: MarkdownInline[]): MarkdownInline => ({ type: 'link', href, children });
const paragraph = (...children: MarkdownInline[]): MarkdownBlock => ({ type: 'paragraph', children });

// The inline grammar written plainly: every delimiter is looked for afresh, so it takes quadratic time, but it says
// what the linear scanner must find.
const WORD = /[\p{L}\p{N}_]/u;
function referenceInline(source: string, depth = 0): MarkdownInline[] {
  const nested = (value: string) => (depth < 2 ? referenceInline(value, depth + 1) : [text(value)]);
  const parts: MarkdownInline[] = [];
  let last = 0;
  for (let at = 0; at < source.length;) {
    let found: { token: MarkdownInline; end: number } | undefined;
    const char = source[at];
    const closing = (mark: string, from: number) => { const index = source.indexOf(mark, from); return index < 0 ? source.length : index; };
    // A star between two letters or digits closes nothing.
    const closingStar = (from: number) => { const index = source.slice(from).search(/(?<![A-Za-z0-9])\*|\*(?![A-Za-z0-9])/); return index < 0 ? source.length : from + index; };
    // Two stars that both stand between factors, or an opening one that does before a space and a star, are typed as such.
    const factors = (from: number, width: number) => /[A-Za-z0-9)\]]\*?$/.test(source.slice(0, from)) && /^[A-Za-z0-9_([-]/.test(source.slice(from + width));
    const products = (end: number, width: number) => factors(at, width) && (/\s$/.test(source.slice(0, end)) || (/[A-Za-z0-9)\]]$/.test(source.slice(0, end)) && factors(end, width)));
    // So are those of a file pattern, but *path/to/file* is a path in italics.
    const pattern = (end: number) => !factors(at, 1) && (/^\*[,;]/.test(source.slice(at)) || (/\/\*?$/.test(source.slice(0, at)) && !WORD.test(source[at + 1] ?? ''))
      || (/^\*[./]/.test(source.slice(at)) && !(/^\S*[\p{L}\p{N}_]$/u.test(source.slice(at, end)) && !/^\*[\p{L}\p{N}_./]/u.test(source.slice(end)))));
    const flanked = (start: number, end: number) => end > start && end < source.length && !/\s/.test(source[start]) && !/\s/.test(source[end - 1]);
    if (char === '*' && source[at + 1] === '*') {
      const end = closingStar(at + 2);
      const folders = /\/\*?$/.test(source.slice(0, at)) && source[at + 2] === '/';
      if (end > at + 2 && source[end + 1] === '*' && !products(end, 2) && !folders) found = { token: strong(...nested(source.slice(at + 2, end))), end: end + 2 };
    } else if (char === '*') {
      const end = closingStar(at + 1);
      if (flanked(at + 1, end) && source[end + 1] !== '*' && !products(end, 1) && !pattern(end)) found = { token: em(...nested(source.slice(at + 1, end))), end: end + 1 };
    } else if (char === '_' && (at === 0 || !WORD.test(source[at - 1]))) {
      const end = closing('_', at + 1);
      if (flanked(at + 1, end) && (end + 1 === source.length || !WORD.test(source[end + 1]))) found = { token: em(...nested(source.slice(at + 1, end))), end: end + 1 };
    } else if (char === '`') {
      const end = closing('`', at + 1);
      if (end > at + 1 && end < source.length) found = { token: code(source.slice(at + 1, end)), end: end + 1 };
    } else if (char === '[') {
      const match = source.slice(at).match(/^\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/);
      if (match) found = { token: link(match[2], ...nested(match[1])), end: at + match[0].length };
    }
    if (!found) {
      at++;
      continue;
    }
    if (at > last) parts.push(text(source.slice(last, at)));
    parts.push(found.token);
    at = last = found.end;
  }
  if (last < source.length) parts.push(text(source.slice(last)));
  return parts;
}

// What a reader sees of the blocks, without marks: their text, one block after another.
function plain(blocks: MarkdownBlock[]): string {
  const inline = (children: MarkdownInline[]): string => children.map(child => ('children' in child ? inline(child.children) : child.text)).join('');
  return blocks.map(block => {
    switch (block.type) {
      case 'paragraph': case 'heading': return inline(block.children);
      case 'pre': return block.text;
      case 'list': return block.items.map(item => inline(item.children) + (item.blocks ? '\n' + plain(item.blocks) : '')).join('\n');
      case 'table': return [block.head, ...block.rows].map(row => row.map(inline).join('\t')).join('\n');
      case 'quote': return plain(block.blocks);
      case 'rule': return '';
    }
  }).join('\n');
}

test('mini-markdown produces typed blocks and nested inline nodes', () => {
  assert.deepEqual(parseMarkdownPresentation([
    '# First **bold**',
    '## Second `code`',
    '### Third [label](https://example.test/path?q=value#fragment)',
    '#### Fourth',
    'next line',
    '',
    '- **first**',
    '* second',
    '1. ordered',
    '23) `last`',
    '```language',
    '# literal **bold**\r',
    '```suffix',
  ].join('\n')), [
    { type: 'heading', level: 1, children: [text('First '), strong(text('bold'))] },
    { type: 'heading', level: 2, children: [text('Second '), code('code')] },
    { type: 'heading', level: 3, children: [text('Third '), link('https://example.test/path?q=value#fragment', text('label'))] },
    { type: 'heading', level: 4, children: [text('Fourth')] },
    paragraph(text('next line')),
    { type: 'list', ordered: false, items: [{ children: [strong(text('first'))] }, { children: [text('second')] }] },
    { type: 'list', ordered: true, items: [{ children: [text('ordered')] }, { children: [code('last')] }] },
    { type: 'pre', text: '# literal **bold**\r', language: 'language' },
  ]);
  // Marks nest inside bold text and link labels; code stays literal.
  assert.deepEqual(parseMarkdownPresentation('**bold `literal`** `**code**` [**label**](http://example.test)'), [
    paragraph(strong(text('bold '), code('literal')), text(' '), code('**code**'), text(' '), link('http://example.test', strong(text('label')))),
  ]);
  assert.deepEqual(parseMarkdownPresentation('**first\nsecond** `third\nfourth` [fifth\nsixth](https://example.test)'), [
    paragraph(strong(text('first\nsecond')), text(' '), code('third\nfourth'), text(' '), link('https://example.test', text('fifth\nsixth'))),
  ]);
  assert.deepEqual(parseMarkdownPresentation('a *new* timestamp and _this_ one, not snake_case_names, 2 * 3 * 4 or * loose *'), [
    paragraph(text('a '), em(text('new')), text(' timestamp and '), em(text('this')), text(' one, not snake_case_names, 2 * 3 * 4 or * loose *')),
  ]);
});

test('tables, quotes, rules and lower headings are blocks of their own', () => {
  assert.deepEqual(parseMarkdownPresentation([
    'What changed:',
    '| File | Change |',
    '| --- | :---: |',
    '| `a.go` | Accept *every* value |',
    '| b.go \\| c.go |',
    '',
    '> quoted **line**',
    '> second',
    '',
    '---',
    '###### small',
  ].join('\n')), [
    paragraph(text('What changed:')),
    { type: 'table', align: [null, 'center'], head: [[text('File')], [text('Change')]], rows: [
      [[code('a.go')], [text('Accept '), em(text('every')), text(' value')]],
      [[text('b.go | c.go')], []],
    ] },
    { type: 'quote', blocks: [paragraph(text('quoted '), strong(text('line')), text('\nsecond'))] },
    { type: 'rule' },
    { type: 'heading', level: 6, children: [text('small')] },
  ]);
  // A delimiter row whose cells do not match the header is no table.
  assert.deepEqual(parseMarkdownPresentation('a | b\n---'), [paragraph(text('a | b')), { type: 'rule' }]);
});

test('a list keeps indented lines and nested lists inside its item, and its numbering', () => {
  assert.deepEqual(parseMarkdownPresentation([
    '1. **First** step',
    '   continues here',
    '   - nested one',
    '   - nested two',
    '2. Second step',
    '',
    '3. Third step',
    'after',
  ].join('\n')), [
    { type: 'list', ordered: true, items: [
      { children: [strong(text('First')), text(' step\ncontinues here')], blocks: [
        { type: 'list', ordered: false, items: [{ children: [text('nested one')] }, { children: [text('nested two')] }] },
      ] },
      { children: [text('Second step')] },
      { children: [text('Third step')] },
    ] },
    paragraph(text('after')),
  ]);
  assert.deepEqual(parseMarkdownPresentation('4. four\n5. five'), [
    { type: 'list', ordered: true, start: 4, items: [{ children: [text('four')] }, { children: [text('five')] }] },
  ]);
  assert.deepEqual(parseMarkdownPresentation('- item\n\n  ```\n  code\n  ```\n- next'), [
    { type: 'list', ordered: false, items: [{ children: [text('item')], blocks: [{ type: 'pre', text: 'code' }] }, { children: [text('next')] }] },
  ]);
});

test('only the supported inline grammar is recognized and link destinations stay unsanitized in the AST', () => {
  for (const href of ['https://example.test', 'http://example.test/a?q=b#c', 'https://user:pass@example.test/private', 'https://?', 'https://example.test/\u0000']) {
    assert.deepEqual(parseMarkdownPresentation(`[label](${href})`), [paragraph(link(href, text('label')))]);
  }
  for (const source of [
    '[label](javascript:alert(1))', '[label](data:text/html,payload)', '[label](/relative)',
    '[label](HTTP://example.test)', '[label](https://example.test/has space)', '[label](https://)', '[](https://example.test)',
    'n*n is 4*k*(k+1) since n = 2*k+1', '2**3 and x**2', '(a+b)*(c-d)*e', 'a[i]*b[j]*-c', 'src/*.ts,lib/*.ts', 'src/**/*.ts and test/**/*.ts', '**/*.go',
    'GET */users/* and */teams/*', 'logs-*, shots-*', '*.log, web-*', '2**3 is even', 'char *a, *b;', '**unfinished', '**', '``', 'a * spaced *', '~~strike~~', '<script>alert(1)</script> &amp;',
  ]) {
    assert.deepEqual(parseMarkdownPresentation(source), [paragraph(text(source))], source);
  }
  assert.deepEqual(parseMarkdownPresentation('![label](https://example.test/image) [paren](https://example.test/a_(b))'), [
    paragraph(text('!'), link('https://example.test/image', text('label')), text(' '), link('https://example.test/a_(b', text('paren')), text(')')),
  ]);
});

test('stars that are typed as such stay, and marks beside words of any script still open and close', () => {
  assert.deepEqual(parseMarkdownPresentation('**n*n is odd** and *4*k is even*, 2**3 is **8**, *src/a.ts* and */home/alex*'), [
    paragraph(strong(text('n*n is odd')), text(' and '), em(text('4*k is even')), text(', 2**3 is '), strong(text('8')), text(', '), em(text('src/a.ts')), text(' and '), em(text('/home/alex'))),
  ]);
  assert.deepEqual(parseMarkdownPresentation('**C**ascading **S**heets, **yes**/**no**, *a*/*b*, *f*(x), **.env** and **/login**, API**key** and "\\n**Why.** So"'), [
    paragraph(strong(text('C')), text('ascading '), strong(text('S')), text('heets, '), strong(text('yes')), text('/'), strong(text('no')), text(', '), em(text('a')), text('/'), em(text('b')),
      text(', '), em(text('f')), text('(x), '), strong(text('.env')), text(' and '), strong(text('/login')), text(', API'), strong(text('key')), text(' and "\\n'), strong(text('Why.')), text(' So"')),
  ]);
  // "API**<Hangul>**<Hangul>" and the same with one star.
  assert.deepEqual(parseMarkdownPresentation('API**\uac00**\ub294 \uac00*\ub098*\ub294'), [paragraph(text('API'), strong(text('\uac00')), text('\ub294 \uac00'), em(text('\ub098')), text('\ub294'))]);
});

test('linear inline scanning exactly matches the plain grammar on small finite inputs', () => {
  const compare = (content: string) => {
    const source = `prefix ${content} suffix`;
    assert.deepEqual(parseMarkdownPresentation(source), [paragraph(...referenceInline(source))], JSON.stringify(content));
  };
  let samples = [''];
  for (let length = 0; length < 5; length++) {
    samples = samples.flatMap(sample => ['*', '_', '`', '[', ']', 'a', ' '].map(character => sample + character));
    for (const sample of samples) compare(sample);
  }
  samples = [''];
  for (let length = 0; length < 5; length++) {
    samples = samples.flatMap(sample => ['*', '/', '.', '(', 'a', '\uac00', ' '].map(character => sample + character));
    for (const sample of samples) compare(sample);
  }
  const fragments = [
    '**bold**', '**broken*', '*em*', '_em_', 'a_b_c', '`code`', '``', '[label](https://example.test)', '[**x**](https://example.test)',
    '[outer[inner](http://example.test/a_(b))', '[label](https://?)', '[label](https://)',
    '[](http://example.test)', '[label](HTTP://example.test)', '[label](https://example.test/a b)',
    '[', ']', '](', ')', '**', '*', '_', '`', 'plain',
  ];
  for (const first of fragments) for (const second of fragments) compare(first + second);
  for (const whitespace of [' ', '\t', '\n', '\r', '\f', '\v', '\u0085', '\u00a0', '\u2028', '\u2029', '\ufeff', '\u0000']) {
    compare(`[label](https://example.test/${whitespace})`);
    compare(`[label${whitespace}tail](https://example.test)`);
    if (whitespace !== '\n') compare(`*a${whitespace}*`);
  }
});

test('JavaScript line, whitespace, heading and fence semantics remain unchanged', () => {
  assert.deepEqual(parseMarkdownPresentation('\u00a0\n\ufeff\n\t\r\n\u2028\n'), []);
  assert.deepEqual(parseMarkdownPresentation('before\r\nsecond\rafter'), [paragraph(text('before\r\nsecond\rafter'))]);
  assert.deepEqual(parseMarkdownPresentation('#\u00a0Title\r\n# \n- \n1) '), [
    paragraph(text('#\u00a0Title\r')),
    { type: 'heading', level: 1, children: [] },
    { type: 'list', ordered: false, items: [{ children: [] }] },
    { type: 'list', ordered: true, items: [{ children: [] }] },
  ]);
  assert.deepEqual(parseMarkdownPresentation('#\u00a0Title'), [{ type: 'heading', level: 1, children: [text('Title')] }]);
  assert.deepEqual(parseMarkdownPresentation('\ufeff  ````ignored\n  **literal**\r\n\u00a0```suffix\n```unclosed\nlast\n'), [
    { type: 'pre', text: '  **literal**\r' },
    { type: 'pre', text: 'last\n', language: 'unclosed' },
  ]);
  for (const source of [' # indented', '#missing', '####### seventh', '-missing', '+ unsupported', '1.missing', '1] unsupported', '\u0085']) {
    assert.deepEqual(parseMarkdownPresentation(source), [paragraph(text(source))]);
  }
});

test('malformed headings become literal paragraphs and always advance', () => {
  for (const separator of ['\u2028', '\u2029', '\r']) {
    const malformed = `# before${separator}after`;
    assert.deepEqual(parseMarkdownPresentation(malformed), [paragraph(text(malformed))]);
    assert.deepEqual(parseMarkdownPresentation(`before\n${malformed}\nafter\n## valid`), [
      paragraph(text(`before\n${malformed}\nafter`)),
      { type: 'heading', level: 2, children: [text('valid')] },
    ]);
    assert.deepEqual(parseMarkdownPresentation(`# before${separator}`), [paragraph(text(`# before${separator}`))]);
    assert.deepEqual(parseMarkdownPresentation(`# ${separator}after`), [{ type: 'heading', level: 1, children: [text('after')] }]);
  }
});

test('renderer keeps existing element structure, literal content and URL security', () => {
  const render = (source: string) => renderToStaticMarkup(React.createElement(I18nProvider, null, React.createElement(Markdown, { text: source })));
  assert.equal(render('# First\n## Second\n### Third\n- **bold**\n* `code`\n1) [link](https://example.test)\n```\n<literal>\n```\nlast'),
    '<div class="md ds-md"><h4>First</h4><h5>Second</h5><h6>Third</h6><ul><li><strong>bold</strong></li><li><code>code</code></li></ul><ol><li><a href="https://example.test/" target="_blank" rel="noopener noreferrer">link</a></li></ol><pre>&lt;literal&gt;</pre><p>last</p></div>');
  assert.equal(render('[credentials](https://user:pass@example.test/private) [invalid](https://?)'), '<div class="md ds-md"><p>credentials invalid</p></div>');
  assert.equal(render('<script>alert(1)</script> [label](javascript:alert(1))'), '<div class="md ds-md"><p>&lt;script&gt;alert(1)&lt;/script&gt; [label](javascript:alert(1))</p></div>');
  assert.equal(render('# before\u2028after'), '<div class="md ds-md"><p># before\u2028after</p></div>');
});

test('renderer draws tables, quotes, rules, italics, minor headings and the first number of a list', () => {
  const render = (source: string) => renderToStaticMarkup(React.createElement(I18nProvider, null, React.createElement(Markdown, { text: source })));
  assert.equal(render('| a | b |\n|:-|-:|\n| *x* | **`y`** |'),
    '<div class="md ds-md"><div class="ds-wide-tbl"><div class="md-table ds-tbl-box"><table class="ds-tbl"><thead><tr><th style="text-align:left">a</th><th style="text-align:right">b</th></tr></thead>'
    + '<tbody><tr><td style="text-align:left"><em>x</em></td><td style="text-align:right"><strong><code>y</code></strong></td></tr></tbody></table></div></div></div>');
  assert.equal(render('> quote\n\n***\n#### four\n3. three\n   - sub'),
    '<div class="md ds-md"><blockquote><p>quote</p></blockquote><hr/><h6 class="md-minor">four</h6><ol start="3"><li>three<ul><li>sub</li></ul></li></ol></div>');
});

test('standalone frontend exports retain the shared presentation fixture without a parent monorepo', () => {
  const root = mkdtempSync(join(tmpdir(), 'cxt-markdown-fixture-'));
  const fixture = loadMarkdownDisplayFixture();
  try {
    mkdirSync(join(root, 'tests/fixtures'), { recursive: true });
    writeFileSync(join(root, 'tests/fixtures/markdown-display-v1.json'), JSON.stringify(fixture));
    assert.deepEqual(loadMarkdownDisplayFixture(root), fixture);
  } finally { rmSync(root, { recursive: true, force: true }); }
});

test('standalone event and tool display fixtures retain their complete source and expected content', () => {
  const root = mkdtempSync(join(tmpdir(), 'cxt-event-fixture-'));
  try {
    mkdirSync(join(root, 'tests/fixtures'), { recursive: true });
    for (const name of ['event-display-v1', 'tool-display-v1'] as const) {
      const fixture = loadDisplayFixture(name);
      writeFileSync(join(root, `tests/fixtures/${name}.json`), JSON.stringify(fixture));
      assert.deepEqual(loadDisplayFixture(name, root), fixture);
    }
  } finally {
    rmSync(root, { force: true, recursive: true });
  }
});

test('multiple presentation fixture copies cannot silently disagree', () => {
  const root = mkdtempSync(join(tmpdir(), 'cxt-markdown-fixture-drift-'));
  const readerRoot = join(root, 'frontend/web');
  const fixture = loadMarkdownDisplayFixture();
  try {
    mkdirSync(join(root, 'schemas/fixtures'), { recursive: true });
    mkdirSync(join(readerRoot, 'tests/fixtures'), { recursive: true });
    const source = JSON.stringify(fixture);
    writeFileSync(join(root, 'schemas/fixtures/markdown-display-v1.json'), source);
    writeFileSync(join(readerRoot, 'tests/fixtures/markdown-display-v1.json'), source);
    assert.deepEqual(loadMarkdownDisplayFixture(readerRoot), fixture);
    writeFileSync(join(readerRoot, 'tests/fixtures/markdown-display-v1.json'), source + '\n');
    assert.throws(() => loadMarkdownDisplayFixture(readerRoot), /copies disagree/);
  } finally { rmSync(root, { recursive: true, force: true }); }
});

test('long input makes one advancing pass through paragraphs, lists and fenced lines', { timeout: 10_000 }, () => {
  const count = 30_000;
  const lines = Array.from({ length: count }, (_, index) => `# before\u2028after ${index}`).join('\n');
  assert.deepEqual(parseMarkdownPresentation(lines), [{ type: 'paragraph', children: [text(lines)] }]);
  const items = Array.from({ length: count }, (_, index) => `- item ${index}`).join('\n');
  const list = parseMarkdownPresentation(items);
  assert.equal(list.length, 1);
  assert.equal(list[0].type, 'list');
  if (list[0].type !== 'list') assert.fail('long list must remain one list');
  assert.equal(list[0].items.length, count);
  assert.deepEqual(list[0].items[count - 1], { children: [text(`item ${count - 1}`)] });
  assert.deepEqual(parseMarkdownPresentation(`\`\`\`\n${lines}\n\`\`\``), [{ type: 'pre', text: lines }]);
});

test('long unmatched inline delimiters and URL suffixes are bounded linear scans', { timeout: 10_000 }, () => {
  for (const content of [
    '['.repeat(128 * 1024), '`'.repeat(128 * 1024), '*'.repeat(128 * 1024), '_'.repeat(128 * 1024),
    '[label](https://'.repeat(10_000), '**missing* '.repeat(16_384), 'a_b '.repeat(32_768),
  ]) {
    const source = `prefix ${content} suffix`;
    const blocks = parseMarkdownPresentation(source);
    assert.equal(blocks.length, 1);
    if (blocks[0].type !== 'paragraph') assert.fail('a line of inline text stays one paragraph');
    assert.equal(blocks[0].children.length < 100_000, true);
  }
  // A long nesting of quotes and lists stops nesting and keeps its text.
  const deep = Array.from({ length: 2_000 }, (_, index) => `${'  '.repeat(index)}- level ${index}`).join('\n');
  assert.equal(plain(parseMarkdownPresentation(deep)).includes('level 1999'), true);
  assert.equal(plain(parseMarkdownPresentation('>'.repeat(50_000) + ' end')).includes('end'), true);
});
