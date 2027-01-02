<div align="center">

# Perrin

**An AI agent harness built around Go.**

[![CI](https://github.com/mevarx/Perrin/actions/workflows/ci.yml/badge.svg)](https://github.com/mevarx/Perrin/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/mevarx/Perrin)](https://goreportcard.com/report/github.com/mevarx/Perrin)
[![Release](https://img.shields.io/github/v/release/mevarx/Perrin)](https://github.com/mevarx/Perrin/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)

[Install](#install) · [Quickstart](#quickstart) · [Capabilities](#capabilities) · [Commands and keys](#commands-and-keys) · [Configuration](#configuration) · [Docs](#docs)

</div>

<p align="center">
  <img src="assets/perrin-midnight.png" alt="Perrin Midnight welcome screen with the Pixel Cat, workspace header, provider setup and multiline prompt" width="880">
</p>

Perrin is a single Go binary for working with local and cloud AI models in your terminal. Ask it to explore a repository, review a diff or coordinate subagents across providers.

The conversation starts full width. Press `Ctrl+B` to review workspace changes, `Ctrl+K` to find a command or `Ctrl+T` to switch themes. [What's new in v0.9.5](docs/releases/v0.9.5.md)

---

## Install

```bash
npm install -g perrin-cli
```

<details>
<summary>npx, Go toolchain, and source builds</summary>

```bash
# One-shot without global install
npx perrin-cli
bunx perrin-cli

# Go toolchain (Go 1.26.12+)
go install github.com/mevarx/Perrin/cmd/perrin@latest

# From source
git clone https://github.com/mevarx/Perrin.git
cd Perrin
go build -o perrin ./cmd/perrin/
```

Pre-built binaries for Linux, macOS, and Windows (`amd64` / `arm64`) are attached to [GitHub Releases](https://github.com/mevarx/Perrin/releases).

</details>

---

## Quickstart

```bash
perrin
```

Perrin starts immediately without blocking on network probes. Inside the TUI:

1. Run `/provider` to pick a provider, enter an API key or env var, run a live ping test, and choose a model (`Tab` locks default provider, `Ctrl+D` saves default model).
2. Or launch directly with flags or environment variables:

```bash
export GEMINI_API_KEY="your-key"
perrin --provider gemini

# Local model via Ollama
ollama serve
perrin --provider ollama
```

---

## Capabilities

- **26 built-in providers + custom endpoints**: Ollama, OpenAI, Anthropic, Gemini, GitHub Copilot, xAI, Mistral, Mistral Vibe, MiniMax, DeepSeek, GreenPT, Groq, Infron, MartLLM, OpenRouter, Together, Fireworks, Cerebras, Zhipu, NVIDIA NIM, OpenCode Go, Command Code, Qwen, Kimi, Hermes Agent, and OmniRoute, plus `perrin provider add` for any OpenAI-compatible or `llama.cpp` server.
- **Multi-provider orchestration (`/orchestrate`)**: run planning on one provider/model and dispatch single or parallel worker subagents (`delegate_subagent`, `delegate_parallel`) onto another, with a live `Ctrl+A` read-only subagent inspector.
- **Built-in tools + MCP**: `file_read`, `code_search`, `plan`, `scratchpad`, `memory_search`, `memory_manage`, `skill_view`, `skill_manage`, `file_write`, `file_patch`, `shell_exec`, plus any `stdio` MCP server via `perrin mcp add`.
- **Persistent cross-session memory**: SQLite + FTS5 long-term memory with workspace isolation, secret redaction, pin/lock controls, cross-session transcript search, and owner-only Markdown mirrors (`USER.md` and per-workspace `MEMORY.md`) injected into the cache-stable system prompt prefix.
- **Self-improving skills & Curator**: `SKILL.md` procedural skills with progressive disclosure, bounded sandboxed reflection after complex/error-recovery/steered turns (or on demand via `/learn`), pre-compaction memory flushing, usage telemetry, content-addressed audit ledger with single-entry rollback, and deterministic inactivity pruning (`active → stale → archived`).
- **Go semantic tools**: with `gopls` on PATH, `go_symbol` finds definitions and references, and `go_rename` can rename a symbol across files with a reviewable diff. [Setup and workspace requirements](docs/architecture.md#go-semantic-tools).
- **Approval-gated & workspace-confined**: `normal` prompts before writes/shell execution; `yolo` (`--yolo`) auto-approves safe calls and refuses dangerous ones. Path traversal/symlink/hardlink checks, `.perrinignore`, unconditional deny-list, secret redaction, and child env scrubbing stay active in every mode.
- **Self-managing context & SQLite sessions**: anchored automatic compaction with pre-compaction memory flush, head+tail diagnostic truncation, mid-turn steering (`Enter` while streaming), queued turns, and per-workspace SQLite session resume (`perrin session export` to Markdown/JSON).
- **Terminal UI, plain REPL, and headless JSONL**: Bubble Tea v2 with Perrin Midnight by default, nine built-in themes and custom themes (`/theme`), live `/` completion, `@file` mentions, grouped tool results, an optional workspace sidebar (`Ctrl+B`), `--tui=false`, and `--headless`.
- **Lifecycle hooks**: 13 Claude Code-compatible hook events (`PreToolUse`, `PostToolUse`, `TurnEnd`, `PreCompact`, etc.) over stdin/stdout JSON.

---

## Commands and keys

### CLI

| Command | Purpose |
| :-- | :-- |
| `perrin` | Launch TUI and resume last workspace session |
| `perrin --new` | Start a fresh session |
| `perrin --provider <p> --model <m>` | Override provider and model for this run |
| `perrin --prompt-profile lean` | Let the model choose when to plan, search, and verify |
| `perrin --self-improve off\|nudge\|auto` | Override post-turn self-improvement reflection mode |
| `perrin --yolo` | Auto-approve safe calls; refuse dangerous calls |
| `perrin --tui=false` | Plain terminal REPL |
| `perrin --headless [--policy file] [--headless-turn-timeout d] [--headless-edit]` | JSONL protocol on stdin/stdout with optional policy, turn budget, and edit focus |
| `perrin doctor` | Check provider reachability and storage permissions |
| `perrin memory list\|core\|search\|add\|forget\|pin\|lock\|episodes` | Inspect and manage persistent memory and harness episodes |
| `perrin skills list\|show\|pin\|unpin\|lock\|unlock\|archive\|restore` | Manage reusable procedural skills (`SKILL.md`) |
| `perrin curator status\|run\|pause\|resume\|adopt\|ledger\|rollback` | Run deterministic skill curation, view audit ledger, or rollback mutations |
| `perrin provider add\|list\|remove` | Manage custom OpenAI-compatible endpoints |
| `perrin mcp add\|list\|remove` | Manage stdio MCP servers |
| `perrin session export [id]` | Export transcript to Markdown or JSON |
| `perrin auth copilot --client-id <id>` | GitHub Copilot OAuth device flow |
| `perrin logs [-n 50] [-f]` | View or tail application logs |

The lean profile applies to the primary agent for the current run in the TUI,
plain mode, and headless JSONL. It leaves approvals and configured verification
in effect. Perrin defaults to `--prompt-profile general`. In headless mode,
`--headless-edit` selects the focused profile.

In headless mode, `--headless-budget-hints` shows the model the available
budget. For example, use `perrin --headless --headless-budget-hints
--headless-turn-timeout 178s --headless-max-requests 6`. The optional
`--headless-final-reserve adaptive` estimates time for the final response
within the same deadline. [Headless budgets](docs/architecture.md#headless-turn-budgets)

Set `verify_on_completion = true` in `[tools]` to run your `verify_command`
when the model finishes an edit. Use `--headless-structured-blockers` to
get a machine-readable report when an external prerequisite is missing.
[Completion checks and blockers](docs/architecture.md#completion-checks-and-blockers)

### In-Session Slash Commands

| Command | Purpose |
| :-- | :-- |
| `/provider`, `/providers` | Interactive provider setup, ping test, and mid-session switch |
| `/model [id]` | Show or switch active model (after provider setup) |
| `/orchestrate` (`/orch`) | Configure multi-provider orchestrator & subagent workers |
| `/worker [list\|show ID\|history ID\|steer ID GUIDANCE\|cancel ID\|resume ID\|accept ID\|reject ID]` | Inspect worker history, steer or cancel attempts, resume tasks, and review patches |
| `/recover [retry ID]` | Review interrupted operations and authorize a new attempt |
| `/memory` (`/mem`) `[list\|core\|search Q\|remember TEXT\|forget ID\|pin ID\|lock ID\|episodes]` | Inspect, search, save, pin, lock, or forget persistent memories |
| `/skills [list\|show NAME\|pin NAME\|lock NAME\|archive NAME\|restore NAME]` | View and manage reusable procedural skills |
| `/learn [focus]` | Distill durable lessons from the current session into memory or reusable skills |
| `/curator [status\|run [--dry-run]\|pause\|resume\|adopt NAME\|ledger\|rollback ID]` | Inspect skill curator status, run maintenance, audit ledger, or rollback |
| `/theme [name]` | Open live theme picker or apply a theme |
| `/sessions [id]`, `/new` | Browse/resume saved sessions or start fresh |
| `/fork [message_id]`, `/fork points` | Create a saved branch at a reply or list available fork points |
| `/compact`, `/stats` | Summarize earlier turns or inspect token, memory, and skill stats |
| `/plan [goal\|status\|apply\|off]` | Draft and refine a read-only plan, then choose when to implement it |
| `/clear`, `/cls`, `/reset` | Clear screen + history, screen only, or history only |
| `/commit [msg]` | Commit modified files with an `Assisted-by:` trailer |
| `/help`, `/exit` | Open inline command popup or quit |

Use `/plan <goal>` to draft a plan, or enter `/plan` followed by the goal.
Ordinary messages refine the draft while planning mode is active. The model
can read and search workspace files under the usual policy. Use `/plan apply`
to start implementation under normal approvals, or `/plan off` to discard
the pending draft. Planning mode works in the TUI, plain mode, and headless
JSONL. The pending draft stays in the current running session.

### Keybindings

| Key | Action |
| :-- | :-- |
| `/` / `@` | Live slash-command completion / fuzzy workspace `@file` attach |
| `Ctrl+P` (`Ctrl+K`) | Command palette |
| `Ctrl+L` / `Ctrl+T` | Model picker / Theme picker (`Ctrl+E` palette editor) |
| `Ctrl+A` | Toggle / inspect multi-provider subagents |
| `Ctrl+/` (`F1`) | Open keyboard shortcuts modal |
| `Tab` / `h` `l` | Complete a command or move focus between the composer, chat and sidebar |
| `Ctrl+B` | Toggle the workspace sidebar at 120 columns × 30 rows or larger |
| `Space` in chat | Expand or collapse the selected tool group or long message |
| `Shift+↑` `Shift+↓`, `c`/`y` | Select a transcript item, copy |
| `Enter` / `Esc` / `Ctrl+C` | Send or queue steering / stop turn / cancel (press twice to quit) |

---

## Configuration

Config lives at `~/.config/perrin/config.toml` (Linux/macOS) or `%APPDATA%\perrin\config.toml` (Windows). Only changed keys are needed:

```toml
[provider]
default = "gemini"
# default_locked = true

[provider.gemini]
api_key_env = "GEMINI_API_KEY"
default_model = "gemini-3.5-flash"

[permissions]
mode = "normal"                             # normal | yolo
auto_approve = ["file_read", "code_search"]
deny = []

[context]
auto_compact = true
keep_recent_tokens = 20000

[memory]
enabled = true
inject_in_prompt = true
max_user_chars = 2500
max_workspace_chars = 4000
flush_before_compact = true

[skills]
enabled = true
max_index_chars = 3000
curator_enabled = true
stale_after_days = 14
archive_after_days = 30

[self_improve]
mode = "auto"                               # off | nudge | auto
min_tool_calls = 5
nudge_interval_turns = 10
max_reflection_steps = 3
# aux_provider = "gemini"
# aux_model = "gemini-3.5-flash"

[tui]
active_theme = "perrin-midnight"
motion = "auto"                             # auto | reduced | off
```

Project context is loaded from `AGENTS.md`, `.perrin/AGENTS.md`, or `docs/AGENTS.md` (and global rules from `~/.config/perrin/CONTEXT.md`), with `.perrinignore` (falling back to `.gitignore`) hiding sensitive paths from file tools.

---

## Docs

- [Providers & Setup](docs/providers.md) — all 26 built-in providers, Copilot OAuth, custom endpoints, Ollama, llama.cpp
- [Configuration](docs/configuration.md) — complete TOML schema, CLI flags, env vars, platform paths
- [Architecture](docs/architecture.md) — engine loop, orchestration, pubsub bus, compaction, TUI internals
- [Hooks](docs/hooks.md) — 13 lifecycle events, stdin/stdout JSON wire, exit codes, security invariants
- [Themes](docs/themes.md) — 9 built-in themes, 56-token palette, user JSON themes, `Ctrl+E` editor
- [Security](docs/SECURITY.md) — threat model, path confinement, secret redaction, dependency posture
- [Harness Benchmarks](docs/harness-benchmarks.md) — offline eval suite (`make eval`) and [live benchmarks](benchmarks/live/README.md)
- [Release notes (v0.9.5)](docs/releases/v0.9.5.md) — Perrin Midnight, the workspace sidebar and grouped tool results ([all changes](CHANGES.md))

---

## Development & License

```bash
go build ./...
go vet ./...
go test ./...
make eval
```

Contributions welcome — see [CONTRIBUTING.md](CONTRIBUTING.md) and [CHANGES.md](CHANGES.md). MIT licensed ([LICENSE](LICENSE)).
