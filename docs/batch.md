---
title: Compare DNS servers
layout: default
parent: Examples
---

# Compare DNS servers

Use `--batch-json` to run the same benchmark options against several servers in order. Supply a comma-separated list or repeat the flag. Use `tls://host[:port]` for individual DoT targets in a list that mixes protocols.

```sh
dnspyre --batch-json '1.1.1.1,tls://dns.google,https://dns.google/dns-query' -n 100 example.org > results.json
```

The JSON object is keyed by server address. Each value uses the same fields as a single-server `--json` report. Duplicate addresses are tested once.

If a server fails to start or any result meets a `--fail` condition, dnspyre exits with a nonzero status and writes available reports to stdout. When no reports are available, stdout is empty. Batch mode cannot be combined with `--server`, `--csv`, `--plot`, or `--silent`.
