Median over reps, [min, max] in brackets. Warmup requests excluded unless noted.

| experiment | policy | replicas | rate_name | fault | runs | rejection rate | goodput (rps) | TTFT p50 ms | TTFT p95 ms | gap failures | model prediction |
|---|---|---|---|---|---|---|---|---|---|---|---|
| e2 | least_inflight | 2 | 2x | none | 3 | 35.7% [34.9%, 36.3%] | 0.83 [0.82, 0.84] | 107 [107, 107] | 277 [276, 278] | 0 [0, 0] | goodput_rps=0.86 |
| e2 | least_inflight | 2 | 8x | none | 3 | 82.9% [82.6%, 83.1%] | 0.89 [0.87, 0.90] | 108 [104, 108] | 278 [216, 280] | 0 [0, 0] | goodput_rps=0.99 |
| e2 | least_inflight | 4 | 2x | none | 3 | 4.3% [3.7%, 4.6%] | 1.24 [1.24, 1.25] | 103 [103, 103] | 268 [233, 269] | 0 [0, 0] | goodput_rps=1.28 |
| e2 | least_inflight | 4 | 8x | none | 3 | 62.0% [62.0%, 63.4%] | 1.97 [1.89, 1.97] | 108 [106, 108] | 275 [272, 282] | 0 [0, 0] | goodput_rps=1.91 |
