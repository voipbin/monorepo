"""Tests for scripts/go-coverage.py.

Run from the repository root (needs git and go):
  python3 -m unittest discover -s scripts/tests -p 'test_go_coverage.py'
"""
import glob
import importlib.util
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unittest

SCRIPT = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "go-coverage.py")
sys.dont_write_bytecode = True
_spec = importlib.util.spec_from_file_location("go_coverage", SCRIPT)
gc = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(gc)


class DecisionTest(unittest.TestCase):
    def test_meets_target_compares_integers(self):
        for covered, total, want in ((95, 100, True), (94, 100, False), (1900, 2000, True),
                                     (1899, 2000, False), (0, 0, True)):
            self.assertEqual(gc.meets_target(covered, total), want, (covered, total))

    def test_percent_never_rounds_up_to_the_target(self):
        self.assertEqual(gc.percent(94999, 100000), "94.99%")
        self.assertEqual(gc.percent(0, 0), "n/a")

    def test_module_passes(self):
        cases = (
            ("new module below", (94, 100), None, None, False),
            ("new module at target", (95, 100), None, None, True),
            ("base at target, head below", (94, 100), (95, 100), (95, 100), False),
            ("base above target, head at target", (95, 100), (99, 100), (99, 100), True),
            ("base below, same", (80, 100), (80, 100), (80, 100), True),
            ("base below, lower percentage", (79, 100), (80, 100), (80, 100), False),
            ("base below, higher percentage with more uncovered", (170, 200), (80, 100), (80, 100), True),
            ("base below, covered code deleted", (30, 50), (80, 100), (80, 100), True),
            ("repeated base run cannot relax the rule", (94, 100), (94, 100), (95, 100), False),
        )
        for name, head, base, base_first, want in cases:
            with self.subTest(name):
                self.assertEqual(gc.module_passes(head, base, base_first), want)

    def test_merge(self):
        a = {"f": {(1, 1, 2, 1): (1, True), (3, 1, 4, 1): (1, False)}}
        b = {"f": {(1, 1, 2, 1): (1, False), (3, 1, 4, 1): (1, False)}}
        self.assertEqual(gc.statements(gc.merge(a, b, both=False)), (1, 2))
        self.assertEqual(gc.statements(gc.merge(a, b, both=True)), (0, 2))

    def test_drop_unreachable_needs_a_changed_line(self):
        profile = {"f": {(1, 1, 3, 1): (1, False), (5, 1, 7, 1): (2, False), (9, 1, 9, 9): (1, True)}}
        kept, dropped = gc.drop_unreachable(profile, [("f", 1, 9)], {"f": {6, 9}})
        self.assertEqual(dropped, [("f", 5, 7, 2)])
        self.assertEqual(gc.statements(kept), (1, 2))

    def test_changed_line_needs_every_block_on_it(self):
        profile = {"f": {(1, 1, 2, 9): (1, True), (2, 10, 3, 1): (1, False), (4, 1, 4, 9): (0, False)}}
        self.assertEqual(gc.changed_line_coverage(profile, {"f": {1, 2, 3, 4}, "g": {1}}),
                         (1, 3, {"f": [2, 3]}, ["g"]))


class FakeRunner:
    """Returns (or raises) the prepared results of a tree, in order."""

    def __init__(self, **results):
        self.results = results
        self.calls = []

    def measure(self, tree, module):
        self.calls.append((tree, module))
        result = self.results[tree].pop(0)
        if isinstance(result, Exception):
            raise result
        return {"f": {(n, 1, n, 9): (1, n not in result) for n in range(1, 101)}}


