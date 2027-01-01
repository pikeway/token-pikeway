#!/usr/bin/env python3
"""Check the ledgers of reviewed upstream commits in docs/pikeway, one per upstream."""
import argparse
from collections import Counter
import hashlib
from pathlib import Path
import re
import subprocess
import sys

# check_upstream_ledger.py is a Pikeway addition. Without options it checks the
# ledgers' form, that every commit of ours is on this branch (skipped in a
# shallow clone) and that the frozen files in docs/pikeway/archive are unchanged.
#   --source NAME=PATH[@REF]  also compare its ledger with a clone of that upstream,
#                       whose newest commit is REF (default origin/main)
#   --deployed SHA      also list ported rows that this deployed commit lacks
#   --freeze            rewrite the checksums of the archive

ROOT = Path(__file__).resolve().parent.parent
DOCS = ROOT / 'docs' / 'pikeway'
ARCHIVE = DOCS / 'archive'
LEDGERS = {'sub2api': 'upstream-ledger.tsv', 'cliproxyapi': 'cliproxyapi-ledger.tsv',
           'tokenrouter': 'tokenrouter-ledger.tsv', 'magpie': 'magpie-ledger.tsv'}
COLUMNS = ['source', 'commit', 'date', 'subject', 'source_pr', 'type', 'status', 'owner', 'our_commit', 'pr',
           'check', 'remaining', 'refusal', 'note']
TYPES = {'fix', 'feature', 'perf', 'security', 'misc', 'merge', 'other'}
STATUSES = {'new', 'todo', 'doing', 'ported', 'have', 'skip', 'deferred', 'refused'}
CHECKS = {'-', 'record', 'static', 'pending', 'local', 'live'}
SHA = re.compile(r'[0-9a-f]{9,40}')


def read(path):
    """Return the header and the rows of a tab separated file without quoting."""
    lines = path.read_text(encoding='utf-8').splitlines()
    return lines[0].split('\t'), [line.split('\t') for line in lines[1:]]


def git(path, *args):
    """Return git's output in the repository at path."""
    return subprocess.run(['git', '-C', str(path), *args], check=True, capture_output=True, text=True).stdout


def check_rows(name, header, rows, sources, seen):
    """Return the form errors of the ledger file name and add its commits to seen, which all files share."""
    if header != COLUMNS:
        return [f'{name}: columns must be {COLUMNS}']
    errors = []
    for number, cells in enumerate(rows, 2):
        if len(cells) != len(COLUMNS) or any(not cell.strip() for cell in cells):
            errors.append(f'{name} line {number}: needs {len(COLUMNS)} filled cells, use - for none')
            continue
        row = dict(zip(COLUMNS, cells))
        key = (row['source'], row['commit'])

        def need(ok, text):
            if not ok:
                errors.append(f"{name} line {number} {row['commit']}: {text}")

        need(key not in seen, 'listed twice')
        seen.add(key)
        need(row['source'] in sources, f"unknown source {row['source']}")
        need(LEDGERS.get(row['source'], name) == name, f"belongs in {LEDGERS.get(row['source'])}")
        need(row['type'] in TYPES, f"unknown type {row['type']}")
        need(row['status'] in STATUSES, f"unknown status {row['status']}")
        need(row['check'] in CHECKS, f"unknown check {row['check']}")
        need(re.fullmatch(r'[0-9a-f]{10}|cap-\d+', row['commit']), 'commit must have 10 hex digits')
        need(row['our_commit'] == '-' or all(SHA.fullmatch(c) for c in row['our_commit'].split(',')),
             'our_commit must be comma separated commits')
        if row['status'] == 'ported':
            need(row['our_commit'] != '-' or row['pr'] != '-', 'ported needs our_commit or pr')
            need(row['check'] != '-', 'ported needs check')
        if row['status'] in ('todo', 'doing', 'deferred'):
            need(row['remaining'] != '-', f"{row['status']} needs remaining")
        if row['status'] == 'doing':
            need(row['owner'] != '-', 'doing needs owner')
        if row['status'] == 'refused':
            need(row['refusal'] != '-', 'refused needs refusal')
        if row['status'] in ('skip', 'have', 'deferred', 'refused'):
            need(row['note'] != '-', f"{row['status']} needs note")
    return errors


