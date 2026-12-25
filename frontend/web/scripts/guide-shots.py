#!/usr/bin/env python3
"""Puts the pictures of the guide into the app: `npm run guide:shots` takes them, and this makes them small.

Reads test-results/guide-pictures/<language>/<name>-<light|dark>-<phone|wide>.png and writes the same names as WebP
to src/assets/guide/<language>, with <language>.json beside them: how large each picture is on the page. A picture of
the app has few colours, so the 96 most frequent of them and no loss after that make a smaller and sharper file than a lossy one.

Needs Pillow (pip install pillow).
"""
import json
from concurrent.futures import ProcessPoolExecutor
from pathlib import Path

from PIL import Image

WEB = Path(__file__).resolve().parent.parent
TAKEN = WEB / 'test-results/guide-pictures'
KEPT = WEB / 'src/assets/guide'


def few_colours(image: Image.Image) -> Image.Image:
    """The picture in its most frequent colours, so that a small mark in a colour of its own keeps it."""
    frequent = sorted(image.getcolors(image.width * image.height), reverse=True)[:96]
    palette = Image.new('P', (1, 1))
    palette.putpalette([part for _, colour in frequent for part in colour])
    return image.quantize(palette=palette, dither=Image.Dither.NONE).convert('RGB')


def keep(picture: Path, small: Path) -> tuple[list[int], int]:
    """Writes one picture as WebP, and tells how large it is on the page and how many bytes it takes."""
    image = Image.open(picture).convert('RGB')
    few_colours(image).save(small, 'WEBP', lossless=True, quality=100, method=6)
    return [round(side / 2) for side in image.size], small.stat().st_size


def main() -> None:
    total = 0
    with ProcessPoolExecutor() as pool:
        for folder in sorted(path for path in TAKEN.iterdir() if path.is_dir()):
            kept = KEPT / folder.name
            kept.mkdir(parents=True, exist_ok=True)
            pictures = sorted(folder.glob('*.png'))
            small = [kept / f'{picture.stem}.webp' for picture in pictures]
            sizes: dict[str, dict[str, list[int]]] = {}
            for picture, (size, taken) in zip(pictures, pool.map(keep, pictures, small)):
                name, _, width = picture.stem.rsplit('-', 2)
                if sizes.setdefault(name, {}).setdefault(width, size) != size:
                    raise SystemExit(f'{folder.name}/{name}: the light and the dark picture differ in size')
                total += taken
            for old in set(kept.glob('*.webp')) - set(small):
                old.unlink()
            (KEPT / f'{folder.name}.json').write_text(json.dumps(sizes, indent=1) + '\n')
            print(f'{folder.name}: {len(pictures)} pictures', flush=True)
    print(f'{total / 1024:.0f} KiB in all')


if __name__ == '__main__':
    main()