class RepeatTest(unittest.TestCase):
    """A 100-statement module; a result is the set of its unexecuted lines."""

    def run_gate(self, head, base, changed=()):
        gate = gc.Gate.__new__(gc.Gate)
        gate.base, gate.head, gate.changes, gate.modules = "base", "head", [], ["m"]
        gate.unreachable, gate.changed_code = [], {"f": set(changed)}
        gate.head_profiles, gate.base_profiles, gate.base_first, gate.base_errors = {}, {}, {}, {}
        gate.runner = FakeRunner(head=head, base=base)
        original, gc.base_module = gc.base_module, lambda *_: "old"
        try:
            result = gate.run()
        finally:
            gc.base_module = original
        self.assertEqual((head, base), ([], []), "a prepared measurement was not used")
        self.assertLessEqual(set(gate.runner.calls), {("head", "m"), ("base", "old")})
        return result["rows"][0][4], result["lines_ok"]

    def test_module_only_failure_is_measured_again(self):
        ten, eleven = set(range(1, 11)), set(range(1, 12))
        self.assertEqual(self.run_gate([eleven, ten], [ten, ten]), ("pass", True))
        self.assertEqual(self.run_gate([eleven, eleven], [ten, ten]), ("FAIL", True))

    def test_base_counts_only_what_both_runs_executed(self):
        ten, eleven = set(range(1, 11)), set(range(1, 12))
        self.assertEqual(self.run_gate([eleven, eleven], [ten, eleven]), ("pass", True))

    def test_repeated_base_does_not_relax_the_rule(self):
        five, six = set(range(1, 6)), set(range(1, 7))
        self.assertEqual(self.run_gate([six, six], [five, six]), ("FAIL", True))

    def test_only_the_failed_module_is_measured_again(self):
        gate = gc.Gate.__new__(gc.Gate)
        gate.head, gate.modules, gate.head_profiles, gate.base_profiles = "head", ["m", "n"], {}, {}
        gate.runner = FakeRunner(head=[{1}, {1}, {1}])
        gate.evaluate = lambda: dict(lines_ok=True, failed=["n"])
        gate.run()
        self.assertEqual(gate.runner.calls, [("head", "m"), ("head", "n"), ("head", "n")])

    def test_failed_repeat_keeps_the_first_result(self):
        for reason in ("timeout", "tests-failed"):
            self.assertEqual(self.run_gate([{1}, gc.GateError(reason)], [], changed=[1]), ("pass", False))

    def test_interruption_and_timeout_are_not_swallowed(self):
        many = set(range(1, 50))
        for reason, head, base in (("interrupted", [{1}, gc.GateError("interrupted")], []),
                                   ("interrupted", [many], [gc.GateError("interrupted")]),
                                   ("timeout", [many], [gc.GateError("timeout")])):
            with self.assertRaises(gc.GateError) as caught:
                self.run_gate(head, base, changed=[1])
            self.assertEqual(caught.exception.reason, reason)


class FakeTree:
    module_of = gc.Tree.module_of

    def __init__(self, *files):
        self.files = set(files)
        self.modules = {os.path.dirname(f) for f in files if f.endswith("go.mod")}


class BaseModuleTest(unittest.TestCase):
    def test_base_module(self):
        base = FakeTree("a/go.mod", "a/x.go", "a/y.go")
        moved = [("R", "a/x.go", "b/x.go")]
        cases = (
            ("more than half moved", FakeTree("b/go.mod", "b/x.go"), moved, "a"),
            ("exactly half moved", FakeTree("b/go.mod", "b/x.go", "b/new.go"), moved, None),
            ("the old module still exists", FakeTree("a/go.mod", "a/y.go", "b/go.mod", "b/x.go"), moved, None),
        )
        for name, head, changes, want in cases:
            with self.subTest(name):
                self.assertEqual(gc.base_module("b", changes, base, head), want)
        self.assertEqual(gc.base_module("a", [], base, base), "a")

    def test_touched_modules(self):
        base = FakeTree("a/go.mod", "a/x.go", "b/go.mod")
        head = FakeTree("a/go.mod", "a/x.go", "b/go.mod", "a/sub/go.mod")
        for path, want in (("a/testdata/x.json", ["a", "a/sub"]), ("a/x.go", ["a", "a/sub"]), ("b/README.md", ["a/sub"])):
            self.assertEqual(gc.touched_modules([("M", path, path)], base, head), want, path)


