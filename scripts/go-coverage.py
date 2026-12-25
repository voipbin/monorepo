#!/usr/bin/env python3
"""Checks the 95% coverage rule for the Go modules a change touches.

The rule is described in docs/conventions/testing.md ("Coverage"). Only
committed content is measured: both sides are exported to a temporary
directory, so the working tree is never read or modified.

  python3 scripts/go-coverage.py                           # origin/main...HEAD
  python3 scripts/go-coverage.py --module bin-tag-manager  # total of one module

Exit codes: 0 the rule is met, 1 it is not met, 2 it could not be measured.
"""
import argparse
import os
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time

TARGET = 95
MODULE_TIMEOUT = "10m"
TOTAL_SECONDS = 30 * 60

# Tests see only these variables. A product variable exported in the caller's
# shell would otherwise change results. Names are listed one by one because a
# "GO" prefix would also let GOOGLE_* credentials through. GOFLAGS is left out
# because it can change what is counted (-coverpkg).
ENV_ALLOWED = (
    "PATH", "HOME", "LANG", "GOPATH", "GOMODCACHE", "GOCACHE",
    "GOPROXY", "GOSUMDB", "GONOSUMDB", "GOPRIVATE", "GOTOOLCHAIN",
)

BLOCK_RE = re.compile(r"^(.+):(\d+)\.(\d+),(\d+)\.(\d+) (\d+) (\d+)$")
HUNK_RE = re.compile(r"^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@")
GENERATED_RE = re.compile(r"^// Code generated .* DO NOT EDIT\.$")
MODULE_RE = re.compile(r'^module\s+"?([^\s"]+)"?', re.M)


class GateError(Exception):
    """The coverage could not be measured."""

    def __init__(self, reason, detail=""):
        super().__init__(detail)
        self.reason = reason


# --------------------------------------------------------------------- files

def is_generated(text):
    for line in text.splitlines():
        if line.startswith("package "):
            return False
        if GENERATED_RE.match(line):
            return True
    return False


def is_counted_path(path):
    """Whether path is hand-written, non-test Go code, judged by its name."""
    parts = path.split("/")
    dirs, name = parts[:-1], parts[-1]
    if not name.endswith(".go") or name.endswith(("_test.go", "_testhook.go", ".pb.go")):
        return False
    if name.startswith(("mock_", "_", ".")):
        return False
    if any(d in ("gens", "testhelper", "logtest", "testdata") or d.startswith(("_", ".")) for d in dirs):
        return False
    return "docsdev/build/" not in path


def has_function_body(text):
    """Whether gofmt-formatted source has a function with a non-empty body."""
    in_signature = False
    for line in text.splitlines():
        if line.startswith("func "):
            if line.rstrip().endswith("{}"):
                continue
            if "{" in line and not line.rstrip().endswith("("):
                return True
            in_signature = True
        elif in_signature and line.rstrip().endswith("{"):
            return True
        elif in_signature and line.startswith((")", "}")):
            in_signature = False
    return False


def code_lines(text):
    """Line numbers that hold something other than blanks and comments."""
    result, state = set(), None  # state: None, "*" (block comment) or "`" (raw string)
    for number, line in enumerate(text.split("\n"), 1):
        i = 0
        while i < len(line):
            if state == "*":
                end = line.find("*/", i)
                if end < 0:
                    break
                state, i = None, end + 2
            elif state == "`":
                result.add(number)
                end = line.find("`", i)
                if end < 0:
                    break
                state, i = None, end + 1
            elif line[i].isspace():
                i += 1
            elif line.startswith("//", i):
                break
            elif line.startswith("/*", i):
                state, i = "*", i + 2
            else:
                result.add(number)
                if line[i] == "`":
                    state, i = "`", i + 1
                elif line[i] in "\"'":
                    quote, i = line[i], i + 1
                    while i < len(line) and line[i] != quote:
                        i += 2 if line[i] == "\\" else 1
                    i += 1
                else:
                    i += 1
    return result


# ----------------------------------------------------------------------- git

