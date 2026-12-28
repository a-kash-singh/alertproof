# alertproof

[Try the examples](https://a-kash-singh.github.io/alertproof/)

Finds out if your Prometheus alert tests would notice a broken alert.

`promtool test rules` tells that your tests pass. It does not tell what they check. `alertproof` breaks your rules on purpose, one small change at a time, runs your tests on each, and lists the changes that no test noticed:

```
$ alertproof example/test.yaml
example/rules.yaml
  HighErrorRate (critical): the tests still pass
    line 8: without "> 0.05"
    line 7: "* sum by (service) (rate(http_requests_total[5m]))" instead of "/ sum by (service) (rate(http_requests_total[5m]))"
    line 9: without "for: 10m"
  QueueStuck: the tests still pass
    line 13: ">= 100" instead of "> 100"
    line 13: without "== 1"
  Not tested, no test fails without the rule:
    line 15: DiskFull

2 of 3 rules are tested. Of 13 changes to these, the tests noticed 8 (62%).
```

So here, `HighErrorRate` could fire for every service at any error rate, without waiting 10 minutes, and the tests would still be green. The [test](example/test.yaml) only checks that the alert fires when half of the requests fail. It needs a case where the alert must stay silent.

## A real example

kube-state-metrics has [tests](https://github.com/kubernetes/kube-state-metrics/blob/main/tests/rules/alerts-test.yaml) for two of its four example alerts. On 2026-12-28, the tests noticed none of the 11 changes to these. Both alerts can lose their condition (`!= 0`) and their `for: 15m`, and the tests pass. One test says that a deployment "should not trigger alert", but its list of checks is empty.

In 53 test files from 20 public projects, the tests noticed 694 of 983 changes to the rules that they test (71%).

## Use

```
go install github.com/a-kash-singh/alertproof@latest
alertproof tests/*.yaml
```

It needs `promtool`, which comes with Prometheus. Give it the test files, not the rule files. Your files are not changed.

| Flag | |
|---|---|
| `-min 80` | exit with 1 if less than 80% of the changes are noticed, for CI |
| `-all` | also try to remove label matchers and to double time ranges |
| `-promtool PATH` | `promtool` to use, if it is not in the `PATH` |
| `-j N` | number of `promtool` processes at a time, by default half of the CPUs |

The exit code is 2 if the tests do not pass before any change, or if a file can not be read.

## What it changes

| In the rule | Change |
|---|---|
| `a > 5` | no condition at all; if that is noticed, also `>=`, twice the number and half of it |
| `a and b`, `a unless b`, `a or b` | one side only |
| `a + b`, `a * b` | `a - b`, `a / b`, and the other way round |
| `sum by (x, y)` | without `x`, without `y` |
| `for`, `keep_firing_for` | none; if that is noticed, also twice as long |
| `[5m]`, with `-all` | `[10m]` |
| `{job="x"}`, with `-all` | without the matcher |

A rule is "not tested" if the tests also pass when it never returns anything.

## What to do with the result

Most gaps have one of two causes:

- No test where the alert must stay silent. Add one just below the threshold with `exp_alerts: []`. An empty `alert_rule_test` checks nothing.
- The alert is only checked long after it started. Also check it just before `for` is over.

Not every change needs a test. Some make no difference in practice, such as `>= 0.05` instead of `> 0.05` for a ratio, so do not aim for 100%.

## Limits

- Rules that are templates (Helm, jsonnet) have to be rendered first, as for `promtool`.
- Loki rules are not supported.
- Labels and annotations are not changed, because `promtool` already compares them.