class ParsingTest(unittest.TestCase):
    def test_is_counted_path(self):
        for path, want in (
                ("bin-a/pkg/x/main.go", True), ("bin-a/pkg/x/main_test.go", False),
                ("bin-a/pkg/x/mock_main.go", False), ("bin-a/gens/x/main.go", False),
                ("bin-a/x.pb.go", False), ("bin-a/pkg/testhelper/x.go", False),
                ("bin-a/pkg/logtest/x.go", False), ("bin-a/x_testhook.go", False),
                ("bin-a/testdata/x.go", False), ("bin-a/_old/x.go", False), ("bin-a/x.md", False)):
            self.assertEqual(gc.is_counted_path(path), want, path)

    def test_is_generated(self):
        self.assertTrue(gc.is_generated("// Code generated by x. DO NOT EDIT.\npackage a\n"))
        self.assertFalse(gc.is_generated("package a\n// Code generated by x. DO NOT EDIT.\n"))

    def test_has_function_body(self):
        for text, want in (
                ("package a\ntype T struct {\n}\n", False),
                ("package a\nfunc f() {}\n", False),
                ("package a\nfunc f() {\n\tg()\n}\n", True),
                ("package a\nfunc f() { g() }\n", True),
                ("package a\nfunc f(\n\ta int,\n) error {\n\treturn nil\n}\n", True),
                ("package a\nfunc f(a int,\n\tb int) int {\n\treturn a\n}\n", True),
                ("package a\nfunc f(\n\ta interface{},\n) {}\n", False)):
            self.assertEqual(gc.has_function_body(text), want, text)

    def test_code_lines(self):
        text = "a := 1 // x\n// comment\n\n/* one\ntwo */\nb := \"/*\"\nc := `raw\n// still raw\n`\nd := '\"' /* x */\n"
        self.assertEqual(gc.code_lines(text), {1, 6, 7, 8, 9, 10})

    def test_parse_added_lines(self):
        patch = ("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n-x\n+++ b/fake.go\n+y\n"
                 "@@ -9,2 +10,0 @@\n-p\n-q\ndiff --git a/b.go b/b.go\ndeleted file mode 100644\n"
                 "--- a/b.go\n+++ /dev/null\n@@ -1 +0,0 @@\n-z\n")
        self.assertEqual(gc.parse_added_lines(patch), {"a.go": {1, 2}})
        with self.assertRaises(gc.GateError):
            gc.parse_added_lines('+++ "b/a\\"b.go"\n@@ -0,0 +1 @@\n+x\n')


FUNC = "func {0}(a int) int {{\n\tif a > 0 {{\n\t\treturn 1\n\t}}\n\treturn 0\n}}\n"
TEST = "func Test{0}(t *testing.T) {{\n\tif {0}(1) != 1 || {0}(0) != 0 {{\n\t\tt.Fatal(\"wrong\")\n\t}}\n}}\n"
TEST_HEAD = "package p\n\nimport \"testing\"\n\n"


def source(*names):
    return "package p\n\n" + "\n".join(FUNC.format(n) for n in names)


def tests(*names):
    return TEST_HEAD + "\n".join(TEST.format(n) for n in names)


