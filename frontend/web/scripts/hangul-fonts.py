#!/usr/bin/env python3
"""Cuts the typefaces for what Arimo and Roboto Mono lack: Hangul, and the signs the app draws.

    python3 -m pip install fonttools brotli
    npm pack pretendard@1.3.9 @fontsource/noto-sans-math@5.3.1 @fontsource/noto-sans-symbols-2@5.3.1
    (unpack each into <dir>/pretendard, <dir>/math and <dir>/symbols)
    python3 scripts/hangul-fonts.py <dir>

It writes src/fonts/*.woff2, src/fonts/hangul.css and src/fonts/signs.css. Run it again when many of the app's Korean
texts have changed: a syllable that is new to them is still drawn the same, out of one more file. tests/typefaces.test.ts
says when that is worth it.

The faces carry the names of the design system's typefaces, so every rule that asks for Arimo or Roboto Mono gets the
same Hangul on every device, and not the one the device happens to have. A browser fetches a file only when the page
draws a character of its range. Of two faces that name a character the later one is asked first, so the rare syllables
stand first, under ranges without gaps, and the lists of single syllables stay short.

Pretendard is a reserved font name: a cut of it may not carry it (SIL Open Font License, section 3), so the files name
themselves otherwise. public/font-licenses.txt names the fonts they come from.
"""
import io
import re
import sys
from concurrent.futures import ProcessPoolExecutor
from functools import lru_cache
from pathlib import Path

from fontTools import subset
from fontTools.ttLib import TTFont

WEB = Path(__file__).resolve().parent.parent
OUT = WEB / 'src/fonts'
WEIGHTS = {400: 'Regular', 700: 'Bold'}
FAMILIES = ('Arimo', 'Roboto Mono')
FIRST, LAST = 0xAC00, 0xD7A3
# What stands beside Hangul in Korean text: its own marks, the single letters, and the wide forms.
BESIDE = [*range(0x3000, 0x3040), *range(0x3131, 0x3164), *range(0xFF01, 0xFF5F), 0xFFE6]
SIGNS = {'math': '\u2190\u2192\u2197\u21b3\u21c6\u22ef\u25cf', 'symbols': '\u2318\u2442\u25b8\u25be\u25c8\u2713\u276f'}
COMMON_FILES, RARE_FILES = 8, 8


def in_standard(code):
    """Whether a syllable is one of the 2,350 of KS X 1001, the ones almost all Korean text is made of."""
    try:
        return len(chr(code).encode('euc_kr')) == 2
    except UnicodeEncodeError:
        return False


def by_use(sheet):
    """The syllables, the most used first: Pretendard's own sheet groups them so, its last group being the most used."""
    order = []
    for index, ranges in re.findall(r'/\* \[(\d+)\] \*/.*?font-weight: 400;.*?unicode-range: ([^;]+);', sheet, re.S):
        codes = []
        for part in ranges.split(','):
            low, _, high = part.strip()[2:].partition('-')
            codes += range(int(low, 16), int(high or low, 16) + 1)
        order.append((int(index), codes))
    seen = dict.fromkeys(code for _, codes in sorted(order, reverse=True) for code in codes if FIRST <= code <= LAST)
    return list(seen)


def ranges(codes):
    parts, codes = [], sorted(codes)
    start = last = codes[0]
    for code in [*codes[1:], None]:
        if code is not None and code == last + 1:
            last = code
            continue
        parts.append(f'U+{start:X}' if start == last else f'U+{start:X}-{last:X}')
        start = last = code
    return ', '.join(parts)


@lru_cache
def unpacked(source):
    """A font without its compression: reading that again for every cut takes most of the time."""
    font, plain = TTFont(source), io.BytesIO()
    font.flavor = None
    font.save(plain)
    return plain.getvalue()


