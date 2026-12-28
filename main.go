// alertproof breaks your Prometheus rules on purpose and reports the changes your promtool tests do not notice.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

const timeout = time.Minute

func main() {
	code, err := run(os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "alertproof:", err)
	}
	os.Exit(code)
}

// testFile is a promtool test file with absolute paths to its rule files.
type testFile struct {
	path    string
	content []byte
	doc     yaml.Node
	files   *yaml.Node
	rules   []string
}

func run(args []string, out io.Writer) (int, error) {
	flags := flag.NewFlagSet("alertproof", flag.ContinueOnError)
	promtool := flags.String("promtool", "promtool", "promtool `binary` to use")
	workers := flags.Int("j", max(1, runtime.NumCPU()/2), "number of promtool processes at a time")
	all := flags.Bool("all", false, "also try changes that good tests often miss: label matchers and time ranges")
	min := flags.Float64("min", 0, "exit with 1 if less than this `percentage` of the changes is noticed")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: alertproof [flags] TEST_FILE...\n\nBreaks your Prometheus rules on purpose and reports the changes your promtool tests do not notice.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0, nil
	} else if err != nil {
		return 2, nil
	}
	if flags.NArg() == 0 || *workers < 1 {
		flags.Usage()
		return 2, nil
	}
	tool, err := exec.LookPath(*promtool)
	if err != nil {
		return 2, fmt.Errorf("%w (it comes with Prometheus; use -promtool to give its path)", err)
	}

	var tests []*testFile
	usedBy := map[string][]*testFile{}
	for _, path := range flags.Args() {
		t, err := readTest(path)
		if err != nil {
			return 2, err
		}
		tests = append(tests, t)
		for _, rule := range t.rules {
			usedBy[rule] = append(usedBy[rule], t)
		}
	}
	dir, err := os.MkdirTemp("", "alertproof")
	if err != nil {
		return 2, err
	}
	defer os.RemoveAll(dir)

	files := make([]string, 0, len(usedBy))
	for file := range usedBy {
		files = append(files, file)
	}
	sort.Strings(files)
	var rules []*rule
	for _, file := range files {
		found, err := readRules(file, *all)
		if err != nil {
			return 2, err
		}
		rules = append(rules, found...)
	}

	// Without a change every test has to pass, else a failure means nothing
	if noticed, output, err := try(tool, dir, tests, "", nil); err != nil {
		return 2, err
	} else if noticed {
		return 2, fmt.Errorf("the tests have to pass before the rules are changed:\n%s", output)
	}

	jobs := make(chan *rule)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failed error
	for range *workers {
		wg.Go(func() {
			for r := range jobs {
				err := r.test(func(content []byte) (bool, error) {
					noticed, _, err := try(tool, dir, usedBy[r.file], r.file, content)
					return noticed, err
				})
				if err != nil {
					mu.Lock()
					failed = err
					mu.Unlock()
				}
			}
		})
	}
	for _, r := range rules {
		if r.alert != "" && !mentioned(r, usedBy[r.file]) {
			r.unseen = true
			continue
		}
		jobs <- r
	}
	close(jobs)
	wg.Wait()
	if failed != nil {
		return 2, failed
	}
	if score := report(out, rules); score < *min {
		return 1, fmt.Errorf("%.0f%% of the changes were noticed, less than %g%%", score, *min)
	}
	return 0, nil
}

func readTest(path string) (*testFile, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t := &testFile{path: path, content: content}
	if err := yaml.Unmarshal(content, &t.doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(t.doc.Content) > 0 {
		t.files = field(t.doc.Content[0], "rule_files")
	}
	if t.files == nil {
		return nil, fmt.Errorf("%s: no rule_files, is it a promtool test file?", path)
	}
	for _, entry := range t.files.Content {
		pattern := entry.Value
		if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(filepath.Dir(path), pattern)
		}
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", path, entry.Value, err)
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("%s: rule file %s not found", path, entry.Value)
		}
		for _, match := range matches {
			if match, err = filepath.Abs(match); err != nil {
				return nil, err
			}
			t.rules = append(t.rules, match)
		}
	}
	return t, nil
}

