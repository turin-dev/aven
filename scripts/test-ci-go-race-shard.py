#!/usr/bin/env python3
"""Check that timing-based sharding never omits or duplicates tests."""
from pathlib import Path
import runpy
import unittest

partition = runpy.run_path(str(Path(__file__).with_name("ci-go-race-shard.py")))["partition"]


class ShardTests(unittest.TestCase):
    def test_every_discovered_test_is_assigned_once(self):
        names = ["Test" + str(i) for i in range(103)] + ["ExampleX", "FuzzX"]
        for count in (1, 3, 4, 14, 120):
            shards = [partition(names, i, count, {"Test1": 30}) for i in range(count)]
            self.assertEqual(sorted(sum(shards, [])), sorted(names))

    def test_balances_expensive_tests(self):
        names = ["TestA", "TestB", "TestC", "TestD"]
        weights = {"TestA": 10, "TestB": 9, "TestC": 1, "TestD": 1}
        loads = [sum(weights[n] for n in partition(names, i, 2, weights)) for i in range(2)]
        self.assertLessEqual(abs(loads[0] - loads[1]), 1)

    def test_is_deterministic_for_unsorted_input(self):
        names = ["TestB", "TestC", "TestA"]
        self.assertEqual(partition(names, 0, 2), partition(names[::-1], 0, 2))


if __name__ == "__main__":
    unittest.main()
