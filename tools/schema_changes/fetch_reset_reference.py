"""Collect what MikroTik documents about unset arguments and defaults, for review.

python3 fetch_reset_reference.py --cache /tmp/ros-resets > /tmp/candidate.json
Repeat with --offline to reproduce it from the same bytes. The reviewed result is
routeros/reset_reference.json. --hashes writes the SHA-256 value of each page to
a file; the reviewed one is reset_reference_sha256.json beside this script.

The menus are those of the reviewed result. Name a new one with --menu /ip/example.

The reference says "( unset )" beside the name of an argument, and "Default: X." or
"X (default)" in its description. Only these forms count. A default that is prose,
that depends on something, that does not fit the type, or that differs between the
two versions is left out: the provider then says that it cannot reset the attribute.
"""
import argparse
import hashlib
import json
import re
from concurrent.futures import ThreadPoolExecutor
from html.parser import HTMLParser
from pathlib import Path
from urllib.request import urlopen

# The descriptions of 7.25 are often empty where those of 7.26 name the default.
VERSIONS = {"7.25": "7.25/", "7.26": ""}
TIME = r"(\d+(ms|us|[smhdw]))+"


class Arguments(HTMLParser):
    """Docusaurus omits closing td/tr tags. The first cell ID is the wire name."""

    def __init__(self):
        super().__init__()
        self.rows = []
        self.header = self.wire = None
        self.cells = []

    def finish(self):
        if self.wire and self.header == "Argument" and len(self.cells) == 3:
            self.rows.append((self.wire, *(" ".join(cell.split()) for cell in self.cells)))
        self.cells = []
        self.wire = None

    def handle_starttag(self, tag, attrs):
        if tag == "tr":
            self.finish()
        elif tag in ("th", "td"):
            if not self.cells and tag == "td":
                self.wire = dict(attrs).get("id")
            self.cells.append("")
        elif self.cells and tag in ("br", "li", "p", "ul"):
            self.cells[-1] += " "

    def handle_data(self, data):
        if self.cells:
            self.cells[-1] += data
            if not self.wire:
                self.header = self.cells[0]

    def handle_endtag(self, tag):
        if tag == "table":
            self.finish()


def fits(value, kind):
    options = [o.strip() for group in re.findall(r"\benum \(([^()]*)\)", kind) for o in group.split("|") if o.strip()]
    options += re.findall(r"([\w.-]+):-?\w+", kind) if "{" in kind else []
    if value in options:
        return True
    if value == "":
        return kind == "string" or kind.startswith(("object", "multi"))
    if kind.startswith("enum (") and options:
        return False
    if value == "none" and kind.startswith(("multi", "macAddr", "ip")):
        return False  # prose for an empty value
    if kind == "bool":
        return value in ("yes", "no")
    if kind.startswith("num"):
        return bool(re.fullmatch(r"\d+|0x[0-9a-fA-F]+", value))
    if kind.startswith("time"):
        return bool(re.fullmatch(TIME, value))
    return True


def default(kind, description):
    stated = re.findall(r"\bDefault: ", description)
    marked = re.findall(r"(\S+) \(default\)", description)
    if len(stated) + len(marked) != 1 or re.search(r"(?i)default[^.]*\bdepend|\bdepend[^.]*default", description):
        return None
    if marked:
        value = marked[0]
    elif match := re.search(r"\bDefault: (\S+?)(?:\.(?=\s|$)|$)", description):
        value = match[1]
    else:
        return None
    if value.lower() == "empty":
        value = ""
    if value == "unset":
        return value
    if re.search(r"[\\$<>\"']", value) or not fits(value, kind):
        return None
    return value


def facts(raw):
    """Return the mark or the default of each argument. A repeated row has to say the same."""
    parser = Arguments()
    parser.feed(raw.decode())
    found = {}
    for wire, name, kind, description in parser.rows:
        value = "unset" if re.search(r"\( ?unset\b", name) else default(kind, description)
        fact = ("unset",) if value == "unset" else ("default", value)
        found.setdefault(wire, set()).add(fact)
    return {wire: next(iter(all_)) if len(all_) == 1 else ("default", None) for wire, all_ in found.items()}


def merge(old, new):
    unset, defaults = [], {}
    for wire in sorted(old.keys() | new.keys()):
        known = {f for f in (old.get(wire), new.get(wire)) if f and f != ("default", None)}
        if len(known) != 1:
            continue
        fact = known.pop()
        if fact[0] == "unset":
            # A mark in one version only is a change of the menu, not a missing description.
            if old.get(wire, fact) == new.get(wire, fact):
                unset.append(wire)
        else:
            defaults[wire] = fact[1]
    return unset, defaults


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--cache", type=Path, required=True)
    parser.add_argument("--offline", action="store_true")
    parser.add_argument("--hashes", type=Path)
    parser.add_argument("--menu", action="append", default=[])
    parser.add_argument("--seed", type=Path, default=Path(__file__).parents[2] / "routeros" / "reset_reference.json")
    args = parser.parse_args()
    args.cache.mkdir(parents=True, exist_ok=True)
    paths = sorted({*json.loads(args.seed.read_bytes())["menus"], *args.menu})

    def menu(path):
        pages, hashes = [], {}
        for version, prefix in VERSIONS.items():
            url = f"https://manual.mikrotik.com/docs/{prefix}cli-reference{path}/"
            file = args.cache / (version + path.replace("/", "__") + ".html")
            if not args.offline:
                with urlopen(url, timeout=45) as response:
                    file.write_bytes(response.read())
            raw = file.read_bytes()
            if f"docs-version-{version}".encode() not in raw or url.encode() not in raw:
                raise ValueError(f"Unexpected version or path for {url}")
            pages.append(facts(raw))
            hashes[version] = hashlib.sha256(raw).hexdigest()
        unset, defaults = merge(*pages)
        if path != "/system/identity":
            defaults.pop("name", None)  # it is given to a new entry, and says nothing about an existing one
        return path, hashes, dict(unset=unset, defaults=defaults)

    with ThreadPoolExecutor(max_workers=6) as pool:
        results = list(pool.map(menu, paths))
    if args.hashes:
        args.hashes.write_text(json.dumps({path: hashes for path, hashes, _ in results}, indent=1) + "\n")
    menus = {path: facts_ for path, _, facts_ in results}
    print(json.dumps(dict(source="https://manual.mikrotik.com/docs/cli-reference/", versions=list(VERSIONS),
                          menus=menus), indent=1))


if __name__ == "__main__":
    main()
