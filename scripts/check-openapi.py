#!/usr/bin/env python3
"""Fail when schemas/openapi.yaml is not what a strict YAML parser accepts.

The Go tests of the contract read it line by line, so they do not notice text
that needs quotes. A key given twice and a reference to nothing fail too.
"""

from pathlib import Path
import sys

import yaml

SCHEMA = Path(__file__).resolve().parent.parent / "schemas" / "openapi.yaml"


class StrictLoader(yaml.SafeLoader):
    def construct_mapping(self, node, deep=False):
        seen = set()
        for key, _ in node.value:
            if key.value in seen:
                raise yaml.YAMLError(f"the key {key.value!r} is given twice\n{key.start_mark}")
            seen.add(key.value)
        return super().construct_mapping(node, deep)


def references(value):
    if isinstance(value, dict):
        if isinstance(value.get("$ref"), str):
            yield value["$ref"]
        for inner in value.values():
            yield from references(inner)
    elif isinstance(value, list):
        for inner in value:
            yield from references(inner)


def resolves(document, reference):
    if not reference.startswith("#/"):
        return False
    for part in reference[2:].split("/"):
        part = part.replace("~1", "/").replace("~0", "~")
        if not isinstance(document, dict) or part not in document:
            return False
        document = document[part]
    return True


def main():
    path = Path(sys.argv[1]) if len(sys.argv) > 1 else SCHEMA
    try:
        with path.open(encoding="utf-8") as source:
            document = yaml.load(source, StrictLoader)
    except yaml.YAMLError as error:
        print(f"[openapi] not strict YAML: {error}", file=sys.stderr)
        return 1
    if not isinstance(document, dict) or not document.get("paths"):
        print("[openapi] the file names no paths.", file=sys.stderr)
        return 1
    broken = sorted({reference for reference in references(document) if not resolves(document, reference)})
    for reference in broken:
        print(f"[openapi] {reference} leads to nothing.", file=sys.stderr)
    if broken:
        return 1
    print(f"[openapi] strict YAML with {len(document['paths'])} paths, and every reference resolves.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
