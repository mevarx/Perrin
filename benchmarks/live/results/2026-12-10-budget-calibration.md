# Perrin budget calibration

December 10, 2026 · Qwen3.5-4B Q4_K_M · Linux amd64

Each experiment used one counterbalanced pair with the general profile.
The hints pair used `missing-input` and the reserve pair used `small-edit`.

| Fixture | Setting | Verified result | Wall time | Provider requests | Final-response requests |
| --- | --- | --- | ---: | ---: | ---: |
| missing-input | hints off | request budget exhausted | 99.735 s | 6 | 0 |
| missing-input | hints on | incomplete | 129.573 s | 6 | 0 |
| small-edit | fixed reserve | verified | 147.458 s | 5 | 1 |
| small-edit | adaptive reserve | verified | 132.224 s | 4 | 0 |

The hints arm repeated searches until the loop guard stopped it. The other
arm exhausted the request cap. Neither reported the missing input. Both
reserve policies verified the small edit. The fixed policy interrupted an
in-flight request to ask for a final response. The adaptive run completed
without a forced final request. Fixed remains the default.

[Raw attempts](2026-12-10-budget-calibration.jsonl) · [Benchmark instructions](../README.md#perrin-harness-roadmap-baseline)

## Run settings

- Both experiments used Perrin `bb7e6682bf2e3bd8b7b83d06534ec7976deec08e`, Qwen3.5-4B, llama.cpp b12973, and sampler seed 4001.
- Both arms had a 178-second turn deadline, 180-second outer limit, six logical Perrin requests, and the same relay limits of six requests and 2,048 generated tokens.
- The provider ran locally on AMD EPYC 9V74 with a two-CPU cgroup quota, three inference threads, and no GPU.
