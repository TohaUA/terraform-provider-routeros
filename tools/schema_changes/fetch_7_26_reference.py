"""Fetch a candidate inventory for review. Never overwrite the pinned file.

python3 fetch_7_26_reference.py --cache /tmp/ros726 > /tmp/candidate.json
Repeat with --offline to reproduce it from the same bytes. Use a fresh cache
for each review. Owner decisions and device observations come from the seed,
never from HTML. New paths must be assigned before pinning the candidate.
"""
import argparse
import hashlib
import json
import re
from concurrent.futures import ThreadPoolExecutor
from html.parser import HTMLParser
from pathlib import Path
from urllib.request import urlopen

SOURCE = "https://manual.mikrotik.com/cli-compare.json"
TLS = ("ip/service", "interface/ovpn-client", "interface/ovpn-server/server",
       "interface/sstp-client", "interface/sstp-server/server")
EXTRAS = {**dict.fromkeys(TLS, "tls-version"), "certificate": "key-size",
          "interface/bridge": "mlag-lacp-fallback"}
PLAIN_ENUM = r"(?:alt \{ [\w.-]+: )?enum \((?:[^()]|\([^()]*\))+\)(?: \{[^{}]*\})?(?: \})?"


class Tables(HTMLParser):
    """Docusaurus omits closing td/tr tags. The first cell ID is the wire name."""

    def __init__(self):
        super().__init__()
        self.rows = []
        self.header = self.wire = None
        self.cells = []

    def finish(self):
        if self.wire:
            _, kind, description = (" ".join(cell.split()) for cell in self.cells)
            self.rows.append((self.header, self.wire, kind, description))
        self.cells = []
        self.wire = None

    def handle_starttag(self, tag, attrs):
        if tag == "tr":
            self.finish()
        elif tag in ("th", "td"):
            if not self.cells and tag == "td":
                self.wire = dict(attrs)["id"]
            self.cells.append("")
        elif self.cells and tag in ("br", "li", "p"):
            self.cells[-1] += " "

    def handle_data(self, data):
        if self.cells:
            self.cells[-1] += data
            if not self.wire:
                self.header = self.cells[0]

    def handle_endtag(self, tag):
        if tag == "table":
            self.finish()


def field(wire, kind, description, readonly):
    # Keep the complete type expression, including numeric mappings and unions.
    result = dict(wire=wire, type=kind, readonly=readonly)
    # An enum is the full value set only when it is the whole type. Unions with
    # ubit or num arms, lists and composites accept more than the enum lists.
    options = re.findall(r"\benum \(((?:[^()]|\([^()]*\))+)\)", kind)
    if options and re.fullmatch(PLAIN_ENUM, kind.strip()):
        result["enum"] = [v.strip() for group in options for v in group.split("|")]
    default = re.search(r"Default: (.+?)(?:\.(?: |$)|;| \(|$)|, default (\S+)|([\w.-]+) \(default\)", description)
    if default:
        value = next(value for value in default.groups() if value)
        # A default with spaces is prose from the manual, not a wire value.
        if " " not in value:
            result["default"] = value
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cache", type=Path, required=True)
    parser.add_argument("--offline", action="store_true")
    parser.add_argument("--seed", type=Path, default=Path(__file__).with_name("routeros-7.26-api.json"))
    args = parser.parse_args()
    args.cache.mkdir(parents=True, exist_ok=True)
    seed = json.loads(args.seed.read_bytes())

    def fetch(url, name):
        dest = args.cache / name
        if not args.offline:
            with urlopen(url, timeout=45) as response:
                dest.write_bytes(response.read())
        return dest.read_bytes()

    comparison = fetch(SOURCE, "cli-compare.json")
    delta = json.loads(comparison)["pairs"]["7.25->7.26"]
    changes = {c["path"]: c for c in delta["changedCommands"]}
    paths = set(changes).union(delta["addedCommands"], delta["removedCommands"], EXTRAS)

    def page(path, version, keys=None):
        prefix = "7.25/" if version == "7.25" else ""
        url = f"https://manual.mikrotik.com/docs/{prefix}cli-reference/{path}/"
        raw = fetch(url, version + "__" + path.replace("/", "__") + ".html")
        if f"docs-version-{version}".encode() not in raw or url.encode() not in raw:
            raise ValueError(f"Unexpected version or path for {url}")
        tables = Tables()
        tables.feed(raw.decode())
        flags, fields = {}, []
        for header, wire, kind, description in tables.rows:
            if header == "Flag":
                flags[wire] = kind
            elif header not in ("Argument", "Read-only Argument"):
                raise ValueError(f"Unknown table {header} at {url}")
            elif keys is None or wire in keys:
                fields.append(field(wire, kind, description, header == "Read-only Argument"))
        if keys and (missing := keys.difference(f["wire"] for f in fields)):
            raise ValueError(f"Missing {missing} at {url}")
        return dict(url=url, sha256=hashlib.sha256(raw).hexdigest(), flags=flags, fields=fields)

    def menu(path):
        previous = seed["menus"].get(path, {"owner": "", "handling": "inspect", "status": "pending"})
        record = {k: v for k, v in previous.items() if k not in ("fields", "flags", "url", "sha256", "baseline")}
        if path in delta["removedCommands"]:
            record["baseline"] = page(path, "7.25")
        elif path in delta["addedCommands"]:
            record.update(page(path, "7.26"))
        else:
            change = changes.get(path)
            keys = set(change["added"]["params"]) if change else set()
            if path in EXTRAS:
                keys.add(EXTRAS[path])
            record.update(page(path, "7.26", keys))
            if change and change["removed"]["params"]:
                record["baseline"] = page(path, "7.25", set(change["removed"]["params"]))
        return path, record

    with ThreadPoolExecutor(max_workers=6) as pool:
        menus = dict(pool.map(menu, sorted(paths)))
    print(json.dumps(dict(version="7.26", baseline="7.25", source=SOURCE,
                          sha256=hashlib.sha256(comparison).hexdigest(), delta=delta,
                          menus=menus, observations=seed["observations"]), indent=2))


if __name__ == "__main__":
    main()
