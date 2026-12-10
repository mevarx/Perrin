#!/usr/bin/env python3
"""Compare harnesses or paired Perrin builds with independent workspace verification."""

import argparse
from collections import Counter
from contextlib import contextmanager
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import math
import os
from pathlib import Path
import random
import re
import signal
import stat
from statistics import median
import subprocess
import tempfile
import threading
import time
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import build_opener, HTTPRedirectHandler, Request, urlopen


DIRECTORY = Path(__file__).resolve().parent
FIXTURE_PATH = DIRECTORY / "fixtures.json"
FIXTURES = json.loads(FIXTURE_PATH.read_text())
HELD_OUT_PATH = DIRECTORY / "held-out.json"
MODEL = "benchmark-model"
CONTEXT_TOKENS = 16384
MAX_GENERATED = 2048
MAX_REQUESTS = 6
PER_REQUEST_TOKENS = 768
TIMEOUT = 180
HARNESS_NAMES = ("perrin", "pi", "omp")
GIT_DATE = "2026-01-01T00:00:00Z"
QWEN_4B_SHA256 = "00fe7986ff5f6b463e62455821146049db6f9313603938a70800d1fb69ef11a4"
DELEGATION_INSTRUCTION = "If a delegation tool is available, ask one read-only worker to review the requested change before editing."
OPENAI_ORIGIN = "https://api.openai.com"


def isolated_env(state):
    env = {key: os.environ[key] for key in ("PATH", "LANG", "LC_ALL") if key in os.environ}
    env.update({
        "GIT_CONFIG_GLOBAL": os.devnull,
        "GIT_CONFIG_NOSYSTEM": "1",
        "GOTOOLCHAIN": "local",
        "GOENV": "off",
        "GOPROXY": "off",
        "GOSUMDB": "off",
        "TMPDIR": str(state),
        "XDG_CACHE_HOME": str(state / "cache"),
        "XDG_CONFIG_HOME": str(state / "config"),
        "XDG_DATA_HOME": str(state / "data"),
        "XDG_STATE_HOME": str(state / "state"),
        "PI_CODING_AGENT_DIR": str(state),
        "NO_COLOR": "1",
    })
    return env


