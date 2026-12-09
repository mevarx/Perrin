# Perrin harness roadmap baseline

December 9, 2026 · Qwen3.5-4B Q4_K_M · Linux amd64

The focused regression gate verified **6/6** trials. The general profile
verified **1/4** held-out tasks in the first baseline pass, with one attempt
per task. The held-out pass provides a reference for future paired comparisons.
The hosted frontier-model pass and a lean-profile candidate are pending.

## Focused regression gate

| Fixture | Verified | Median wall time |
| --- | ---: | ---: |
| cross-file-regression | 3/3 | 170.956 s |
| duplicate-handler | 3/3 | 82.831 s |

[Raw focused attempts](2026-12-09-roadmap-focused.jsonl) · [Prior focused replay](2026-12-05-focused-edits.md)

## General profile held-out baseline

| Fixture | Scored result | Independent verification | Wall time | Requests | Repeated reads | Repeated checks |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| budget-pressure | timeout | incorrect | 178.083 s | 6 | 0 | 0 |
| missing-input | tool_error | incorrect | 110.077 s | 6 | 0 | 0 |
| multi-file-refactor | timeout | incorrect | 178.050 s | 4 | 0 | 0 |
| small-edit | verified | verified | 157.575 s | 6 | 1 | 0 |

The deadline-pressure task and multi-file refactor both reached the deadline
after planning and inspecting files, before making an edit. The missing-input
task used five searches and one file read, exhausted the request budget, and
never produced a final blocker report. The small edit passed the independent
functional, file scope, and Git checks. The held-out median was 167.813 seconds
and the nearest-rank p95 was 178.083 seconds.

[Raw held-out attempts](2026-12-09-roadmap-held-out.jsonl) · [Fixture and reproduction instructions](../README.md#perrin-harness-roadmap-baseline)

## Run settings

- Perrin `fad2ccb8f29e1c99f59d9bcce425d7e9dfcb7c74`, Go 1.26.11, and llama.cpp b12973 with the pinned Qwen3.5-4B weights. Focused mode enabled gopls v0.24.0 and explicit edit requirements.
- Six requests per trial, 2,048 generated tokens per trial, and 768 tokens per request. The turn deadline was 178 seconds inside the 180-second outer limit. The held-out pass used seed 4001 in each task.
- The Linux workspace exposed three logical CPUs on AMD EPYC 9V74 with a two-CPU cgroup quota. The model server used three threads. Inference was local and incurred no API charges.
- The held-out manifest SHA-256 was `7cd7ad2d685dcc31296b0b792e7bc621ba8e74fa59b34be5b08936b67d7222b1`.
