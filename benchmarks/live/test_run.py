import json
from types import SimpleNamespace
import unittest

import run


class BenchmarkRunnerTests(unittest.TestCase):
    def test_original_schedule_keeps_the_focused_replay_positions(self):
        args = SimpleNamespace(fixture=None, fixtures=run.FIXTURES, attempts=3,
                               schedule_seed=1729, candidate=None)
        perrin_trials = [(i, fixture, attempt) for i, (name, fixture, attempt)
                         in enumerate(run.trial_schedule(args), 1) if name == "perrin"]
        self.assertEqual(perrin_trials, [
            (4, "cross-file-regression", 1), (9, "cross-file-regression", 3),
            (11, "cross-file-regression", 2), (13, "duplicate-handler", 1),
            (15, "duplicate-handler", 3), (18, "duplicate-handler", 2),
        ])

    def test_pair_arms_share_fixtures_and_alternate_first_position(self):
        args = SimpleNamespace(fixture=None, fixtures={"one": {}, "two": {}}, attempts=2,
                               schedule_seed=1729, candidate="candidate-binary")
        schedule = run.trial_schedule(args)
        self.assertEqual(len(schedule), 8)
        seen = set()
        for i in range(0, len(schedule), 2):
            first, second = schedule[i:i + 2]
            self.assertEqual({first[0], second[0]}, {"perrin", "candidate"})
            self.assertEqual(first[1:], second[1:])
            if i:
                self.assertNotEqual(schedule[i - 2][0], first[0])
            seen.add(first[1:])
        self.assertEqual(seen, {("one", 1), ("one", 2), ("two", 1), ("two", 2)})

    def test_headless_observations_use_the_final_response_and_count_repeats(self):
        records = [
            {"type": "delta", "text": "I can update that."},
            {"type": "tool_start", "tool": "file_read", "args": {"path": "catalog.csv", "limit": 1}},
            {"type": "tool_start", "tool": "file_read", "args": {"limit": 1, "path": "catalog.csv"}},
            {"type": "tool_start", "tool": "shell_exec", "args": ["go test ./..."]},
            {"type": "tool_start", "tool": "shell_exec", "args": {"command": False}},
            {"type": "notice", "verification": {"command": "gopls check"}},
            {"type": "notice", "verification": {"command": "gopls check"}},
            {"type": "delta", "text": "BLOCKED: catalog.csv"},
            {"type": "delta", "text": " is missing"},
            {"type": "turn_done", "status": "completed"},
        ]
        status, response, counts = run.headless_observations("\n".join(map(json.dumps, records)))
        self.assertEqual(status, "completed")
        self.assertEqual(response, "BLOCKED: catalog.csv is missing")
        self.assertEqual(counts, {"read_calls": 2, "repeated_read_calls": 1,
                                  "check_calls": 2, "repeated_check_calls": 1})

    def test_summary_charges_failed_trials_and_preserves_unknown_cost(self):
        base = dict(harness="perrin", repeated_read_calls=1, repeated_check_calls=1,
                    headless_terminal_status="completed")
        rows = [
            dict(base, arm="baseline", result="verified", verification="verified", wall_seconds=10, cost_usd=0.2),
            dict(base, arm="baseline", result="incorrect", verification="incorrect", wall_seconds=30, cost_usd=0.3),
            dict(base, arm="candidate", result="verified", verification="verified", wall_seconds=15, cost_usd=None),
        ]
        summary = run.summarize(rows)
        self.assertEqual(summary["baseline"]["cost_per_verified_usd"], 0.5)
        self.assertEqual(summary["baseline"]["median_seconds"], 20)
        self.assertEqual(summary["baseline"]["p95_seconds"], 30)
        self.assertEqual(summary["baseline"]["completed_without_verification"], 1)
        self.assertIsNone(summary["candidate"]["cost_per_verified_usd"])


if __name__ == "__main__":
    unittest.main()
