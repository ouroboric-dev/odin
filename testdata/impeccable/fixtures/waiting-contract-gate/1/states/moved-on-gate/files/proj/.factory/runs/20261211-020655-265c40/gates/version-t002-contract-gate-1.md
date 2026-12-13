# Approval point version-t002-contract-gate (pointer-contract)

- Run: 20261211-020655-265c40
- Mode: unattended
- Decision: stopped for a decision
- Time: @@T+4036301@@

## What happened


## Contract evidence

- Move: repos/api: 94d2c576a607 -> 24443f18fb6f
- Verdict: escalate
- Evidence: inferred
- Why: repos/api/openapi.yaml: looks like a contract by its name only; the index does not list it
- Contract: repos/api/openapi.yaml

## Cost so far

- Tokens: 10500 in, 1050 out, 0 from cache
- Turns: 21
- Cost: $0.0000

## Decide

    ygg approve 20261211-020655-265c40 version-t002-contract-gate [--note "..." | --decisions <file>]
    ygg reject 20261211-020655-265c40 version-t002-contract-gate --reason "..." | --decisions <file>

A rejection re-runs version-t002-implement with the reason. Either takes a decisions file instead (--decisions FILE, ygg.decisions/v1): decisions under ids of your own, answers to the design's open questions by their ids, and for a rejection the reason. The decisions hold for every later stage.

With --reason, add --overrule <finding id>[,<finding id>] to overrule findings of a reviewer: each closes as overruled, with the reason as its proof, the implementer is not given it, and the reviewer's repeat of it at the same location does not open it again. A check's finding can't be named: words do not overrule a check.
