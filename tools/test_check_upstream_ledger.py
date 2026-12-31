"""Tests for the form checks of the Pikeway ledger of upstream commits."""
import unittest

import check_upstream_ledger as ledger

# test_check_upstream_ledger.py is a Pikeway addition.

SOURCES = {'sub2api': {}}


def errors(**changes):
    """Return the errors of one valid row after changes."""
    row = dict.fromkeys(ledger.COLUMNS, '-')
    row.update(source='sub2api', commit='0123456789', date='2026-12-31', subject='fix: x', type='fix',
               status='ported', our_commit='abcdef0123', check='local')
    row.update(changes)
    return ledger.check_rows(ledger.COLUMNS, [list(row.values())], SOURCES)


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
        row = ['sub2api', '0123456789', '2026-12-31', 'x', '-', 'fix', 'skip', '-', '-', '-', '-', '-', '-', 'x']
        self.assertEqual(len(ledger.check_rows(ledger.COLUMNS, [row, row], SOURCES)), 1)


if __name__ == '__main__':
    unittest.main()