// try runs the tests with other content for one rule file, and tells if any test failed.
func try(tool, dir string, tests []*testFile, file string, content []byte) (bool, []byte, error) {
	dir, err := os.MkdirTemp(dir, "")
	if err != nil {
		return false, nil, err
	}
	defer os.RemoveAll(dir)
	changed := filepath.Join(dir, "changed.yaml")
	if err := os.WriteFile(changed, content, 0o600); err != nil {
		return false, nil, err
	}
	args := []string{"test", "rules"}
	for i, t := range tests {
		paths := &yaml.Node{Kind: yaml.SequenceNode}
		for _, rule := range t.rules {
			if rule == file {
				rule = changed
			}
			paths.Content = append(paths.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: rule})
		}
		root := *t.doc.Content[0]
		root.Content = append([]*yaml.Node(nil), root.Content...)
		for j := range root.Content {
			if root.Content[j] == t.files {
				root.Content[j] = paths
			}
		}
		text, err := yaml.Marshal(&root)
		if err != nil {
			return false, nil, err
		}
		name := filepath.Join(dir, fmt.Sprintf("test%d.yaml", i))
		if err := os.WriteFile(name, text, 0o600); err != nil {
			return false, nil, err
		}
		args = append(args, name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, tool, args...).CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return false, nil, err
	}
	for i, t := range tests {
		output = bytes.ReplaceAll(output, []byte(filepath.Join(dir, fmt.Sprintf("test%d.yaml", i))), []byte(t.path))
	}
	return err != nil, output, nil
}

// mentioned tells if a test can depend on the alert: promtool ignores alerts that a test does not name,
// but a test or a rule can also use the series ALERTS.
func mentioned(r *rule, tests []*testFile) bool {
	for _, t := range tests {
		if bytes.Contains(t.content, []byte(r.alert)) || bytes.Contains(t.content, []byte("ALERTS")) {
			return true
		}
		for _, file := range t.rules {
			content, err := os.ReadFile(file)
			if err != nil || bytes.Contains(content, []byte("ALERTS")) {
				return true
			}
		}
	}
	return false
}

func report(out io.Writer, rules []*rule) float64 {
	cwd, _ := os.Getwd()
	var noticed, missed, tested, unseen int
	for len(rules) > 0 {
		file := rules[0].file
		name := file
		if rel, err := filepath.Rel(cwd, file); err == nil && !strings.HasPrefix(rel, "..") {
			name = rel
		}
		var untested []string
		lines := ""
		for ; len(rules) > 0 && rules[0].file == file; rules = rules[1:] {
			r := rules[0]
			if r.unseen {
				unseen++
				untested = append(untested, fmt.Sprintf("    line %d: %s\n", r.node.Line, r.name))
				continue
			}
			tested++
			noticed += r.noticed
			missed += len(r.missed)
			if len(r.missed) > 0 {
				lines += fmt.Sprintf("  %s: the tests still pass\n", r.name)
			}
			for _, c := range r.missed {
				lines += fmt.Sprintf("    line %d: %s\n", c.line, c.text)
			}
		}
		if lines != "" || len(untested) > 0 {
			fmt.Fprintf(out, "%s\n%s", name, lines)
			if len(untested) > 0 {
				fmt.Fprintf(out, "  Not tested, no test fails without the rule:\n%s", strings.Join(untested, ""))
			}
			fmt.Fprintln(out)
		}
	}
	score := 100.0
	if tested == 0 {
		fmt.Fprintf(out, "0 of %d rules are tested.\n", unseen)
		return 0
	}
	if noticed+missed > 0 {
		score = 100 * float64(noticed) / float64(noticed+missed)
	}
	fmt.Fprintf(out, "%d of %d rules are tested. Of %d changes to these, the tests noticed %d (%.0f%%).\n",
		tested, tested+unseen, noticed+missed, noticed, score)
	return score
}