def git(*args):
    proc = subprocess.run(["git", *args], stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if proc.returncode != 0:
        raise GateError("git", "git %s: %s" % (args[0], proc.stderr.decode(errors="replace").strip()))
    return proc.stdout.decode(errors="surrogateescape")


class Tree:
    """One commit: its file list, its Go modules and an exported copy."""

    def __init__(self, sha, workdir, name):
        self.sha = sha
        self.root = os.path.join(workdir, name)
        self.files, self.links = set(), set()
        for entry in git("ls-tree", "-r", "-z", sha).split("\0"):
            if entry.startswith("100"):
                self.files.add(entry.split("\t", 1)[1])
            elif entry.startswith("120"):
                self.links.add(entry.split("\t", 1)[1])
        self.modules = {os.path.dirname(f) for f in self.files if os.path.basename(f) == "go.mod"}
        self._text = {}

    def module_of(self, path):
        directory = os.path.dirname(path)
        while True:
            if directory in self.modules:
                return directory
            if not directory:
                return None
            directory = os.path.dirname(directory)

    def text(self, path):
        if path not in self._text:
            self._text[path] = git("show", "%s:%s" % (self.sha, path))
        return self._text[path]

    def is_counted(self, path):
        return path in self.files and is_counted_path(path) and not is_generated(self.text(path))

    def export(self):
        if os.path.isdir(self.root):
            return
        os.makedirs(self.root)
        archive = self.root + ".tar"
        git("archive", "--format=tar", "-o", archive, self.sha)
        subprocess.run(["tar", "-xf", archive, "-C", self.root], check=True)
        os.remove(archive)


def changed_files(base, head):
    """[(status letter, old path or None, new path or None)]"""
    fields = git("diff-tree", "-r", "-M", "-l0", "--name-status", "-z", base, head).split("\0")
    result, i = [], 0
    while i < len(fields) and fields[i]:
        status = fields[i][0]
        if status in "RC":
            result.append((status, fields[i + 1], fields[i + 2]))
            i += 3
        else:
            path = fields[i + 1]
            result.append((status, None if status == "A" else path, None if status == "D" else path))
            i += 2
    return result


def parse_added_lines(patch):
    """{path: set(line numbers)} from a -U0 patch."""
    result, path, old_left, new_left, number = {}, None, 0, 0, 0
    for line in patch.split("\n"):
        if old_left or new_left:
            if line.startswith("+"):
                if path:
                    result.setdefault(path, set()).add(number)
                number, new_left = number + 1, new_left - 1
            elif line.startswith("-"):
                old_left -= 1
            continue
        hunk = HUNK_RE.match(line)
        if hunk:
            old_left, new_left = (int(hunk.group(g) or 1) for g in (1, 3))
            number = int(hunk.group(2))
        elif line.startswith("+++ "):
            name = line[4:].rstrip("\t")
            if name.startswith('"'):
                raise GateError("git", "unsupported file name: %s" % name)
            path = name[2:] if name.startswith("b/") else None
    return result


def added_lines(base, head):
    # --text keeps a "-diff" git attribute from hiding a file's lines.
    return parse_added_lines(git(
        "-c", "core.quotePath=false", "diff-tree", "-r", "-p", "-M", "-l0", "-U0", "--text",
        "--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", base, head))


def touched_modules(changes, base, head):
    """Modules of head that are new or whose Go files or testdata the change touches."""
    found = head.modules - base.modules
    for _, old, new in changes:
        for tree, path in ((base, old), (head, new)):
            if path and (path.endswith(".go") or "testdata" in path.split("/")[:-1]):
                found.add(tree.module_of(path))
    return sorted(m for m in found if m is not None and m in head.modules)


def base_module(module, changes, base, head):
    """The directory module had in base, or None when it is new."""
    if module in base.modules:
        return module
    total = sum(1 for f in head.files if f.endswith(".go") and head.module_of(f) == module)
    sources = {}
    for status, old, new in changes:
        if status == "R" and new.endswith(".go") and head.module_of(new) == module:
            source = base.module_of(old)
            sources[source] = sources.get(source, 0) + 1
    for source, count in sources.items():
        if source is not None and source not in head.modules and count * 2 > total:
            return source
    return None


# ------------------------------------------------------------------ profiles

def parse_profile(text, module_name, module_dir):
    """{path: {(line, col, end line, end col): (statements, executed)}}"""
    result = {}
    for line in text.splitlines():
        match = BLOCK_RE.match(line)
        if not match or not match.group(1).startswith(module_name + "/"):
            continue
        path = os.path.join(module_dir, match.group(1)[len(module_name) + 1:])
        position = tuple(int(match.group(g)) for g in range(2, 6))
        blocks = result.setdefault(path, {})
        seen = blocks.get(position, (0, False))[1]
        blocks[position] = (int(match.group(6)), seen or int(match.group(7)) > 0)
    return result


def merge(first, second, both):
    """Combines two runs of the same tree. both: executed only if it was in both runs."""
    result = {}
    for path in set(first) | set(second):
        a, b = first.get(path, {}), second.get(path, {})
        result[path] = {}
        for position in set(a) | set(b):
            runs = [r[position][1] if position in r else False for r in (a, b)]
            result[path][position] = ((a.get(position) or b.get(position))[0], all(runs) if both else any(runs))
    return result


def statements(profile):
    """(executed, total)"""
    blocks = [b for blocks in profile.values() for b in blocks.values()]
    return sum(n for n, executed in blocks if executed), sum(n for n, _ in blocks)


def drop_unreachable(profile, ranges, changed_code):
    """Removes unexecuted blocks that a declared range and a changed code line both touch."""
    kept, dropped = {}, []
    for path, blocks in profile.items():
        kept[path] = {}
        for position, (count, executed) in blocks.items():
            start, end = position[0], position[2]
            declared = any(p == path and s <= end and start <= e for p, s, e in ranges)
            if (declared and count and not executed
                    and any(start <= n <= end for n in changed_code.get(path, ()))):
                dropped.append((path, start, end, count))
            else:
                kept[path][position] = (count, executed)
    return kept, sorted(dropped)


def changed_line_coverage(profile, changed_code):
    """(executed lines, coverable lines, {path: unexecuted lines}, files missing from the profile)"""
    covered, coverable, missed, absent = 0, 0, {}, []
    for path in sorted(changed_code):
        if path not in profile:
            absent.append(path)
            continue
        for number in sorted(changed_code[path]):
            hits = [executed for (start, _, end, _), (count, executed) in profile[path].items()
                    if count and start <= number <= end]
            if not hits:
                continue
            coverable += 1
            if all(hits):
                covered += 1
            else:
                missed.setdefault(path, []).append(number)
    return covered, coverable, missed, absent


def meets_target(covered, total):
    return covered * 100 >= total * TARGET


def module_passes(head, base, base_first):
    """head, base: (executed, total). base is None for a new module.

    base_first is the first measurement of base. It alone decides whether the
    module was already at the target, so a repeated run cannot relax the rule.
    """
    if meets_target(*head):
        return True
    if base is None or meets_target(*base_first):
        return False
    return head[0] * base[1] >= base[0] * head[1] or head[1] - head[0] <= base[1] - base[0]


# --------------------------------------------------------------------- tests

class Runner:
    def __init__(self, workdir):
        self.workdir = workdir
        self.deadline = time.monotonic() + TOTAL_SECONDS
        self.env = {k: os.environ[k] for k in ENV_ALLOWED if k in os.environ}
        self.env["TMPDIR"] = workdir  # a killed "go test" leaves its build directory behind
        self.process = None

    def kill(self):
        if self.process:
            try:
                os.killpg(self.process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            self.process.wait()
            self.process = None

    def _go_test(self, directory, profile, log):
        with open(log, "wb") as out:
            self.process = subprocess.Popen(
                ["go", "test", "-count=1", "-timeout", MODULE_TIMEOUT, "-coverprofile", profile, "./..."],
                cwd=directory, env=self.env, stdin=subprocess.DEVNULL, stdout=out, stderr=out,
                start_new_session=True)
            try:
                return self.process.wait(timeout=max(0, self.deadline - time.monotonic()))
            except subprocess.TimeoutExpired:
                raise GateError("timeout", "the whole check exceeded %d minutes" % (TOTAL_SECONDS // 60))
            finally:
                self.kill()

    def measure(self, tree, module):
        """Profile of the counted files of module. Retries once when tests fail."""
        tree.export()
        profile, log = (os.path.join(self.workdir, n) for n in ("cover.out", "test.log"))
        directory = os.path.join(tree.root, module)
        for _ in range(2):
            if os.path.exists(profile):
                os.remove(profile)
            if self._go_test(directory, profile, log) == 0:
                break
        else:
            with open(log, errors="replace") as f:
                lines = f.read().splitlines()
            picked = [l for l in lines if re.match(r"\s*--- FAIL|FAIL\s|panic:|\S+\.go:\d+:\d+: ", l)]
            raise GateError("tests-failed", "%s at %s\n%s" % (
                module, tree.sha[:12], "\n".join((picked or lines)[-40:])))
        text = ""
        if os.path.exists(profile):
            with open(profile) as f:
                text = f.read()
        name = MODULE_RE.search(tree.text(os.path.join(module, "go.mod")))
        if not name:
            raise GateError("internal", "no module line in %s/go.mod" % module)
        blocks = parse_profile(text, name.group(1), module)
        # A file can be missing although every test passed: a build constraint,
        # or a TestMain that never calls m.Run. Its code would silently not count.
        missing = [f for f in sorted(tree.links) if is_counted_path(f) and tree.module_of(f) == module]
        missing += [f for f in sorted(tree.files)
                    if f not in blocks and is_counted_path(f) and tree.module_of(f) == module
                    and tree.is_counted(f) and has_function_body(tree.text(f))]
        if missing:
            raise GateError("incomplete-profile", "not in the coverage profile:\n  " + "\n  ".join(missing))
        return {path: b for path, b in blocks.items() if tree.is_counted(path)}


# -------------------------------------------------------------------- output

def percent(covered, total):
    # Truncated, so a value below the target is never displayed as the target.
    return "%d.%02d%%" % divmod(covered * 10000 // total, 100) if total else "n/a"


def line_ranges(numbers):
    spans = []
    for n in numbers:
        if spans and spans[-1][1] == n - 1:
            spans[-1][1] = n
        else:
            spans.append([n, n])
    return ", ".join("%d" % a if a == b else "%d-%d" % (a, b) for a, b in spans)


def parse_range(value):
    match = re.match(r"^(.+):(\d+)(?:-(\d+))?$", value)
    if not match:
        raise argparse.ArgumentTypeError("expected FILE:START-END, got %r" % value)
    return match.group(1), int(match.group(2)), int(match.group(3) or match.group(2))


# ---------------------------------------------------------------------- gate

class Gate:
    def __init__(self, base, head, runner, unreachable):
        self.base, self.head, self.runner, self.unreachable = base, head, runner, unreachable
        self.changes = changed_files(base.sha, head.sha)
        self.modules = touched_modules(self.changes, base, head)
        self.changed_code = {path: lines & code_lines(head.text(path))
                             for path, lines in added_lines(base.sha, head.sha).items() if head.is_counted(path)}
        self.head_profiles, self.base_profiles, self.base_first, self.base_errors = {}, {}, {}, {}

    def measure_base(self, module):
        """Base matters only while head is below the target, so it is measured lazily."""
        source = base_module(module, self.changes, self.base, self.head)
        if source is None:
            return
        try:
            self.base_profiles[module] = self.runner.measure(self.base, source)
            self.base_first[module] = statements(self.base_profiles[module])
        except GateError as error:
            if error.reason in ("timeout", "interrupted"):
                raise
            self.base_errors[module] = error

    def evaluate(self):
        merged, rows, dropped, failed = {}, [], [], []
        for module in self.modules:
            profile, removed = drop_unreachable(self.head_profiles[module], self.unreachable, self.changed_code)
            merged.update(profile)
            dropped += removed
            head = statements(profile)
            if (not meets_target(*head) and module not in self.base_errors
                    and module not in self.base_profiles):
                self.measure_base(module)
            base = statements(self.base_profiles[module]) if module in self.base_profiles else None
            if module in self.base_errors and not meets_target(*head):
                verdict = "base-unmeasured"
            elif module_passes(head, base, self.base_first.get(module)):
                verdict = "pass"
            else:
                verdict = "FAIL"
                failed.append(module)
            rows.append((module, base, head, sum(r[3] for r in removed), verdict))
        lines = changed_line_coverage(merged, self.changed_code)
        return dict(rows=rows, dropped=dropped, failed=failed, lines=lines,
                    lines_ok=meets_target(*lines[:2]))

    def run(self):
        for module in self.modules:
            self.head_profiles[module] = self.runner.measure(self.head, module)
        result = self.evaluate()
        if result["lines_ok"] and not result["failed"]:
            return result
        # Some tests execute slightly different code on each run. Measure once
        # more and give the change the benefit of the difference.
        try:
            for module in self.modules if not result["lines_ok"] else result["failed"]:
                again = self.runner.measure(self.head, module)
                self.head_profiles[module] = merge(self.head_profiles[module], again, both=False)
            for module in result["failed"]:
                if module in self.base_profiles:
                    source = base_module(module, self.changes, self.base, self.head)
                    again = self.runner.measure(self.base, source)
                    self.base_profiles[module] = merge(self.base_profiles[module], again, both=True)
            return self.evaluate()
        except GateError as error:
            if error.reason == "interrupted":
                raise
            print("note: the repeated measurement failed (%s), using the first one" % error.reason)
            return result

    def report(self, result):
        """Prints the result and returns the state: PASS, FAIL or ERROR."""
        print("%-32s %18s %18s %12s  %s" % ("module", "base", "head", "unreachable", "result"))
        for module, base, head, removed, verdict in result["rows"]:
            shown = ["-" if v is None else "%s %d/%d" % (percent(*v), *v) for v in (base, head)]
            print("%-32s %18s %18s %12d  %s" % (module, *shown, removed, verdict))
        covered, coverable, missed, absent = result["lines"]
        print("changed lines: %s %d/%d  %s" % (
            percent(covered, coverable), covered, coverable, "pass" if result["lines_ok"] else "FAIL"))
        for path, numbers in missed.items():
            print("  not executed: %s:%s" % (path, line_ranges(numbers)))
        for path in absent:
            print("  no statements: %s" % path)
        for _, old, new in self.changes:
            if old and new and self.base.is_counted(old) and not self.head.is_counted(new):
                print("  no longer counted: %s" % new)
        for path, start, end, count in result["dropped"]:
            print("  left out as unreachable: %s:%d-%d (%d statements)" % (path, start, end, count))
        if result["failed"] or not result["lines_ok"]:
            return "FAIL"
        if any(row[4] == "base-unmeasured" for row in result["rows"]):
            for error in self.base_errors.values():
                print(error)
            print("reason: base-unmeasured")
            return "ERROR"
        return "PASS"


class Parser(argparse.ArgumentParser):
    def error(self, message):
        raise GateError("usage", message)


def interrupted(signum, _frame):
    raise GateError("interrupted", "stopped by signal %d" % signum)


def main(argv):
    base_sha = head_sha = "-"
    summary = "changed=0/0 unreachable=0"
    module_mode = False
    workdir = runner = None
    try:
        for number in (signal.SIGTERM, signal.SIGINT, signal.SIGHUP):
            if signal.getsignal(number) != signal.SIG_IGN:  # for example under nohup
                signal.signal(number, interrupted)
        parser = Parser(description="Checks the coverage rule in docs/conventions/testing.md.")
        parser.add_argument("--base", default="origin/main",
                            help="branch the change will be merged into (default: %(default)s)")
        parser.add_argument("--head", default="HEAD", help="commit to check (default: %(default)s)")
        parser.add_argument("--module", help="print the coverage of one module and stop")
        parser.add_argument("--unreachable", action="append", default=[], type=parse_range,
                            metavar="FILE:START-END", help="leave out changed code no test can reach")
        args = parser.parse_args(argv)
        module_mode = args.module is not None
        # The script may be run from a copy outside the repository.
        os.chdir(git("rev-parse", "--show-toplevel").rstrip("\n"))
        head_sha = git("rev-parse", "--verify", args.head + "^{commit}").strip()
        if git("status", "--porcelain").strip():
            print("note: uncommitted changes are not measured")
        workdir = tempfile.mkdtemp(prefix="go-coverage-")
        runner = Runner(workdir)
        head = Tree(head_sha, workdir, "head")

        if module_mode:
            module = os.path.normpath(args.module)
            if module not in head.modules:
                raise GateError("usage", "%s is not a Go module" % module)
            total = statements(runner.measure(head, module))
            print("%s %s %d/%d" % (module, percent(*total), *total))
            return 0 if meets_target(*total) else 1

        try:
            base_sha = git("merge-base", args.base, head_sha).strip()
        except GateError as error:
            raise GateError("git", "%s\nno common ancestor with %s: fetch it with its full history" % (error, args.base))
        gate = Gate(Tree(base_sha, workdir, "base"), head, runner, args.unreachable)
        if gate.modules:
            result = gate.run()
            state = gate.report(result)
            summary = "changed=%d/%d unreachable=%d" % (*result["lines"][:2], len(result["dropped"]))
        else:
            print("no Go module changed")
            state = "PASS"
    except Exception as error:  # an uncaught exception would exit 1, which means "not met"
        print("%s\nreason: %s" % (error, error.reason if isinstance(error, GateError) else "internal"))
        state = "ERROR"
    finally:
        for number in (signal.SIGTERM, signal.SIGINT, signal.SIGHUP):
            signal.signal(number, signal.SIG_IGN)
        if runner:
            runner.kill()
        if workdir:
            shutil.rmtree(workdir, ignore_errors=True)
    if not module_mode:
        print("COVERAGE-GATE: %s head=%s base=%s %s" % (state, head_sha[:12], base_sha[:12], summary))
    return {"PASS": 0, "FAIL": 1, "ERROR": 2}[state]


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
