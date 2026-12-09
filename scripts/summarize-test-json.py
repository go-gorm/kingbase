#!/usr/bin/env python3
"""Validate a complete Go JSON event stream before reporting test outcomes."""
import json
import os
from pathlib import Path
import sys


def summarize(lines, required_packages=(), output=None):
    outcomes, all_tests, active_tests, packages = {}, {}, set(), {}
    failures, errors, skips = set(), [], []
    for line in lines:
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            errors.append("invalid Go JSON event")
            continue
        if not isinstance(event, dict):
            errors.append("Go JSON event must be an object")
            continue
        if output and "Output" in event:
            output.write(event["Output"])
        action, name, package = event.get("Action"), event.get("Test"), event.get("Package")
        if action == "start":
            if not package or package in packages:
                errors.append("missing or duplicate package start: " + str(package))
            else:
                packages[package] = "running"
        elif action == "run" and name:
            key = (package, name)
            if packages.get(package) != "running" or key in active_tests or key in all_tests:
                errors.append("invalid or duplicate test start: " + str(key))
            if "/" in name and (package, name.split("/", 1)[0]) not in active_tests:
                errors.append("child started without running root: " + str(key))
            active_tests.add(key)
        elif action in ("pass", "fail", "skip"):
            if name:
                key = (package, name)
                if key not in active_tests or key in all_tests or packages.get(package) != "running":
                    errors.append("orphan or duplicate test result: " + str(key))
                active_tests.discard(key)
                all_tests[key] = action
                if "/" not in name:
                    outcomes[str(package) + "/" + name] = action
                elif action == "skip":
                    skips.append(str(package) + "/" + name)
            else:
                if not package or (packages.get(package) != "running" and action != "fail"):
                    errors.append("orphan package result: " + str(package))
                if packages.get(package) in ("pass", "fail", "skip"):
                    errors.append("duplicate package result: " + str(package))
                packages[package] = action
                if action == "fail":
                    failures.add(package)
    if active_tests:
        errors.append("unfinished tests: " + repr(sorted(active_tests)))
    if any(action == "running" for action in packages.values()):
        errors.append("unfinished package stream")
    for package, action in packages.items():
        if action == "skip" and any(pkg == package for pkg, _ in all_tests):
            errors.append("skipped package contains test results: " + str(package))
    for (package, name), action in all_tests.items():
        if action == "fail":
            failures.add(package)
            if packages.get(package) != "fail":
                errors.append("failed test inside a passing package: " + str((package, name)))
            parts = name.split("/")
            for index in range(1, len(parts)):
                parent = (package, "/".join(parts[:index]))
                # A single t.Run name may itself contain slashes. Those
                # display-name prefixes are not necessarily separate tests.
                if (index == 1 or parent in all_tests) and all_tests.get(parent) != "fail":
                    errors.append("failed child without failed parent: " + str((package, name)))
    if not any(action in ("pass", "fail") for action in outcomes.values()):
        errors.append("No non-skipped top-level tests; empty or all-skipped run")
    for package in required_packages:
        if not any(pkg == package and "/" not in test and action in ("pass", "fail")
                   for (pkg, test), action in all_tests.items()):
            errors.append("required package executed no tests: " + package)
    counts = {action: sum(value == action for value in outcomes.values()) for action in ("pass", "fail", "skip")}
    return dict(top_level=counts, outcomes=outcomes, subtest_skips=skips,
                failed_packages=sorted(failures), packages=packages,
                validation_errors=errors, stream_valid=not errors)


def main():
    required = [value for value in os.environ.get("KINGBASE_TEST_REQUIRE_PACKAGE", "").split(",") if value]
    summary = summarize(sys.stdin, required, sys.stdout)
    if os.environ.get("KINGBASE_TEST_SUMMARY"):
        Path(os.environ["KINGBASE_TEST_SUMMARY"]).write_text(json.dumps(summary, indent=2, ensure_ascii=False) + "\n")
    counts = summary["top_level"]
    label = "Verified" if summary["stream_valid"] else "INVALID"
    print(label + " test outcomes: pass={pass} fail={fail} skip={skip}; skipped subtests={subtests}".format(
        **counts, subtests=len(summary["subtest_skips"])))
    for message in summary["validation_errors"]:
        sys.stderr.write(message + "\n")
    if not summary["stream_valid"]:
        return 2
    return 1 if summary["failed_packages"] or counts["fail"] else 0


if __name__ == "__main__":
    sys.exit(main())
