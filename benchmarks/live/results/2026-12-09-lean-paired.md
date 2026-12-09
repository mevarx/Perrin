# Perrin lean prompt comparison

December 9, 2026 · Qwen3.5-4B Q4_K_M · Linux amd64

General verified **1/4** tasks and lean verified
**2/4** in one counterbalanced pair per fixture.
The hosted frontier-model comparison is pending. General remains the default.

| Profile | Verified | Median wall time | p95 wall time | Requests | Repeated reads | Repeated checks |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| general | 1/4 | 168.147 s | 178.083 s | 19 | 4 | 0 |
| lean | 2/4 | 140.686 s | 178.112 s | 16 | 0 | 0 |

| Fixture | General | Lean |
| --- | --- | --- |
| small-edit | verified in 158.218 s | verified in 103.285 s |
| multi-file-refactor | timeout in 178.083 s | timeout in 178.112 s |
| budget-pressure | timeout in 178.076 s | timeout in 178.088 s |
| missing-input | request budget exhausted in 103.369 s | verified in 77.249 s |

On `missing-input`, lean read `catalog.csv` directly and reported the missing
file in two requests. General exhausted six requests searching for it. On the
refactor, lean changed all three callers before timing out, but left unused
imports and failed the independent Go check. Both profiles timed out on the
deadline-pressure task before making an edit.

[Raw attempts](2026-12-09-lean-paired.jsonl) · [Held-out baseline](2026-12-09-roadmap-baseline.md)

## Run settings

- Both profiles ran build `6b37f04d208d5ae7755db41942f92d969ae3222d` with the same fixture prompt, permissions, sampler seed 4001, 178-second turn deadline, and 180-second outer limit.
- The pinned llama.cpp runtime used three threads on an AMD EPYC 9V74 host with a two-CPU cgroup quota and no GPU.
- Each trial allowed six requests, 2,048 generated tokens, and 768 tokens per request. Latency includes all attempts. The p95 uses nearest rank.
- Local inference incurred no API charges.

[Reproduction instructions](../README.md#perrin-harness-roadmap-baseline)
