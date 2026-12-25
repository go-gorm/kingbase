#!/usr/bin/env python3
"""Result-gate regressions: a valid stream and incomplete/invalid variants."""
import importlib.util
import json
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location("summary", Path(__file__).with_name("summarize-test-json.py"))
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


def event(action, test=None, package="gorm.io/gorm/tests"):
    row = dict(Action=action, Package=package)
    if test:
        row["Test"] = test
    return row


class ResultGateTests(unittest.TestCase):
    def evaluate(self, events, required=()):
        return module.summarize([json.dumps(row) for row in events], required)

    def valid(self):
        return [event("start"), event("run", "TestOne"), event("pass", "TestOne"), event("pass")]

    def test_complete_pass(self):
        result = self.evaluate(self.valid(), ["gorm.io/gorm/tests"])
        self.assertTrue(result["stream_valid"])
        self.assertEqual(result["top_level"], {"pass": 1, "fail": 0, "skip": 0})

    def test_complete_failure(self):
        result = self.evaluate([event("start"), event("run", "TestOne"), event("fail", "TestOne"), event("fail")])
        self.assertTrue(result["stream_valid"])
        self.assertEqual(result["top_level"]["fail"], 1)

    def test_complete_skip_among_passes(self):
        events = self.valid()[:-1] + [event("run", "TestSkipped"), event("skip", "TestSkipped"), event("pass")]
        self.assertTrue(self.evaluate(events)["stream_valid"])

    def test_reject_incomplete_and_orphan_results(self):
        for events in [[], self.valid()[:-1], self.valid()[:-1] + [event("run", "TestTwo")],
                       [event("pass", "TestOne"), event("pass")], self.valid() + [event("pass")]]:
            with self.subTest(events=events):
                self.assertFalse(self.evaluate(events)["stream_valid"])

    def test_reject_skips_only(self):
        events = [event("start"), event("run", "TestOne"), event("skip", "TestOne"), event("pass")]
        self.assertFalse(self.evaluate(events)["stream_valid"])

    def test_reject_missing_database_package(self):
        self.assertFalse(self.evaluate(self.valid(), ["missing/database/package"])["stream_valid"])

    def test_reject_hidden_child_failure(self):
        events = [event("start"), event("run", "TestOne"), event("run", "TestOne/child"),
                  event("fail", "TestOne/child"), event("pass", "TestOne"), event("pass")]
        self.assertFalse(self.evaluate(events)["stream_valid"])

    def test_complete_failure_with_slash_in_subtest_name(self):
        events = [event("start"), event("run", "TestOne"), event("run", "TestOne/field/value"),
                  event("fail", "TestOne/field/value"), event("fail", "TestOne"), event("fail")]
        self.assertTrue(self.evaluate(events)["stream_valid"])

    def test_reject_invalid_json(self):
        self.assertFalse(module.summarize(["not JSON\n"])["stream_valid"])

    def test_reject_passing_child_without_running_root(self):
        for child in ["TestMissing/child", "TestOne/child"]:
            with self.subTest(child=child):
                events = self.valid()[:-1] + [event("run", child), event("pass", child), event("pass")]
                self.assertFalse(self.evaluate(events)["stream_valid"])

    def test_reject_package_skip_with_executed_tests(self):
        self.assertFalse(self.evaluate(self.valid()[:-1] + [event("skip")])["stream_valid"])

    def test_empty_package_skip_alongside_executed_package(self):
        events = self.valid() + [event("start", package="empty"), event("skip", package="empty")]
        self.assertTrue(self.evaluate(events)["stream_valid"])

    def test_passing_slash_name_without_intermediate_test(self):
        events = [event("start"), event("run", "TestOne"), event("run", "TestOne/field/value"),
                  event("pass", "TestOne/field/value"), event("pass", "TestOne"), event("pass")]
        self.assertTrue(self.evaluate(events)["stream_valid"])


if __name__ == "__main__":
    unittest.main()
