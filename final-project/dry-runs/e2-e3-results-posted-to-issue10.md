Local E2 and E3 dry runs are done. Setup: native processes on one laptop, binaries from `main` at 3bb7de8, seeds 43–45. These are not the formal runs.

## E2 (least_inflight, fresh cluster every run, median [min–max])

| rate | replicas | goodput (req/s) | §12 model | 429 rate | §12 model |
|---|---|---|---|---|---|
| 2× (0.25) | 2 | 0.83 [0.82–0.84] | 0.843 | 35.7% | 34.9% |
| 2× | 4 | 1.24 [1.24–1.25] | 1.239 | 4.3% | 4.3% |
| 8× (1) | 2 | 0.89 [0.87–0.90] | 1.021 | 82.9% | 80.3% |
| 8× | 4 | 1.97 [1.89–1.97] | 1.983 | 62.0% | 61.7% |

- 4 replicas against 2 gives 1.49× at 2× (model 1.47×) and 2.21× at 8× (model 1.94×).
- The largest gap from the model is 8× with 2 replicas: goodput −13%, still inside the 25% bound. It is the most saturated cell, so the decode-step overshoot @chenbenny31 found in #9 should hurt it most.
- No run had a failed request. All replicas were ready 3.0–4.8 s after `POST /v1/desired`.

## E3 (fault at t = 60 s, `-limit 172` for the first 240 s)

| | leader kill (LI) | agent kill (LI) | agent kill (random) | bound / model |
|---|---|---|---|---|
| Catalog recovery (s) | 1.83 / 2.34 / 2.00 | — | — | 1–2.5 |
| Gap: kill until the catalog drops node-a (s) | — | 4.6 / 4.9 / 6.7 | 4.7 / 4.9 / 5.1 | node lost 4–7 |
| Replica recovery (s) | — | 7.2 / 7.6 / 9.4 | 7.5 / 7.8 / 7.7 | 6–9.5 (model 7.8–8.9) |
| New-request recovery (s) | 0.37–0.39 | 5.4 / 5.5 / 6.4 | 0.2 / 1.6 / 1.6 | — |
| 502 `upstream_unreachable`, per run | 0 | 6 / 6 / 7 | 2 / 3 / 4 | — |
| Running streams broken, per run | 0 | 3 / 1 / 1 | 3 / 2 / 2 | model 1–2 (LI), 2–3 (random) |
| Gap failures, 3 runs | 0 | **24** | **16** | §12: 25 / 20 |
| 503 | 1 in 3 runs | — | — | ≤ 1 |
| Invariant violations | 0 | 0 | 0 | 0 |

- **`least_inflight` keeps feeding the dead replica.** When node-a dies, its streams break and its in-flight count drops to 0, so `least_inflight` routes nearly every new request there until the catalog drops it. New requests take as long as the gap to recover. `random` sends about half of them to the live replica, so it recovers in 0.2–1.6 s. The model predicts the same direction (20 of 22 got 502 under LI, 12 under random). This is the main E3 result for the report.
- Every restarted scheduler came back as a follower, and every restarted agent re-registered as alive.
- Gap failures under `random`: 16 here, against §12's 20 and predictions.json's 13. That's three runs per cell, so I wouldn't read much into it.