def cut(source, codes, target, name):
    font = TTFont(io.BytesIO(unpacked(source)))
    have = set(font.getBestCmap())
    options = subset.Options(layout_features=[], name_IDs=[0, 13, 14], notdef_outline=True, flavor='woff2')
    options.drop_tables += ['GSUB', 'GPOS', 'GDEF', 'BASE', 'vhea', 'vmtx']
    cutter = subset.Subsetter(options)
    cutter.populate(unicodes=codes)
    cutter.subset(font)
    for record, text in ((1, name), (4, name), (6, name.replace(' ', ''))):
        font['name'].setName(text, record, 3, 1, 0x409)
    font.flavor = 'woff2'
    font.save(target)
    return [code for code in codes if code in have]


def face(file, weight, unicode_range):
    return '\n'.join(f"@font-face {{ font-family: '{family}'; font-style: normal; font-weight: {weight}; font-display: swap; "
                     f"src: url('./{file}') format('woff2'); unicode-range: {unicode_range}; }}" for family in FAMILIES)


def main(source):
    OUT.mkdir(exist_ok=True)
    for old in OUT.glob('*.woff2'):
        old.unlink()
    web = source / 'pretendard/package/dist/web/static'
    ours = {ord(c) for name in ('ko.ts', 'ko.legal.ts', 'ko.privacy-2027-01-01.ts', 'ko.trial.ts', 'guide.ko.ts', 'guideList.ko.ts') for c in (WEB / 'src/i18n/locales' / name).read_text() if FIRST <= ord(c) <= LAST}
    standard = [code for code in by_use((web / 'pretendard-dynamic-subset.css').read_text()) if in_standard(code) and code not in ours]
    rare = [code for code in range(FIRST, LAST + 1) if not in_standard(code) and code not in ours]
    step = -(-len(standard) // COMMON_FILES)
    span = -(-(LAST - FIRST + 1) // RARE_FILES)
    parts = []  # name, characters, the range the sheet names
    for number in range(RARE_FILES):
        low, high = FIRST + number * span, min(LAST, FIRST + (number + 1) * span - 1)
        parts.append((f'hangul-rare-{number + 1}', [code for code in rare if low <= code <= high], f'U+{low:X}-{high:X}'))
    for number in reversed(range(COMMON_FILES)):
        codes = standard[number * step:(number + 1) * step]
        parts.append((f'hangul-{number + 1}', codes, ranges(codes)))
    have = set(TTFont(web / 'woff2/Pretendard-Regular.woff2').getBestCmap())
    app = [*sorted(ours), *(code for code in BESIDE if code in have)]
    parts.append(('hangul-app', app, ranges(app)))
    rules = []
    for name, codes, unicode_range in parts:
        rules += [face(f'{name}-{weight}.woff2', weight, unicode_range) for weight in WEIGHTS]
    with ProcessPoolExecutor(3) as pool:
        jobs = [pool.submit(cut, web / f'woff2/Pretendard-{style}.woff2', codes, OUT / f'{name}-{weight}.woff2', 'CXTHub Hangul')
                for weight, style in WEIGHTS.items() for name, codes, _ in parts]
        for job in jobs:
            job.result()
    (OUT / 'hangul.css').write_text('/* Written by scripts/hangul-fonts.py. Hangul in both of the design system\'s typefaces. */\n' + '\n'.join(rules) + '\n')
    rules = []
    files = {'math': 'math/package/files/noto-sans-math-latin-400-normal.woff2', 'symbols': 'symbols/package/files/noto-sans-symbols-2-symbols-400-normal.woff2'}
    for name, signs in SIGNS.items():
        codes = [ord(sign) for sign in signs]
        missing = set(codes) - set(cut(source / files[name], codes, OUT / f'signs-{name}.woff2', f'CXTHub Signs {name}'))
        if missing:
            sys.exit(f'{files[name]} lacks {ranges(missing)}')
        # Small enough for the build to write into the sheet, where the page's content policy would refuse it.
        rules += [face(f'signs-{name}.woff2?no-inline', weight, ranges(codes)) for weight in WEIGHTS]
    (OUT / 'signs.css').write_text('/* Written by scripts/hangul-fonts.py. The signs the app draws, which neither typeface has. */\n' + '\n'.join(rules) + '\n')


if __name__ == '__main__':
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    main(Path(sys.argv[1]))
