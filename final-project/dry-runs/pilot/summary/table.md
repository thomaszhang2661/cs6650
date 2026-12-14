Median over reps, [min, max] in brackets. Warmup requests excluded unless noted.

| experiment | policy | replicas | rate_name | fault | runs | rejection rate | goodput (rps) | TTFT p50 ms | TTFT p95 ms | gap failures | model prediction |
|---|---|---|---|---|---|---|---|---|---|---|---|
| pilot | random | 2 | 0.0625 | none | 1 | 3.7% | 0.31 | 96 | 269 | 0 |  |
| pilot | random | 2 | 0.125 | none | 1 | 15.4% | 0.55 | 105 | 269 | 0 |  |
| pilot | random | 2 | 0.25 | none | 1 | 44.9% | 0.71 | 106 | 276 | 0 |  |
| pilot | random | 2 | 0.5 | none | 1 | 65.7% | 0.89 | 106 | 286 | 0 |  |
| pilot | random | 2 | 1 | none | 1 | 81.7% | 0.95 | 103 | 282 | 0 |  |
