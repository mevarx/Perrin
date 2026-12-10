# Perrin delegation calibration

December 10, 2026 · Qwen3.5-4B Q4_K_M · Linux amd64

The `small-edit` task required capping PageSize and preserving dirty Git state.
Each comparison used one pair with the same task, prompt, seed, model, approved
file tools, and 178-second deadline. The relay allowed six total requests and
2,048 generated tokens per arm.

| Comparison | Arm | Result | Wall time | Provider requests | Worker attempts | Worker input / output tokens | Shared read signatures |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: |
| available | baseline | verified | 149.623 s | 5 | 0 | — | 0 |
| available | candidate | verified | 155.206 s | 4 | 0 | — | 0 |
| provider-tool-choice | baseline | verified | 161.241 s | 6 | 0 | — | 0 |
| provider-tool-choice | candidate | timeout | 178.080 s | 3 | 0 | — | 0 |
| scripted-dispatch | baseline | timeout | 178.073 s | 5 | 0 | — | 0 |
| scripted-dispatch | candidate | tool_error | 112.063 s | 5 | 1 | 5444 / 126 (estimated) | 0 |

Qwen did the edit directly when delegation was available. The provider's named
tool-choice request did not produce a worker call in this run. In the last
comparison the relay scripted the initial worker dispatch, which occupied one
of the six request slots and consumed no provider tokens. The worker used the
other five request slots and made seven reads, including one repeat. The parent
had no requests left for the edit. The direct arm timed out in that pair and
verified the edit in the two earlier pairs.

A separate scripted-provider control verified both arms. It counted one worker
with 200 input and 40 output tokens, and detected one lookup shared with the
primary agent. The scripted token counts were test inputs.

All runs were local and incurred no API charges. A hosted comparison is pending.

[Raw live attempts](2026-12-10-delegation-pair.jsonl) · [Reproduction instructions](../README.md#perrin-harness-roadmap-baseline)
