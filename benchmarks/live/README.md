# Reproduce the live harness comparison

The driver runs the three installed CLIs against one local OpenAI-compatible llama.cpp server. It gives each trial a fresh Git workspace and agent state directory. The source files, starting changes, held-out assertions, and exact prompts are in [fixtures.json](fixtures.json). The held-out tests are added to a separate copy after the harness exits.

## Pinned inputs

| Component | Version or revision |
| --- | --- |
| Perrin | `8ebae6f0fcf5d92f3e0fc28075e2a3a54ebfe515` |
| Pi | `1.8.0` at `867444aa64f64a5dd69efe74a620530fa5fd37ea` |
| Oh My Pi | `19.4.3` at `95ebe3e61da61c2d6e1bfaee8e95f604db5312f0` |
| llama.cpp | `b12973` at `59b716523` |
| Model | Qwen3-1.7B Q4_K_M at GGUF revision `d7f544eead698dbd1f15126ef60b45a1e1933222` |
| Go verifier | Go `1.26.11` |

Perrin was built from the pinned source revision. Pi used the published
`@earendil-works/pi-coding-agent@1.8.0` npm package on Node `24.22.3`.
OMP used the published `omp-linux-x64` binary and its release checksum.
Set `BENCH_TOOL_DIR` to an absolute scratch directory on a Linux host with Python 3,
Git, Node, and the pinned Go toolchain on PATH.

From this repository, build Perrin from the benchmark revision and install the
pinned Pi package.

```sh
mkdir -p "$BENCH_TOOL_DIR"
BENCH_PERRIN_REV=8ebae6f0fcf5d92f3e0fc28075e2a3a54ebfe515
git worktree add --detach "$BENCH_TOOL_DIR/perrin-src" "$BENCH_PERRIN_REV"
(
  cd "$BENCH_TOOL_DIR/perrin-src"
  go build -ldflags "-X main.commit=$BENCH_PERRIN_REV" -o "$BENCH_TOOL_DIR/perrin" ./cmd/perrin
)
npm install --prefix "$BENCH_TOOL_DIR/pi-install" --ignore-scripts @earendil-works/pi-coding-agent@1.8.0
ln -s "$BENCH_TOOL_DIR/pi-install/node_modules/.bin/pi" "$BENCH_TOOL_DIR/pi"
```

