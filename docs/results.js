// Written by build_demo.py
const DEMO = [
 {
  "title": "Error rate",
  "rule": "- alert: HighErrorRate\n  expr: |\n    sum by (service) (rate(errors_total[5m]))\n      / sum by (service) (rate(requests_total[5m]))\n      > 0.05\n  for: 10m",
  "why": "The test sends 50% errors, so it can not tell whether the limit is 5% or 0%.",
  "first": {
   "tests": "  - interval: 1m\n    input_series:\n      - series: errors_total{service=\"api\"}\n        values: 0+50x60\n      - series: requests_total{service=\"api\"}\n        values: 0+100x60\n    alert_rule_test:\n      - alertname: HighErrorRate\n        eval_time: 30m\n        exp_alerts:\n          - exp_labels: {service: api}",
   "output": "rules.yaml\n  HighErrorRate: the tests still pass\n    line 8: without \"> 0.05\"\n    line 7: \"* sum by (service) (rate(requests_total[5m]))\" instead of \"/ sum by (service) (rate(requests_total[5m]))\"\n    line 9: without \"for: 10m\"\n\n1 of 1 rules are tested. Of 5 changes to these, the tests noticed 2 (40%).",
   "changes": 5,
   "noticed": 2
  },
  "how": "Add a service at exactly 5%, which must stay silent, and check the moment the alert starts.",
  "better": {
   "tests": "  - interval: 1m\n    input_series:\n      - series: errors_total{service=\"api\"}\n        values: 0+50x60\n      - series: requests_total{service=\"api\"}\n        values: 0+100x60\n    alert_rule_test:\n      - alertname: HighErrorRate\n        eval_time: 30m\n        exp_alerts:\n          - exp_labels: {service: api}\n  - interval: 1m\n    input_series:\n      - series: errors_total{service=\"api\"}\n        values: 0+6x20 127+7x40\n      - series: requests_total{service=\"api\"}\n        values: 0+120x60\n    alert_rule_test:\n      - alertname: HighErrorRate\n        eval_time: 20m\n        exp_alerts: []\n      - alertname: HighErrorRate\n        eval_time: 30m\n        exp_alerts: []\n      - alertname: HighErrorRate\n        eval_time: 31m\n        exp_alerts:\n          - exp_labels: {service: api}",
   "output": "1 of 1 rules are tested. Of 9 changes to these, the tests noticed 9 (100%).",
   "changes": 9,
   "noticed": 9
  }
 },
 {
  "title": "Waiting time",
  "rule": "- alert: DiskFull\n  expr: disk_free_ratio < 0.1\n  for: 15m",
  "why": "One look after an hour. The alert could fire at once, and nobody would know.",
  "first": {
   "tests": "  - interval: 1m\n    input_series:\n      - series: disk_free_ratio{host=\"a\"}\n        values: 0.01x60\n    alert_rule_test:\n      - alertname: DiskFull\n        eval_time: 1h\n        exp_alerts:\n          - exp_labels: {host: a}",
   "output": "rules.yaml\n  DiskFull: the tests still pass\n    line 5: without \"< 0.1\"\n    line 6: without \"for: 15m\"\n\n1 of 1 rules are tested. Of 2 changes to these, the tests noticed 0 (0%).",
   "changes": 2,
   "noticed": 0
  },
  "how": "Look one minute before it is due, and one minute after.",
  "better": {
   "tests": "  - interval: 1m\n    input_series:\n      - series: disk_free_ratio{host=\"a\"}\n        values: 0.1x10 0.09x30\n    alert_rule_test:\n      - alertname: DiskFull\n        eval_time: 25m\n        exp_alerts: []\n      - alertname: DiskFull\n        eval_time: 26m\n        exp_alerts:\n          - exp_labels: {host: a}",
   "output": "1 of 1 rules are tested. Of 6 changes to these, the tests noticed 6 (100%).",
   "changes": 6,
   "noticed": 6
  }
 },
 {
  "title": "Exception",
  "rule": "- alert: QueueStuck\n  expr: queue_length > 100 unless on (queue) queue_paused == 1",
  "why": "Paused queues should not alert, but no test has a paused queue.",
  "first": {
   "tests": "  - interval: 1m\n    input_series:\n      - series: queue_length{queue=\"mail\"}\n        values: 500x30\n    alert_rule_test:\n      - alertname: QueueStuck\n        eval_time: 10m\n        exp_alerts:\n          - exp_labels: {queue: mail}",
   "output": "rules.yaml\n  QueueStuck: the tests still pass\n    line 5: without \"unless queue_paused == 1\"\n    line 5: without \"> 100\"\n    line 5: without \"== 1\"\n\n1 of 1 rules are tested. Of 3 changes to these, the tests noticed 0 (0%).",
   "changes": 3,
   "noticed": 0
  },
  "how": "Add a paused queue that is over the limit, and a normal one at the limit.",
  "better": {
   "tests": "  - interval: 1m\n    input_series:\n      - series: queue_length{queue=\"mail\"}\n        values: 100x10 101x20\n      - series: queue_length{queue=\"old\"}\n        values: 500x30\n      - series: queue_paused{queue=\"old\"}\n        values: 1x30\n      - series: queue_paused{queue=\"mail\"}\n        values: 0x30\n    alert_rule_test:\n      - alertname: QueueStuck\n        eval_time: 10m\n        exp_alerts: []\n      - alertname: QueueStuck\n        eval_time: 11m\n        exp_alerts:\n          - exp_labels: {queue: mail}",
   "output": "1 of 1 rules are tested. Of 6 changes to these, the tests noticed 6 (100%).",
   "changes": 6,
   "noticed": 6
  }
 },
 {
  "title": "Empty test",
  "rule": "- alert: TargetDown\n  expr: up == 0\n  for: 5m",
  "why": "The test has data but checks nothing. It passes whatever the rule says.",
  "first": {
   "tests": "  - interval: 1m\n    input_series:\n      - series: up{job=\"api\"}\n        values: 0x30\n    alert_rule_test: []",
   "output": "rules.yaml\n  Not tested, no test fails without the rule:\n    line 4: TargetDown\n\n0 of 1 rules are tested.",
   "changes": 0,
   "noticed": 0
  },
  "how": "Say when the alert must fire, and when not.",
  "better": {
   "tests": "  - interval: 1m\n    input_series:\n      - series: up{job=\"api\"}\n        values: 1x10 0x20\n    alert_rule_test:\n      - alertname: TargetDown\n        eval_time: 15m\n        exp_alerts: []\n      - alertname: TargetDown\n        eval_time: 16m\n        exp_alerts:\n          - exp_labels: {job: api}",
   "output": "1 of 1 rules are tested. Of 3 changes to these, the tests noticed 3 (100%).",
   "changes": 3,
   "noticed": 3
  }
 }
];