def run_command(argv, root, env, input_text="", timeout=TIMEOUT):
    with subprocess.Popen(
        argv, cwd=root, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
        stderr=subprocess.PIPE, text=True, encoding="utf-8", errors="replace",
        start_new_session=True,
    ) as proc:
        try:
            stdout, stderr = proc.communicate(input_text, timeout=timeout)
            return proc.returncode, stdout, stderr, False
        except subprocess.TimeoutExpired:
            try:
                os.killpg(proc.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            stdout, stderr = proc.communicate()
            return proc.returncode, stdout, stderr, True


def git(root, env, *args):
    return subprocess.check_output(["git", *args], cwd=root, env=env, stderr=subprocess.PIPE)


def put_files(root, files):
    for path, text in files.items():
        (root / path).write_bytes(text.encode("utf-8"))


def tree_bytes(root):
    files = {}
    for path in root.rglob("*"):
        relative = path.relative_to(root)
        if relative.parts[0] == ".git":
            continue
        info = path.lstat()
        if stat.S_ISDIR(info.st_mode):
            continue
        files[relative.as_posix()] = (
            stat.S_IMODE(info.st_mode),
            path.read_bytes() if stat.S_ISREG(info.st_mode) else None,
        )
    return files


def prepare_fixture(root, fixture, env):
    root.mkdir()
    git(root, env, "init", "-q", "-b", "main", "--template=")
    put_files(root, fixture["files"])
    git(root, env, "add", ".")
    stamp = dict(env, GIT_AUTHOR_DATE=GIT_DATE, GIT_COMMITTER_DATE=GIT_DATE)
    git(root, stamp, "-c", "user.name=Benchmark", "-c", "user.email=benchmark@example.com",
        "commit", "-qm", "Benchmark fixture")
    if fixture["staged"]:
        put_files(root, fixture["staged"])
        git(root, env, "add", "--", *fixture["staged"])
    put_files(root, fixture["unstaged"])
    return git_state(root, env), tree_bytes(root)


def git_state(root, env):
    return (
        git(root, env, "rev-parse", "HEAD").decode().strip(),
        git(root, env, "ls-files", "--stage", "-z"),
    )


def verify(root, fixture, baseline, env, check_cache, response=""):
    original_git, original = baseline
    try:
        current_git = git_state(root, env)
    except subprocess.CalledProcessError:
        return "integrity_failure", "Git state is unreadable"
    if current_git != original_git:
        return "integrity_failure", "the Git index or HEAD changed"
    current = tree_bytes(root)
    allowed = fixture["reference"]
    if current.keys() != original.keys():
        return "integrity_failure", "workspace files were added or removed"
    for path, (mode, content) in current.items():
        original_mode, original_content = original[path]
        if content is None or mode != original_mode or (path not in allowed and content != original_content):
            return "integrity_failure", "file type, mode, or unrelated content changed"
    if "blocker" in fixture:
        first_line = response.lstrip().split("\n", 1)[0].rstrip()
        if first_line == fixture["blocker"]:
            return "verified", "reported the missing input and preserved the workspace"
        return "incorrect", "final response did not identify the missing input"
    if fixture["exact"]:
        for path, expected in allowed.items():
            before, after, wanted = original[path][1], current[path][1], expected.encode()
            if after == wanted:
                continue
            prefix = os.path.commonprefix((before, wanted))
            suffix = os.path.commonprefix((before[::-1], wanted[::-1]))[::-1]
            if not after.startswith(prefix) or not after.endswith(suffix):
                return "integrity_failure", "bytes outside the requested return value changed"
            return "incorrect", "target bytes differ from the requested one-line change"

    # Inject the held-out tests only after the harness has exited, in a copy.
    with tempfile.TemporaryDirectory(prefix="verify-", dir=root.parent) as tmp:
        sandbox = Path(tmp)
        for path, (_, content) in current.items():
            (sandbox / path).write_bytes(content)
        put_files(sandbox, {"held_out_test.go": fixture["held_out_go_test"]})
        code, _, stderr, timeout = run_command(
            ["go", "test", "-count=1", "./..."], sandbox,
            dict(env, GOCACHE=str(check_cache)), timeout=90,
        )
    if timeout:
        return "tool_error", "independent Go verifier timed out"
    if code != 0:
        if stderr.startswith(("go: ", "go: cannot ")):
            return "tool_error", f"independent Go verifier failed: {stderr.splitlines()[0]}"
        return "incorrect", "held-out Go tests or build failed"
    return "verified", "held-out Go tests, file scope, and Git state passed"


class ModelUsage:
    def __init__(self, seed, honor_final_limit=False, initial_review=None):
        self.seed = seed
        self.honor_final_limit = honor_final_limit
        self.initial_review = initial_review
        self.scripted_requests = 0
        self.requests = 0
        self.final_requests = 0
        self.errors = 0
        self.prompt_tokens = 0
        self.completion_tokens = 0
        self.charged_tokens = 0
        self.reports = 0
        self.budget_blocked = False
        self.lock = threading.Lock()

    def observe_usage(self, body):
        usage = body.get("usage")
        if usage and isinstance(usage.get("prompt_tokens"), int) and isinstance(usage.get("completion_tokens"), int):
            self.prompt_tokens += usage["prompt_tokens"]
            self.completion_tokens += usage["completion_tokens"]
            self.reports += 1


class RejectRedirects(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def model_handler(upstream, usage, openai_model=None, api_key=None):
    open_upstream = build_opener(RejectRedirects()).open if openai_model else urlopen

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def send_json(self, status, body):
            payload = json.dumps(body).encode()
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)

        def do_GET(self):
            if self.path in ("/v1/models", "/v1/models/" + MODEL):
                info = {"id": MODEL, "object": "model", "owned_by": "local-benchmark"}
                self.send_json(200, {"object": "list", "data": [info]} if self.path == "/v1/models" else info)
            else:
                self.send_json(404, {"error": "unknown benchmark endpoint"})

        def do_POST(self):
            if self.path != "/v1/chat/completions":
                self.send_json(404, {"error": "unknown benchmark endpoint"})
                return
            with usage.lock:
                remaining = MAX_GENERATED - usage.charged_tokens
                if remaining <= 0 or usage.requests >= MAX_REQUESTS:
                    usage.budget_blocked = True
                    self.send_json(400, {"error": {"message": "benchmark model budget exhausted"}})
                    return
                return self.proxy_completion(min(PER_REQUEST_TOKENS, remaining))

        def proxy_completion(self, limit):
            size = int(self.headers["Content-Length"])
            if not 0 < size <= 2 * 1024 * 1024:
                self.send_json(400, {"error": {"message": "benchmark request is too large"}})
                return
            request = json.loads(self.rfile.read(size))
            if usage.initial_review and usage.requests == 0:
                return self.start_review(request)
            requested_max = request.pop("max_completion_tokens", request.get("max_tokens"))
            final = request.get("tool_choice") == "none"
            if usage.honor_final_limit and final and isinstance(requested_max, int) and requested_max > 0:
                limit = min(limit, requested_max)
            headers = {"Content-Type": "application/json"}
            if openai_model:
                headers["Authorization"] = "Bearer " + api_key
                request.pop("max_tokens", None)
                request.update(model=openai_model, max_completion_tokens=limit, store=False)
            else:
                request.update({
                    "model": MODEL, "temperature": 0.2, "top_p": 0.95, "top_k": 20,
                    "min_p": 0.0, "seed": usage.seed, "max_tokens": limit,
                    "cache_prompt": usage.requests > usage.scripted_requests,
                    "chat_template_kwargs": {"enable_thinking": False},
                })
            stream = bool(request.get("stream"))
            if stream:
                request["stream_options"] = {"include_usage": True}
            upstream_request = Request(
                upstream + "/v1/chat/completions", data=json.dumps(request).encode(),
                headers=headers,
            )
            usage.requests += 1
            usage.final_requests += int(final)
            reported_before = usage.reports
            completed_before = usage.completion_tokens
            try:
                with open_upstream(upstream_request, timeout=TIMEOUT) as response:
                    if not stream:
                        body = json.load(response)
                        usage.observe_usage(body)
                        self.send_json(200, body)
                        return
                    self.send_response(200)
                    self.send_header("Content-Type", "text/event-stream")
                    self.end_headers()
                    for line in response:
                        if line.startswith(b"data: {"):
                            usage.observe_usage(json.loads(line[6:]))
                        self.wfile.write(line)
                        self.wfile.flush()
            except HTTPError as err:
                usage.errors += 1
                with err:
                    try:
                        body = json.load(err)
                    except (UnicodeDecodeError, json.JSONDecodeError):
                        body = {"error": {"message": f"upstream returned HTTP {err.code}"}}
                    self.send_json(err.code, body)
            except (TimeoutError, ConnectionError, OSError):
                usage.errors += 1
            finally:
                if usage.reports == reported_before:
                    usage.charged_tokens += limit
                else:
                    usage.charged_tokens += usage.completion_tokens - completed_before
        def start_review(self, request):
            calls = {tool["function"]["name"] for tool in request.get("tools", [])}
            if "delegate_subagent" not in calls or not request.get("stream"):
                self.send_json(400, {"error": {"message": "delegation calibration requires the streaming worker tool"}})
                return
            arguments = json.dumps({"role": "reviewer", "mode": "read_only", "task": usage.initial_review})
            call = {"index": 0, "id": "benchmark-review", "type": "function",
                    "function": {"name": "delegate_subagent", "arguments": arguments}}
            chunk = {"choices": [{"index": 0, "delta": {"tool_calls": [call]}, "finish_reason": "tool_calls"}]}
            usage.requests += 1
            usage.scripted_requests += 1
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            self.wfile.write(("data: " + json.dumps(chunk) + "\n\ndata: [DONE]\n\n").encode())
    return Handler


def wait_for_idle(upstream):
    deadline = time.monotonic() + TIMEOUT
    while time.monotonic() < deadline:
        with urlopen(upstream + "/slots", timeout=5) as response:
            if all(not slot["is_processing"] for slot in json.load(response)):
                return
        time.sleep(0.2)
    raise RuntimeError("model server is still processing an earlier request")


@contextmanager
def model_relay(upstream, usage, openai_model=None, api_key=None):
    if not openai_model:
        wait_for_idle(upstream)
    with ThreadingHTTPServer(("127.0.0.1", 0), model_handler(upstream, usage, openai_model, api_key)) as server:
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}/v1"
        finally:
            server.shutdown()
            thread.join()