Download `omp-linux-x64` into the scratch directory and make it executable.
Its verified SHA-256 is
`ea713a087e5627cc4aecfba4385e6a47c8f428df85cf1ba61a8ec103e2f7388d`.
[OMP release](https://github.com/can1357/oh-my-pi/releases/tag/v19.4.3)

Download `Qwen3-1.7B-Q4_K_M.gguf` into the scratch directory. Extract the
CPU-only Ubuntu x64 llama.cpp release archive and keep its shared libraries
next to `llama-server`. [Model weights](https://huggingface.co/unsloth/Qwen3-1.7B-GGUF/tree/d7f544eead698dbd1f15126ef60b45a1e1933222)
· [llama.cpp release](https://github.com/ggml-org/llama.cpp/releases/tag/b12973)

The model file SHA-256 is
`b139949c5bd74937ad8ed8c8cf3d9ffb1e99c866c823204dc42c0d91fa181897`.
The CPU-only Ubuntu x64 llama.cpp release archive SHA-256 is
`ab43171d0d7abe93d89c5eb87f4e0979ed1f576a151e60ffda3562d6fd347b04`.

Run the model server in one terminal.

```sh
"$BENCH_TOOL_DIR/llama-b12973/llama-server" \
  --model "$BENCH_TOOL_DIR/Qwen3-1.7B-Q4_K_M.gguf" \
  --alias benchmark-model --host 127.0.0.1 --port 19091 \
  --threads 3 --threads-batch 3 --ctx-size 16384 --parallel 1 \
  --n-gpu-layers 0 --jinja --reasoning off --no-ui --cache-ram 0
```

Validate the fixtures and then run the scored schedule from the Perrin
repository that contains this driver.

```sh
python3 benchmarks/live/run.py --check-fixtures --work "$BENCH_TOOL_DIR/work"

python3 benchmarks/live/run.py \
  --perrin "$BENCH_TOOL_DIR/perrin" --perrin-revision 8ebae6f0fcf5d92f3e0fc28075e2a3a54ebfe515 \
  --pi "$BENCH_TOOL_DIR/pi" --pi-revision 867444aa64f64a5dd69efe74a620530fa5fd37ea \
  --omp "$BENCH_TOOL_DIR/omp-linux-x64" --omp-revision 95ebe3e61da61c2d6e1bfaee8e95f604db5312f0 \
  --model-id Qwen3-1.7B-Q4_K_M \
  --model-sha256 b139949c5bd74937ad8ed8c8cf3d9ffb1e99c866c823204dc42c0d91fa181897 \
  --runtime-version 'llama.cpp b12973 (59b716523)' \
  --attempts 3 --schedule-seed 1729 --work "$BENCH_TOOL_DIR/work" \
  --logs "$BENCH_TOOL_DIR/logs" --output "$BENCH_TOOL_DIR/attempts.jsonl"
```

Each harness uses its native file tools. The Perrin headless policy allows
reads, searches, writes, and patches, and denies shell execution and Go semantic
tools. Pi and OMP expose read, edit, and write. All use fresh configuration,
with optional extensions and project context disabled on Pi and OMP. The
shared relay sets sampling parameters, keeps reasoning off, and enforces the same
provider-request and generation budgets. The first request of each trial bypasses
the prompt cache. Later requests within the trial can reuse its prefix.

The driver records each scheduled attempt even when the harness fails. It uses
the server's reported token usage when available for every request in that
trial. Harness time excludes fixture setup and the independent verifier. The
driver performs no outage retries. Local inference incurs zero API charges, and
the reported cost excludes machine time.

## Perrin harness roadmap baseline

First preserve the six focused Qwen3.5-4B trials. Use the pinned model and
server from the [4B setup](results/2026-12-05-qwen35-4b.md) and put
Go 1.26.11 and `gopls v0.24.0` on `PATH`. The gate exits with a failure if any
of the six trials fails independent verification or fails to complete.

```sh
python3 benchmarks/live/run.py --check-fixtures --work "$BENCH_TOOL_DIR/work"
python3 benchmarks/live/run.py --only-harness perrin \
  --perrin "$BENCH_TOOL_DIR/perrin" --perrin-revision "$BENCH_PERRIN_REV" \
  --perrin-focused-edits --perrin-go-edit-diagnostics --perrin-turn-timeout 178s \
  --model-id Qwen3.5-4B-Q4_K_M \
  --model-sha256 00fe7986ff5f6b463e62455821146049db6f9313603938a70800d1fb69ef11a4 \
  --runtime-version 'llama.cpp b12973 (59b716523)' \
  --require-focused-regression --work "$BENCH_TOOL_DIR/work" \
  --logs "$BENCH_TOOL_DIR/focused-logs" --output "$BENCH_TOOL_DIR/focused.jsonl"
```

The [held-out suite](held-out.json) adds a small edit with dirty Git state, a
three-file refactor, a task that puts pressure on the deadline, and a task
blocked by a missing input. A correct blocker report counts as verified only
when workspace bytes and Git state match the starting state. Run the baseline
alone with `--only-harness perrin --suite held-out`. This suite defaults to a
178-second Perrin deadline inside the 180-second outer limit.

For an experiment, compare two builds with `--candidate` and
`--candidate-revision`. Both arms run the same fixture and attempt together,
with the order alternating across pairs. Use the same policy, deadlines, and
inference limits in both arms. The runner writes one JSONL row per attempt and
reports results, median and p95 wall time, repeated reads and checks, turns that
reported completion without passing verification, and estimated API cost per
verified task. Repeated reads use the same tool and identical arguments within a
turn. Repeated checks use the same command. The p95 uses nearest rank. Use the
JSONL rows to compare specific fixture pairs.

```sh
python3 benchmarks/live/run.py --suite held-out \
  --perrin "$BENCH_TOOL_DIR/perrin" --perrin-revision "$BENCH_PERRIN_REV" \
  --candidate "$BENCH_TOOL_DIR/perrin-candidate" --candidate-revision "$BENCH_CANDIDATE_REV" \
  --model-id Qwen3.5-4B-Q4_K_M \
  --model-sha256 00fe7986ff5f6b463e62455821146049db6f9313603938a70800d1fb69ef11a4 \
  --runtime-version 'llama.cpp b12973 (59b716523)' \
  --work "$BENCH_TOOL_DIR/work" --output "$BENCH_TOOL_DIR/paired-qwen.jsonl"
```

To compare the prompt profiles in one build, use the same binary and revision
for both arms and add `--candidate-prompt-profile lean`. The baseline uses the
general profile. Each row records the profile it ran.

Use `--candidate-budget-hints --perrin-max-requests 6` to compare budget hints
against the same request limit in both arms. Use `--candidate-final-reserve
adaptive` in a separate pair to compare reserve policies under the same hard
deadline. `--perrin-budget-hints` enables hints in both arms. Attempt rows record
the profile, hints, request cap, reserve policy, and provider final-response
request count.

Use `--compare-delegation` with paired Perrin runs to give the candidate
read-only delegation tools. Both arms receive the same task and an instruction
to ask for a read-only review if the tool is available. The benchmark relay
returns a scripted `delegate_subagent` call for the candidate's first request
so the pair measures a worker review across providers. The dispatch occupies
one relay request slot and consumes no provider tokens. Subsequent requests,
including the worker's responses, go to the provider. Raw rows include
worker tokens and the number of identical read or search signatures used by
both the primary agent and a worker. The relay applies the same combined
budget to all requests in each trial. Hosted cost estimates use observed
worker usage and the supplied token prices.

Run the same pair schedule with a dated OpenAI Chat Completions model snapshot
that supports tool calls. Replace the model flags with `--openai --model-id
"$BENCH_FRONTIER_MODEL" --runtime-version 'OpenAI Chat Completions'`, export
`OPENAI_API_KEY` to the runner, and use a fresh output path. The relay sends the
synthetic fixture context to OpenAI and keeps the API key out of the harness
process. Hosted runs record no model hash or sampling seed. Supply published
input and output prices with `--token-prices INPUT OUTPUT` to estimate API costs
at list rates, excluding cache discounts. Cost is unavailable if usage is
missing or prices were omitted. Include the pricing date with any report.