def missing_commits(commits, head):
    """Return the commits that are not in the history of head."""
    history = git(ROOT, 'rev-list', head).split()
    known = {commit[:9] for commit in history}
    return sorted(commit for commit in commits if commit[:9] not in known)


def check_source(path, ref, source, rows):
    """Require a row for every upstream commit from base to the reviewed one; older commits may have one."""
    span = f"{source['base']}..{source['reviewed_to']}"
    expected = {sha[:10] for sha in git(path, 'rev-list', '--no-merges', span).split()}
    allowed = {sha[:10] for sha in git(path, 'rev-list', source['reviewed_to']).split()}
    listed = {row['commit'] for row in rows if row['source'] == source['source'] and not row['commit'].startswith('cap-')}
    errors = [f"{source['source']}: {sha} is missing in the ledger" for sha in sorted(expected - listed)]
    errors += [f"{source['source']}: {sha} is not in the history of {source['reviewed_to']}" for sha in sorted(listed - allowed)]
    newer = git(path, 'rev-list', '--count', '--no-merges', source['reviewed_to'] + '..' + ref).strip()
    print(f"{source['source']}: {newer} newer commits to review")
    return errors


def archive_sums():
    """Return the checksum lines of the archived files."""
    files = sorted(p for p in ARCHIVE.iterdir() if p.name != 'SHA256SUMS')
    return [f'{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}' for p in files]


def main():
    """Run the checks and return the exit status."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source', action='append', default=[], metavar='NAME=PATH[@REF]')
    parser.add_argument('--deployed', metavar='SHA')
    parser.add_argument('--freeze', action='store_true')
    args = parser.parse_args()
    sums = ARCHIVE / 'SHA256SUMS'
    if args.freeze:
        sums.write_text('\n'.join(archive_sums()) + '\n', encoding='utf-8')
    header, sources = read(DOCS / 'upstream-sources.tsv')
    sources = {cells[0]: dict(zip(header, cells)) for cells in sources}
    errors, rows, seen = [], [], set()
    for name in LEDGERS.values():
        header, cells = read(DOCS / name)
        errors += check_rows(name, header, cells, sources, seen)
        rows += [dict(zip(COLUMNS, row)) for row in cells]
    if archive_sums() != sums.read_text(encoding='utf-8').splitlines():
        errors.append('docs/pikeway/archive is frozen: record results in the live ledgers')
    if not errors:
        ours = {c for row in rows if row['our_commit'] != '-' for c in row['our_commit'].split(',')}
        if git(ROOT, 'rev-parse', '--is-shallow-repository').strip() == 'false':
            errors += [f'our_commit {c} is not on this branch' for c in missing_commits(ours, 'HEAD')]
        for item in args.source:
            name, path = item.split('=', 1)
            path, _, ref = path.partition('@')
            errors += check_source(path, ref or 'origin/main', sources[name], rows)
        if args.deployed:
            absent = set(missing_commits(ours, args.deployed))
            for row in rows:
                late = absent.intersection(row['our_commit'].split(','))
                if row['status'] == 'ported' and late:
                    print(f"not deployed: {row['source']} {row['commit']} {','.join(sorted(late))} {row['subject']}")
        for source in LEDGERS:
            counts = Counter(row['status'] for row in rows if row['source'] == source)
            print(f'{source}: ' + ', '.join(f'{status} {count}' for status, count in counts.most_common()))
    for error in errors[:50]:
        print(error, file=sys.stderr)
    if errors:
        print(f'{len(errors)} errors', file=sys.stderr)
    return 1 if errors else 0


if __name__ == '__main__':
    sys.exit(main())