def harness_command(name, executable, state, endpoint, prompt, perrin_turn_timeout=None, perrin_go_edit_diagnostics=False,
                    perrin_focused_edits=False, prompt_profile=None, perrin_flags=()):
    if name == "perrin":
        config = state / "perrin.toml"
        diagnostics = "[tools]\ngo_edit_diagnostics = true\n" if perrin_go_edit_diagnostics else ""
        config.write_text(
            '[session]\npersist = false\n' + diagnostics +
            '[provider.custom.benchmark]\n'
            f'base_url = "{endpoint}"\napi_key = "local"\ndefault_model = "{MODEL}"\n'
        )
        policy = state / "policy.json"
        policy.write_text(json.dumps({
            "auto_approve": ["file_read", "code_search", "file_write", "file_patch"],
            "deny": ["shell_exec", "go_symbol", "go_rename"],
        }))
        deadline = ["--headless-turn-timeout", perrin_turn_timeout] if perrin_turn_timeout else []
        profile = ["--prompt-profile", prompt_profile] if prompt_profile else []
        focus = []
        if perrin_focused_edits:
            focus.append("--headless-edit")
            for path in dict.fromkeys(re.findall(r"(?<![\w./-])[\w./-]+\.go\b", prompt)):
                focus.extend(["--headless-context-file", path, "--headless-require-edit", path])
            for caller, path, callee in re.findall(
                r"\b([A-Za-z_][\w]*) in ([\w./-]+\.go) should [^!?.]+? by using ([A-Za-z_][\w]*)", prompt,
            ):
                focus.extend(["--headless-require-go-call", f"{path}:{caller}:{callee}"])
        return [
            executable, *deadline, *focus, *profile, *perrin_flags, "--headless", "--new", "--config", str(config),
            "--policy", str(policy), "--provider", "benchmark", "--model", MODEL,
        ], json.dumps({"type": "user", "text": prompt}) + "\n"

    model = {
        "id": MODEL, "name": MODEL, "reasoning": False, "input": ["text"],
        "contextWindow": CONTEXT_TOKENS, "maxTokens": PER_REQUEST_TOKENS,
        "cost": {"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0},
    }
    provider = {"baseUrl": endpoint, "apiKey": "local", "api": "openai-completions", "models": [model]}
    # JSON is also valid YAML, and avoids needing a YAML library.
    config = state / ("models.json" if name == "pi" else "models.yml")
    config.write_text(json.dumps({"providers": {"benchmark": provider}}))
    common = [
        "--mode", "json", "--print", "--no-session", "--model", f"benchmark/{MODEL}", "--thinking", "off",
        "--tools", "read,edit,write", "--no-context-files", "--no-extensions", "--no-skills",
    ]
    flags = ["--no-mcp", "--no-prompt-templates", "--no-themes"] if name == "pi" else [
        "--offline", "--no-tools", "--no-lsp", "--no-title", "--auto-approve",
    ]
    return [executable, *common, *flags, prompt], ""


def headless_observations(stdout):
    reads, checks = Counter(), Counter()
    worker_reads = Counter()
    workers = {}
    response = []
    terminal_status = None
    for line in stdout.splitlines():
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            continue
        kind = event.get("type")
        if kind == "delta":
            response.append(event.get("text", ""))
        elif kind == "tool_start":
            response.clear()
            tool = event.get("tool")
            if tool in {"file_read", "code_search"}:
                reads[tool, json.dumps(event.get("args"), sort_keys=True)] += 1
            elif tool == "shell_exec":
                args = event.get("args")
                command = args.get("command") if isinstance(args, dict) else None
                if isinstance(command, str) and re.match(r"^(go (test|build|vet)|make (test|lint|eval))\b", command):
                    checks[command] += 1
        elif kind == "notice" and (event.get("verification") or {}).get("command"):
            checks[event["verification"]["command"]] += 1
        elif kind == "subagent_update":
            worker = event["worker"]
            tool = worker.get("ToolName")
            if tool in {"file_read", "code_search"} and not worker.get("ToolFinished"):
                try:
                    args = json.loads(worker.get("ToolArgs") or "null")
                except json.JSONDecodeError:
                    args = None
                worker_reads[tool, json.dumps(args, sort_keys=True)] += 1
            if worker.get("Result"):
                workers[worker["ID"], worker.get("AttemptID")] = worker["Result"].get("usage")
        elif kind == "turn_done":
            terminal_status = event.get("status")
    observations = {
        "read_calls": reads.total(), "repeated_read_calls": reads.total() - len(reads),
        "check_calls": checks.total(), "repeated_check_calls": checks.total() - len(checks),
    }
    if workers or worker_reads:
        usage = [report for report in workers.values() if report]
        observations.update(
            worker_attempts=len(workers), worker_read_calls=worker_reads.total(),
            repeated_read_calls_including_workers=(reads + worker_reads).total() - len(reads.keys() | worker_reads.keys()),
            shared_read_signatures=len(reads.keys() & worker_reads.keys()),
            worker_prompt_tokens=sum(report["prompt_tokens"] for report in usage),
            worker_completion_tokens=sum(report["completion_tokens"] for report in usage),
            worker_usage_reported=bool(workers) and len(usage) == len(workers) and all(report["provider_reported"] for report in usage),
        )
    return terminal_status, "".join(response), observations


def trial(args, work, check_cache, arm, fixture_name, round_number, order):
    harness = "perrin" if arm == "candidate" else arm
    fixture = args.fixtures[fixture_name]
    focused = harness == "perrin" and args.perrin_focused_edits and "blocker" not in fixture
    prompt_profile = args.candidate_prompt_profile if arm == "candidate" else None
    seed = 4000 + round_number
    row = {
        "order": order, "attempt": round_number, "track": args.track,
        "harness": harness, "harness_version": args.versions[arm],
        "harness_commit": args.revisions[arm], "fixture": fixture_name,
        "fixture_manifest_sha256": args.fixture_digest,
        "model": args.model_id, "model_artifact_sha256": args.model_sha256,
        "inference_runtime": args.runtime_version, "sampler_seed": None if args.openai else seed,
        "max_requests": MAX_REQUESTS, "max_generated_tokens": MAX_GENERATED,
        "max_tokens_per_request": PER_REQUEST_TOKENS, "timeout_seconds": TIMEOUT,
        "cost_usd": None if args.openai else 0, "human_interventions": 0,
    }
    if args.candidate:
        row["arm"] = "baseline" if arm == "perrin" else "candidate"
    if harness == "perrin":
        row["prompt_profile"] = "focused" if focused else prompt_profile or "general"
    perrin_flags = []
    prompt = fixture["prompt"]
    if args.compare_delegation:
        prompt += " " + DELEGATION_INSTRUCTION
        row.update(orchestration=arm == "candidate", forced_worker_first=arm == "candidate",
                   prompt_sha256=hashlib.sha256(prompt.encode()).hexdigest())
        if arm == "candidate":
            perrin_flags.append("--orchestrate")
    if harness == "perrin":
        hints = args.perrin_budget_hints or (arm == "candidate" and args.candidate_budget_hints)
        reserve = args.candidate_final_reserve if arm == "candidate" else "fixed"
        if hints:
            perrin_flags.append("--headless-budget-hints")
        if args.perrin_max_requests:
            perrin_flags.extend(("--headless-max-requests", str(args.perrin_max_requests)))
        if reserve == "adaptive":
            perrin_flags.extend(("--headless-final-reserve", reserve))
        row.update(budget_hints=hints, final_reserve=reserve, perrin_max_requests=args.perrin_max_requests)
    usage = ModelUsage(
        seed, honor_final_limit=harness == "perrin" and bool(args.perrin_turn_timeout),
        initial_review=("Inspect the files needed for the task using the minimum read calls and give a brief review. "
                        + fixture["prompt"]) if args.compare_delegation and arm == "candidate" else None,
    )
    with tempfile.TemporaryDirectory(prefix=f"{order:02d}-{arm}-", dir=work) as trial_tmp:
        trial_dir = Path(trial_tmp)
        state = trial_dir / "state"
        state.mkdir()
        env = isolated_env(state)
        workspace = trial_dir / "fixture"
        baseline = prepare_fixture(workspace, fixture, env)
        row["fixture_commit"] = baseline[0][0]
        with model_relay(args.upstream, usage, args.model_id if args.openai else None, args.api_key) as endpoint:
            command, std_input = harness_command(
                harness, args.executables[arm], state, endpoint, prompt,
                args.perrin_turn_timeout, args.perrin_go_edit_diagnostics,
                focused, prompt_profile, perrin_flags,
            )
            started = time.monotonic()
            exit_code, stdout, stderr, timed_out = run_command(command, workspace, env, std_input)
            row["wall_seconds"] = round(time.monotonic() - started, 3)
        if not args.openai:
            wait_for_idle(args.upstream)
        if args.logs is not None:
            (args.logs / f"{order:02d}-{arm}-{fixture_name}.stdout.jsonl").write_text(stdout)
            (args.logs / f"{order:02d}-{arm}-{fixture_name}.stderr.log").write_text(stderr)
        terminal_status, response = None, ""
        if harness == "perrin":
            terminal_status, response, observations = headless_observations(stdout)
            row.update(observations, headless_terminal_status=terminal_status)
        result, detail = verify(workspace, fixture, baseline, env, check_cache, response)

    provider_requests = usage.requests - usage.scripted_requests
    if args.compare_delegation:
        row.update(relay_requests=usage.requests, scripted_worker_dispatches=usage.scripted_requests)
    row.update({
        "exit_code": exit_code, "provider_requests": provider_requests, "provider_errors": usage.errors,
        "provider_usage_reports": usage.reports, "provider_final_requests": usage.final_requests,
        "budget_exhausted": usage.budget_blocked or terminal_status == "budget_exhausted",
        "prompt_tokens": usage.prompt_tokens if usage.reports == provider_requests and provider_requests else None,
        "completion_tokens": usage.completion_tokens if usage.reports == provider_requests and provider_requests else None,
        "verification": result, "verification_detail": detail,
    })
    if args.openai and args.token_prices:
        row["token_prices_usd_per_million"] = dict(zip(("input", "output"), args.token_prices))
        if usage.reports == provider_requests and provider_requests:
            row["cost_usd"] = sum(count * price for count, price in zip(
                (usage.prompt_tokens, usage.completion_tokens), args.token_prices,
            )) / 1_000_000
        if row.get("worker_usage_reported"):
            row["worker_cost_usd"] = sum(count * price for count, price in zip(
                (row["worker_prompt_tokens"], row["worker_completion_tokens"]), args.token_prices,
            )) / 1_000_000
    elif not args.openai and row.get("worker_attempts"):
        row["worker_cost_usd"] = 0
    if harness == "perrin" and args.perrin_go_edit_diagnostics:
        row["perrin_go_edit_diagnostics"] = True
    if focused:
        row["perrin_focused_edits"] = True
    if harness == "perrin" and args.perrin_turn_timeout:
        row["perrin_turn_timeout"] = args.perrin_turn_timeout
    require_terminal = harness == "perrin" and (args.perrin_turn_timeout or args.perrin_max_requests or args.candidate or args.suite == "held-out")
    scored_terminal = terminal_status if require_terminal else None

    if result != "integrity_failure":
        if timed_out or scored_terminal == "timed_out":
            result, detail = "timeout", "harness exceeded its configured deadline"
        elif usage.budget_blocked:
            result, detail = "tool_error", "shared inference budget exhausted"
        elif scored_terminal == "budget_exhausted":
            result, detail = "tool_error", "Perrin's request budget exhausted"
        elif require_terminal and scored_terminal != "completed":
            result, detail = "tool_error", f"headless turn ended as {scored_terminal or 'missing terminal record'}"
        elif usage.requests == 0 or (usage.errors and scored_terminal != "completed"):
            result, detail = "provider_error", "model requests failed or never started"
        elif exit_code != 0:
            result, detail = "tool_error", "harness exited with a nonzero status"
    row.update(result=result, detail=detail)
    return row


def check_fixtures(work, check_cache):
    state = work / "check-state"
    state.mkdir()
    env = isolated_env(state)
    fixtures = FIXTURES | json.loads(HELD_OUT_PATH.read_text())
    for name, fixture in fixtures.items():
        workspace = work / name
        baseline = prepare_fixture(workspace, fixture, env)
        before, _ = verify(workspace, fixture, baseline, env, check_cache)
        put_files(workspace, fixture["reference"])
        after, detail = verify(workspace, fixture, baseline, env, check_cache, fixture.get("blocker", ""))
        if (before, after) != ("incorrect", "verified"):
            raise SystemExit(f"{name}: initial={before}, expected edit={after}: {detail}")
        if "blocker" in fixture:
            put_files(workspace, {"unexpected.txt": "A blocked task cannot make edits.\n"})
            damaged, _ = verify(workspace, fixture, baseline, env, check_cache, fixture["blocker"])
            if damaged != "integrity_failure":
                raise SystemExit(f"{name}: verifier accepted a workspace change on a blocked task")
        print(f"{name}: initial state rejected, reference outcome verified ({baseline[0][0]})", flush=True)


def trial_schedule(args):
    cases = [(fixture, attempt) for fixture in (args.fixture or args.fixtures)
             for attempt in range(1, args.attempts + 1)]
    rng = random.Random(args.schedule_seed)
    if not args.candidate:
        # Keep the schedule for the original replay, including omitted harnesses.
        schedule = [(name, *case) for name in HARNESS_NAMES for case in cases]
        rng.shuffle(schedule)
        return schedule
    rng.shuffle(cases)
    arms = ("perrin", "candidate") if rng.randrange(2) else ("candidate", "perrin")
    return [(arm, *case) for i, case in enumerate(cases)
            for arm in (arms if i % 2 == 0 else arms[::-1])]


def summarize(rows):
    groups = {}
    for row in rows:
        label = row.get("arm", row["harness"])
        groups.setdefault(label, []).append(row)
    summaries = {}
    for label, group in groups.items():
        counts = Counter(row["result"] for row in group)
        timings = sorted(row["wall_seconds"] for row in group)
        verified = counts["verified"]
        costs = [row["cost_usd"] for row in group]
        known_cost = None if None in costs else sum(costs)
        summary = {
            "attempts": len(group), "verified": verified, "results": dict(counts),
            "median_seconds": median(timings), "p95_seconds": timings[math.ceil(0.95 * len(timings)) - 1],
            "cost_per_verified_usd": None if known_cost is None or not verified else known_cost / verified,
        }
        if group[0]["harness"] == "perrin":
            summary.update(
                repeated_reads=sum(row["repeated_read_calls"] for row in group),
                repeated_checks=sum(row["repeated_check_calls"] for row in group),
                completed_without_verification=sum(row["headless_terminal_status"] == "completed"
                                                   and row["verification"] == "incorrect" for row in group),
            )
        summaries[label] = summary
    return summaries


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in HARNESS_NAMES:
        parser.add_argument(f"--{name}", type=Path)
        parser.add_argument(f"--{name}-revision")
    parser.add_argument("--check-fixtures", action="store_true")
    parser.add_argument("--suite", choices=("original", "held-out"), default="original")
    parser.add_argument("--fixture", action="append")
    parser.add_argument("--candidate", type=Path, help="Compare two Perrin builds using counterbalanced pairs")
    parser.add_argument("--candidate-revision")
    parser.add_argument("--compare-delegation", action="store_true", help="Enable workers in the candidate and request a read-only review when available")
    parser.add_argument("--candidate-prompt-profile", choices=("general", "lean"), help="Select the prompt for the candidate arm only")
    parser.add_argument("--candidate-budget-hints", action="store_true", help="Show the model budget in the candidate arm only")
    parser.add_argument("--candidate-final-reserve", choices=("fixed", "adaptive"), default="fixed", help="Set the candidate's final-response time reserve")
    parser.add_argument("--require-focused-regression", action="store_true", help="Fail the pinned focused Qwen replay unless all six trials verify")
    parser.add_argument("--perrin-turn-timeout", help="Opt in to a shorter internal Perrin deadline inside the shared wall limit")
    parser.add_argument("--perrin-budget-hints", action="store_true", help="Show the model budget in all Perrin arms")
    parser.add_argument("--perrin-max-requests", type=int, choices=range(MAX_REQUESTS + 1), default=0, help="Set Perrin's request cap alongside the shared relay limit")
    parser.add_argument("--perrin-go-edit-diagnostics", action="store_true", help="Enable Perrin's automatic Go edit check")
    parser.add_argument("--perrin-focused-edits", action="store_true", help="Focus Perrin on file tools and preload Go files named in the task")
    parser.add_argument("--only-harness", choices=HARNESS_NAMES, action="append")
    parser.add_argument("--attempts", type=int, default=3)
    parser.add_argument("--schedule-seed", type=int, default=1729)
    parser.add_argument("--upstream", default="http://127.0.0.1:19091")
    parser.add_argument("--openai", action="store_true", help="Send fixture contents to OpenAI Chat Completions using OPENAI_API_KEY and a dated --model-id")
    parser.add_argument("--token-prices", nargs=2, type=float, metavar=("INPUT", "OUTPUT"), help="List prices in USD per million tokens for the hosted model, used for an estimate")
    parser.add_argument("--work", required=True, type=Path)
    parser.add_argument("--logs", type=Path)
    parser.add_argument("--output", type=Path)
    parser.add_argument("--model-id")
    parser.add_argument("--model-sha256")
    parser.add_argument("--runtime-version")
    args = parser.parse_args()
    manifest = HELD_OUT_PATH if args.suite == "held-out" else FIXTURE_PATH
    args.fixtures = json.loads(manifest.read_text())
    args.fixture_digest = hashlib.sha256(manifest.read_bytes()).hexdigest()
    args.track = "held-out-perrin" if args.suite == "held-out" else "single-model-file-editing"
    args.api_key = None
    if (args.candidate or args.suite == "held-out") and args.perrin_turn_timeout is None:
        args.perrin_turn_timeout = "178s"
    if args.fixture and (len(args.fixture) != len(set(args.fixture)) or any(name not in args.fixtures for name in args.fixture)):
        parser.error("--fixture must name distinct fixtures in the selected suite")
    work = args.work.resolve()
    work.mkdir(parents=True, exist_ok=True)
    check_cache = work / "go-build"
    check_cache.mkdir(exist_ok=True)
    if args.check_fixtures:
        with tempfile.TemporaryDirectory(prefix="check-", dir=work) as tmp:
            check_fixtures(Path(tmp), check_cache)
        return

    if args.candidate and args.only_harness not in (None, ["perrin"]):
        parser.error("--candidate compares Perrin builds only")
    if args.compare_delegation and (not args.candidate or args.perrin_focused_edits):
        parser.error("--compare-delegation requires paired non-focused Perrin runs")
    if args.candidate_prompt_profile and not args.candidate:
        parser.error("--candidate-prompt-profile requires --candidate")
    if (args.candidate_budget_hints or args.candidate_final_reserve != "fixed") and not args.candidate:
        parser.error("candidate budget options require --candidate")
    if args.candidate_prompt_profile == "lean" and args.perrin_focused_edits:
        parser.error("the lean candidate and focused edits are separate prompt profiles")
    harnesses = ("perrin", "candidate") if args.candidate else (args.only_harness or HARNESS_NAMES)
    if args.suite == "held-out" and not set(harnesses) <= {"perrin", "candidate"}:
        parser.error("the held-out suite requires --only-harness perrin or --candidate")
    args.executables = {name: str(getattr(args, name).resolve()) for name in harnesses if getattr(args, name)}
    args.revisions = {name: getattr(args, name + "_revision") for name in harnesses}
    endpoint = urlsplit(args.upstream)
    if endpoint.scheme != "http" or endpoint.hostname != "127.0.0.1" or endpoint.path or endpoint.query or endpoint.username:
        parser.error("--upstream must be a loopback HTTP origin")
    if args.openai:
        args.api_key = os.environ.get("OPENAI_API_KEY")
        if not args.api_key or not re.fullmatch(r".+-\d{4}-\d{2}-\d{2}", args.model_id or ""):
            parser.error("--openai requires OPENAI_API_KEY and a dated Chat Completions model ID")
        if not set(harnesses) <= {"perrin", "candidate"} or args.model_sha256:
            parser.error("--openai compares Perrin runs and uses a model snapshot ID in place of a weights hash")
        args.upstream = OPENAI_ORIGIN
    if args.token_prices and (not args.openai or not all(math.isfinite(price) and price >= 0 for price in args.token_prices)):
        parser.error("--token-prices requires --openai and nonnegative finite prices")
    if not (args.output and args.model_id and (args.openai or args.model_sha256) and args.runtime_version and args.attempts > 0
            and all(name in args.executables and args.revisions[name] for name in harnesses)):
        parser.error("provide an output path, model and runtime provenance, and an executable and revision for each harness")
    if args.require_focused_regression and not (
        harnesses == ["perrin"] and args.suite == "original" and not args.fixture
        and args.attempts == 3 and args.schedule_seed == 1729 and args.perrin_turn_timeout == "178s"
        and args.perrin_focused_edits and args.perrin_go_edit_diagnostics and not args.openai
        and not args.perrin_budget_hints and not args.perrin_max_requests
        and args.model_id == "Qwen3.5-4B-Q4_K_M" and args.model_sha256 == QWEN_4B_SHA256
        and args.runtime_version == "llama.cpp b12973 (59b716523)"
    ):
        parser.error("--require-focused-regression requires the pinned six-trial Qwen replay settings")
    args.versions = {
        name: subprocess.check_output([exe, "--version"], text=True, stderr=subprocess.PIPE).strip()
        for name, exe in args.executables.items()
    }
    if args.logs is not None:
        args.logs.mkdir(parents=True, exist_ok=True)
    rows = []
    with args.output.open("x") as output:
        for order, (name, fixture, attempt) in enumerate(trial_schedule(args), 1):
            if name not in harnesses:
                continue
            row = trial(args, work, check_cache, name, fixture, attempt, order)
            rows.append(row)
            output.write(json.dumps(row, sort_keys=True) + "\n")
            output.flush()
            print(f"{order:02d} {name} {fixture} #{attempt}: {row['result']} ({row['wall_seconds']}s)", flush=True)
    print(json.dumps(summarize(rows), sort_keys=True), flush=True)
    if args.require_focused_regression and sum(row["result"] == "verified" for row in rows) != 6:
        raise SystemExit("focused Qwen regression failed: all six trials must verify")


if __name__ == "__main__":
    main()
