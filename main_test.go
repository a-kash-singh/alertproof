package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// flatten returns "text -> new expression" for every change.
func flatten(changes []change) []string {
	var lines []string
	for _, c := range changes {
		lines = append(lines, c.text+" -> "+c.value)
		lines = append(lines, flatten(c.then)...)
	}
	return lines
}

func TestExprChanges(t *testing.T) {
	for expr, want := range map[string][]string{
		`up == 0`: {`without "== 0" -> up`},
		`a > 0`:   {`without "> 0" -> a`, `">= 0" instead of "> 0" -> a >= 0`},
		`a >= 10`: {
			`without ">= 10" -> a`, `"> 10" instead of ">= 10" -> a > 10`,
			`">= 20" instead of ">= 10" -> a >= 20`, `">= 5" instead of ">= 10" -> a >= 5`,
		},
		`a > bool 0`:              {`">= 0" instead of "> 0" -> a >= bool 0`},
		`a / on (x) group_left b`: {`"* b" instead of "/ b" -> a * on (x) group_left b`},
		`a unless on (x) b`:       {`without "unless b" -> a`},
		`(a or b)`:                {`without "a or" -> (b)`, `without "or b" -> (a)`},
		`sum by (x, y) (a offset 1h)`: {
			`without "x" in "sum by (x, y)" -> sum by (y) (a offset 1h)`,
			`without "y" in "sum by (x, y)" -> sum by (x) (a offset 1h)`,
		},
		`sum without (x) (a)`: nil,
		`rate(a{b="c"}[5m])`:  nil,
	} {
		changes, err := exprChanges(&yaml.Node{Value: expr}, false)
		if err != nil {
			t.Errorf("%s: %v", expr, err)
		}
		if got := flatten(changes); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s\n got %q\nwant %q", expr, got, want)
		}
	}
	changes, err := exprChanges(&yaml.Node{Value: `rate(a{b="c"}[5m])`}, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`[10m] instead of [5m] -> rate(a{b="c"}[10m])`, `without {b="c"} on a -> rate(a[5m])`}
	if got := flatten(changes); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestExample(t *testing.T) {
	if _, err := exec.LookPath("promtool"); err != nil {
		t.Skip("needs promtool")
	}
	want, err := os.ReadFile("example/output.txt")
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if code, err := run([]string{"example/test.yaml"}, &out); code != 0 || err != nil {
		t.Fatal(code, err)
	}
	if out.String() != string(want) {
		t.Errorf("got\n%s", out.String())
	}
	if code, _ := run([]string{"-min", "99", "example/test.yaml"}, &out); code != 1 {
		t.Errorf("code %d with a high -min", code)
	}

	// A test that fails without any change is an error
	dir := t.TempDir()
	rules, err := os.ReadFile("example/rules.yaml")
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.ReplaceAll(string(rules), "> 100", "> 1000")
	if err := os.WriteFile(filepath.Join(dir, "rules.yaml"), []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	test, err := os.ReadFile("example/test.yaml")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "test.yaml")
	if err := os.WriteFile(file, test, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, err := run([]string{file}, &out); code != 2 || err == nil || !strings.Contains(err.Error(), "have to pass") {
		t.Errorf("broken rules: %d %v", code, err)
	}
}

func TestNothingTested(t *testing.T) {
	if _, err := exec.LookPath("promtool"); err != nil {
		t.Skip("needs promtool")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"rules.yaml": "groups:\n  - name: a\n    rules:\n      - alert: Down\n        expr: up == 0\n",
		"test.yaml":  "rule_files: [rules.yaml]\ntests:\n  - interval: 1m\n    input_series:\n      - series: up\n        values: 0x9\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	if code, _ := run([]string{"-min", "80", filepath.Join(dir, "test.yaml")}, &out); code != 1 || !strings.Contains(out.String(), "0 of 1 rules are tested.") {
		t.Errorf("code %d, output %s", code, out.String())
	}
}