@unittest.skipUnless(shutil.which("go") and shutil.which("git"), "needs go and git")
class EndToEndTest(unittest.TestCase):
    """Runs the script from outside the repository, against a small one."""

    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="go-coverage-test-")
        self.addCleanup(shutil.rmtree, self.tmp, ignore_errors=True)
        self.repo = os.path.join(self.tmp, "repo")
        self.work = os.path.join(self.tmp, "work")
        os.makedirs(self.repo)
        os.makedirs(self.work)
        self.script = shutil.copy(SCRIPT, self.tmp)
        self.git("init", "-q", "-b", "main")
        # full: 100%. half: Alpha is tested, Beta is not (3 of 6 statements).
        self.write("full/go.mod", "module example/full\n\ngo 1.21\n")
        self.write("full/p/a.go", source("Alpha", "Beta"))
        self.write("full/p/a_test.go", tests("Alpha"))
        self.write("full/p/b_test.go", tests("Beta"))
        self.write("half/go.mod", "module example/half\n\ngo 1.21\n")
        self.write("half/p/a.go", source("Alpha"))
        self.write("half/p/b.go", source("Beta"))
        self.write("half/p/a_test.go", tests("Alpha"))
        self.commit()
        self.git("branch", "base")

    def git(self, *args):
        subprocess.run(["git", "-c", "user.name=t", "-c", "user.email=t@example.com", *args],
                       cwd=self.repo, check=True, stdout=subprocess.DEVNULL)

    def write(self, path, text):
        path = os.path.join(self.repo, path)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            f.write(text)

    def commit(self):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", "x")

    def env(self):
        return dict(os.environ, TMPDIR=self.work, SHOULD_NOT_LEAK="1", GOFLAGS="-coverpkg=./...")

    def gate(self, want, *args, commit=True):
        if commit:
            self.commit()
        proc = subprocess.run([sys.executable, self.script, "--base", "base", *args], cwd=self.repo,
                              env=self.env(), stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        last = proc.stdout.rstrip("\n").split("\n")[-1]
        self.assertEqual((proc.returncode, last.split()[1]), want, proc.stdout)
        self.assertEqual(os.listdir(self.work), [], "temporary files were left behind")
        return proc.stdout

    PASS, FAIL, ERROR = (0, "PASS"), (1, "FAIL"), (2, "ERROR")

    def test_tested_change_passes(self):
        self.write("full/p/c.go", source("Gamma"))
        self.write("full/p/c_test.go", tests("Gamma"))
        self.assertIn("changed=5/5", self.gate(self.PASS))

    def test_untested_change_fails_and_lists_the_lines(self):
        self.write("full/p/c.go", source("Gamma"))
        self.assertIn("not executed: full/p/c.go:3-7", self.gate(self.FAIL))

    def test_untested_change_fails_in_a_module_below_target(self):
        self.write("half/p/c.go", source("Gamma"))
        self.gate(self.FAIL)

    def test_deleted_test_fails(self):
        os.remove(os.path.join(self.repo, "full/p/b_test.go"))
        self.gate(self.FAIL)

    def test_deleted_test_fails_in_a_module_below_target(self):
        os.remove(os.path.join(self.repo, "half/p/a_test.go"))
        self.gate(self.FAIL)

    def test_disabled_test_file_fails(self):
        self.git("mv", "full/p/b_test.go", "full/p/b_test.go.disabled")
        self.gate(self.FAIL)

    def test_deleted_covered_code_passes_below_target(self):
        os.remove(os.path.join(self.repo, "half/p/a.go"))
        os.remove(os.path.join(self.repo, "half/p/a_test.go"))
        self.gate(self.PASS)

    def test_pure_move_passes_and_measures_both_modules(self):
        self.git("mv", "half/p/b.go", "half/p/moved.go")
        self.assertIn("changed=0/0", self.gate(self.PASS))
        self.git("mv", "half/p/a.go", "full/p/fromhalf.go")
        self.git("mv", "half/p/a_test.go", "full/p/fromhalf_test.go")
        self.write("full/p/a.go", source("Beta"))
        os.remove(os.path.join(self.repo, "full/p/a_test.go"))
        output = self.gate(self.PASS)
        self.assertRegex(output, r"(?m)^full ")
        self.assertRegex(output, r"(?m)^half ")

    def test_renamed_module_is_compared_with_its_old_directory(self):
        self.git("mv", "half", "renamed")
        self.gate(self.PASS)

    def test_replaced_module_is_new(self):
        shutil.rmtree(os.path.join(self.repo, "half"))
        self.write("other/go.mod", "module example/other\n\ngo 1.21\n")
        self.write("other/p/x.go", "package p\n\nfunc X() string {\n\treturn \"unrelated\"\n}\n")
        self.gate(self.FAIL)

    def test_deleted_module_and_documents_are_not_measured(self):
        shutil.rmtree(os.path.join(self.repo, "half"))
        self.write("README.md", "x\n")
        self.assertIn("no Go module changed", self.gate(self.PASS))

    def test_generated_code_is_not_counted(self):
        self.write("full/p/gen.go", "// Code generated by x. DO NOT EDIT.\n\n" + source("Gamma"))
        self.write("full/p/mock_x.go", source("Delta"))
        self.assertIn("changed=0/0", self.gate(self.PASS))
        self.write("full/p/b.go", "// Code generated by x. DO NOT EDIT.\n\n" + source("Epsilon"))
        self.commit()
        self.git("branch", "-f", "base")
        self.write("full/p/a.go", "// Code generated by x. DO NOT EDIT.\n\n" + source("Alpha", "Beta"))
        self.assertIn("no longer counted: full/p/a.go", self.gate(self.PASS))

    def test_linked_source_is_never_a_pass(self):
        self.write("shared/c.txt", source("Gamma"))
        os.symlink("../../shared/c.txt", os.path.join(self.repo, "full/p/c.go"))
        self.assertIn("reason: incomplete-profile", self.gate(self.ERROR))

    def test_flaky_test_is_run_again(self):
        marker = os.path.join(self.tmp, "ran")
        self.write("full/p/f_test.go", (
            "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestF(t *testing.T) {\n"
            "\tif _, err := os.Stat(\"%s\"); err != nil {\n\t\t_ = os.WriteFile(\"%s\", nil, 0o600)\n"
            "\t\tt.Fatal(\"first run\")\n\t}\n}\n") % (marker, marker))
        self.gate(self.PASS)

    def test_broken_tests_are_never_a_pass(self):
        for name, body in (
                ("assertion", "func TestX(t *testing.T) {\n\tt.Fatal(\"x\")\n}\n"),
                ("compile", "func TestX(t *testing.T) {\n\tundefined()\n}\n"),
                ("panic", "func TestX(t *testing.T) {\n\tpanic(\"x\")\n}\n"),
                ("goroutine panic", "func TestX(t *testing.T) {\n\tgo func() { panic(\"x\") }()\n\tselect {}\n}\n")):
            with self.subTest(name):
                self.write("full/p/x_test.go", TEST_HEAD + body)
                self.assertIn("reason: tests-failed", self.gate(self.ERROR))

    def test_code_missing_from_the_profile_is_never_a_pass(self):
        self.write("full/q/q.go", source("Gamma").replace("package p", "//go:build special\n\npackage q"))
        self.assertIn("full/q/q.go", self.gate(self.ERROR))
        self.write("full/q/q.go", source("Gamma").replace("package p", "package q"))
        self.write("full/q/q_test.go", "package q\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\n"
                                       "func TestMain(m *testing.M) {\n\tos.Exit(0)\n}\n")
        self.assertIn("reason: incomplete-profile", self.gate(self.ERROR))

    def test_hidden_from_diff_and_archive(self):
        self.write(".gitattributes", "*.go -diff\nc.go export-ignore\n")
        self.write("full/p/c.go", source("Gamma"))
        self.assertIn("full/p/c.go", self.gate(self.ERROR))
        self.write(".gitattributes", "*.go -diff\n")
        self.assertIn("changed=0/5", self.gate(self.FAIL))

    def test_unreachable(self):
        self.write("full/p/c.go", source("Gamma"))
        output = self.gate(self.PASS, "--unreachable", "full/p/c.go:3-8")
        self.assertIn("left out as unreachable: full/p/c.go:3-4 (1 statements)", output)
        self.assertRegex(output, r"unreachable=3$")

    def test_comment_does_not_make_old_code_unreachable(self):
        self.write("half/p/b.go", source("Beta").replace("\t\treturn 1\n", "\t\t// note\n\t\treturn 1\n"))
        output = self.gate(self.PASS, "--unreachable", "half/p/b.go:1-99")
        self.assertRegex(output, r"changed=0/0 unreachable=0$")
        self.assertNotIn("no longer counted", output)

    def test_a_package_counts_only_its_own_tests(self):
        self.write("full/q/q.go", source("Gamma").replace("package p", "package q"))
        self.write("full/p/q_test.go", "package p\n\nimport (\n\t\"testing\"\n\n\t\"example/full/q\"\n)\n\n"
                                       "func TestQ(t *testing.T) {\n\tif q.Gamma(1)+q.Gamma(0) != 1 {\n\t\tt.Fatal()\n\t}\n}\n")
        self.assertIn("changed=0/5", self.gate(self.FAIL))

    def test_base_with_failing_tests(self):
        self.write("half/p/x_test.go", TEST_HEAD + "func TestX(t *testing.T) {\n\tt.Fatal(\"x\")\n}\n")
        self.commit()
        self.git("branch", "-f", "base")
        os.remove(os.path.join(self.repo, "half/p/x_test.go"))
        self.assertIn("reason: base-unmeasured", self.gate(self.ERROR))
        self.write("half/p/c.go", source("Gamma"))
        self.gate(self.FAIL)  # an unmet check wins over an unmeasured base

    def test_changing_code_that_varies_between_runs(self):
        marker = os.path.join(self.tmp, "ran")
        self.write("full/p/v_test.go", (
            "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestV(t *testing.T) {{\n"
            "\tif _, err := os.Stat({0!r}); err == nil {{\n\t\tGamma(1)\n\t\tGamma(0)\n\t}}\n"
            "\tif err := os.WriteFile({0!r}, nil, 0o600); err != nil {{\n\t\tt.Fatal(err)\n\t}}\n}}\n"
        ).format(marker).replace("'", '"'))
        self.write("full/p/c.go", source("Gamma"))
        self.gate(self.PASS)

    def test_environment_is_not_passed_on(self):
        self.write("full/p/env_test.go", (
            "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestEnv(t *testing.T) {\n"
            "\tif os.Getenv(\"SHOULD_NOT_LEAK\") != \"\" {\n\t\tt.Fatal(\"leaked\")\n\t}\n}\n"))
        self.gate(self.PASS)

    def test_uncommitted_changes_are_not_measured(self):
        self.write("full/p/a.go", source("Alpha", "Beta", "Gamma"))
        self.assertIn("uncommitted changes are not measured", self.gate(self.PASS, commit=False))
        self.commit()
        self.git("branch", "-f", "base")
        self.write("full/p/new.go", source("Delta"))
        self.assertIn("uncommitted changes are not measured", self.gate(self.PASS, commit=False))

    def test_module_mode(self):
        proc = subprocess.run([sys.executable, self.script, "--module", "half/"], cwd=self.repo,
                              env=self.env(), stdout=subprocess.PIPE, text=True)
        self.assertEqual((proc.returncode, proc.stdout), (1, "half 50.00% 3/6\n"))

    def test_wrong_usage_is_an_error(self):
        self.assertIn("reason: usage", self.gate(self.ERROR, "--unreachable", "x", commit=False))
        self.assertIn("reason: git", self.gate(self.ERROR, "--head", "nope", commit=False))
        self.git("checkout", "-q", "--orphan", "unrelated")
        self.write("unrelated.txt", "x\n")  # an identical commit would get the same SHA as base
        self.assertIn("no common ancestor with base", self.gate(self.ERROR))

    def test_signal_stops_the_tests_and_cleans_up(self):
        started = os.path.join(self.tmp, "started")
        self.write("full/p/s_test.go", (
            "package p\n\nimport (\n\t\"os\"\n\t\"strconv\"\n\t\"testing\"\n\t\"time\"\n)\n\n"
            "func TestS(t *testing.T) {\n\t_ = os.WriteFile(\"%s\", []byte(strconv.Itoa(os.Getpid())), 0o600)\n"
            "\ttime.Sleep(time.Minute)\n}\n") % started)
        self.commit()
        proc = subprocess.Popen([sys.executable, self.script, "--base", "base"], cwd=self.repo,
                                env=self.env(), stdout=subprocess.PIPE, text=True)
        limit = time.monotonic() + 60
        while not glob.glob(started) and time.monotonic() < limit:
            time.sleep(0.1)
        time.sleep(0.2)
        proc.send_signal(signal.SIGTERM)
        output = proc.communicate(timeout=30)[0]
        self.assertEqual(proc.returncode, 2, output)
        self.assertIn("reason: interrupted", output)
        self.assertEqual(os.listdir(self.work), [])
        with open(started) as f:
            pid = int(f.read())
        time.sleep(0.2)
        self.assertFalse(os.path.exists("/proc/%d" % pid), "the test process is still running")


if __name__ == "__main__":
    unittest.main()
