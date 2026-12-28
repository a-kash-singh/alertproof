"""Runs the examples of the demo page for real and writes results.js. Needs `go`, and `promtool` on the PATH.
Run: python docs/build_demo.py"""
import json
import re
import subprocess
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent


def series(*pairs):
    return "    input_series:\n" + "".join(f"      - series: {s}\n        values: {v}\n" for s, v in pairs)


def expect(name, at, *labels):
    fires = "".join(f"\n          - exp_labels: {{{x}}}" for x in labels) or " []"
    return f"      - alertname: {name}\n        eval_time: {at}\n        exp_alerts:{fires}\n"


def test(inputs, *checks):
    return "  - interval: 1m\n" + inputs + "    alert_rule_test:\n" + "".join(checks)


ERRORS = """- alert: HighErrorRate
  expr: |
    sum by (service) (rate(errors_total[5m]))
      / sum by (service) (rate(requests_total[5m]))
      > 0.05
  for: 10m
"""
ERRORS_FIRE = test(series(("errors_total{service=\"api\"}", "0+50x60"), ("requests_total{service=\"api\"}", "0+100x60")), expect("HighErrorRate", "30m", "service: api"))
ERRORS_EDGE = test(series(("errors_total{service=\"api\"}", "0+6x20 127+7x40"), ("requests_total{service=\"api\"}", "0+120x60")),
                   expect("HighErrorRate", "20m"), expect("HighErrorRate", "30m"), expect("HighErrorRate", "31m", "service: api"))
DISK = "- alert: DiskFull\n  expr: disk_free_ratio < 0.1\n  for: 15m\n"
DISK_FIRE = test(series(("disk_free_ratio{host=\"a\"}", "0.01x60")), expect("DiskFull", "1h", "host: a"))
DISK_EDGE = test(series(("disk_free_ratio{host=\"a\"}", "0.1x10 0.09x30")), expect("DiskFull", "25m"), expect("DiskFull", "26m", "host: a"))
QUEUE = "- alert: QueueStuck\n  expr: queue_length > 100 unless on (queue) queue_paused == 1\n"
QUEUE_FIRE = test(series(("queue_length{queue=\"mail\"}", "500x30")), expect("QueueStuck", "10m", "queue: mail"))
QUEUE_EDGE = test(series(("queue_length{queue=\"mail\"}", "100x10 101x20"), ("queue_length{queue=\"old\"}", "500x30"), ("queue_paused{queue=\"old\"}", "1x30"), ("queue_paused{queue=\"mail\"}", "0x30")),
                  expect("QueueStuck", "10m"), expect("QueueStuck", "11m", "queue: mail"))
DOWN = "- alert: TargetDown\n  expr: up == 0\n  for: 5m\n"
DOWN_EMPTY = "  - interval: 1m\n" + series(("up{job=\"api\"}", "0x30")) + "    alert_rule_test: []\n"
DOWN_EDGE = test(series(("up{job=\"api\"}", "1x10 0x20")), expect("TargetDown", "15m"), expect("TargetDown", "16m", "job: api"))
# title, rule, why, first tests, how, better tests
EXAMPLES = [
    ("Error rate", ERRORS, "The test sends 50% errors, so it can not tell whether the limit is 5% or 0%.", ERRORS_FIRE,
     "Add a service at exactly 5%, which must stay silent, and check the moment the alert starts.", ERRORS_FIRE + ERRORS_EDGE),
    ("Waiting time", DISK, "One look after an hour. The alert could fire at once, and nobody would know.", DISK_FIRE,
     "Look one minute before it is due, and one minute after.", DISK_EDGE),
    ("Exception", QUEUE, "Paused queues should not alert, but no test has a paused queue.", QUEUE_FIRE,
     "Add a paused queue that is over the limit, and a normal one at the limit.", QUEUE_EDGE),
    ("Empty test", DOWN, "The test has data but checks nothing. It passes whatever the rule says.", DOWN_EMPTY, "Say when the alert must fire, and when not.", DOWN_EDGE),
]


def run(binary, rule, tests):
    root = Path(tempfile.mkdtemp())
    (root / "rules.yaml").write_text("groups:\n  - name: demo\n    rules:\n" + "".join("      " + line + "\n" for line in rule.splitlines()))
    (root / "test.yaml").write_text("rule_files:\n  - rules.yaml\nevaluation_interval: 1m\ntests:\n" + tests)
    p = subprocess.run([binary, "test.yaml"], cwd=root, capture_output=True, text=True)
    assert p.returncode == 0, p.stdout + p.stderr
    m = re.search(r"Of (\d+) changes? to \w+, the tests noticed (\d+)", p.stdout)
    return {"tests": tests.rstrip("\n"), "output": p.stdout.strip(), "changes": int(m[1]) if m else 0, "noticed": int(m[2]) if m else 0}


if __name__ == "__main__":
    binary = str(Path(tempfile.mkdtemp()) / "alertproof")
    subprocess.run(["go", "build", "-o", binary, "."], cwd=HERE.parent, check=True)
    out = [{"title": t, "rule": rule.rstrip("\n"), "why": why, "first": run(binary, rule, a), "how": how, "better": run(binary, rule, b)} for t, rule, why, a, how, b in EXAMPLES]
    (HERE / "results.js").write_text("// Written by build_demo.py\nconst DEMO = " + json.dumps(out, indent=1) + ";\n")
    for e in out:
        print("=====", e["title"], e["first"]["output"], "--- better", e["better"]["output"], sep="\n")
