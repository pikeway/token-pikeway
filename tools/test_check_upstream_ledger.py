"""Tests for the form checks of the Pikeway ledgers of upstream commits."""
import contextlib
import io
import subprocess
import tempfile
import unittest

import check_upstream_ledger as ledger

# test_check_upstream_ledger.py is a Pikeway addition.

SOURCES = {'sub2api': {}, 'cliproxyapi': {}, 'tokenrouter': {}, 'magpie': {}}


def errors(name='upstream-ledger.tsv', seen=None, **changes):
    """Return the errors of one valid row in the file name after changes."""
    row = dict.fromkeys(ledger.COLUMNS, '-')
    row.update(source='sub2api', commit='0123456789', date='2026-12-31', subject='fix: x', type='fix',
               status='ported', our_commit='abcdef0123', check='local')
    row.update(changes)
    return ledger.check_rows(name, ledger.COLUMNS, [list(row.values())], SOURCES, set() if seen is None else seen)


class CheckRowsTest(unittest.TestCase):
    """CheckRowsTest covers the rules that depend on the status."""

    def test_valid(self):
        self.assertEqual(errors(), [])
        self.assertEqual(errors(refusal='拒绝过，后来合入'), [])

    def test_rejects_incomplete_rows(self):
        for changes in (dict(our_commit='-'), dict(check='-'), dict(status='todo'), dict(status='refused', note='x'),
                        dict(status='doing', remaining='x'), dict(status='skip'), dict(status='done'),
                        dict(source='other'), dict(commit='012345'), dict(subject='')):
            with self.subTest(changes):
                self.assertEqual(len(errors(**changes)), 1)

    def test_rejects_duplicates(self):
        seen = set()
        self.assertEqual(errors(seen=seen), [])
        self.assertEqual(len(errors(seen=seen)), 1)

    def test_one_file_per_source(self):
        self.assertEqual(errors('cliproxyapi-ledger.tsv', source='cliproxyapi'), [])
        self.assertEqual(errors('tokenrouter-ledger.tsv', source='tokenrouter'), [])
        self.assertEqual(errors('magpie-ledger.tsv', source='magpie', commit='cap-01'), [])
        self.assertIn('belongs in cliproxyapi-ledger.tsv', errors(source='cliproxyapi')[0])
        seen = set()
        self.assertEqual(errors(seen=seen), [])
        self.assertEqual(len(errors('cliproxyapi-ledger.tsv', seen=seen)), 2)


class CheckSourceTest(unittest.TestCase):
    """CheckSourceTest covers which upstream commits must and may have a row."""

    def test_range(self):
        with tempfile.TemporaryDirectory() as path:
            def git(*args):
                command = ['git', '-C', path, '-c', 'user.name=t', '-c', 'user.email=t@example.invalid', *args]
                return subprocess.run(command, check=True, capture_output=True, text=True).stdout.strip()

            git('init', '-q')
            shas = []
            for name in ('older', 'base', 'reviewed', 'newer'):
                git('commit', '-q', '--allow-empty', '-m', name)
                shas.append(git('rev-parse', 'HEAD'))
            older, base, reviewed, newer = shas
            source = {'source': 'cliproxyapi', 'base': base, 'reviewed_to': reviewed}

            def check(*listed):
                rows = [{'source': 'cliproxyapi', 'commit': sha[:10]} for sha in listed]
                with contextlib.redirect_stdout(io.StringIO()):
                    return ledger.check_source(path, 'HEAD', source, rows)

            self.assertEqual(check(reviewed), [])
            self.assertEqual(check(older, base, reviewed), [])
            self.assertIn('missing', check(older, base)[0])
            self.assertIn('not in the history', check(reviewed, newer)[0])


if __name__ == '__main__':
    unittest.main()
