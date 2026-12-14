Median over reps, [min, max] in brackets. Warmup requests excluded unless noted.

| experiment | policy | replicas | rate_name | fault | runs | rejection rate | goodput (rps) | TTFT p50 ms | TTFT p95 ms | gap failures | model prediction |
|---|---|---|---|---|---|---|---|---|---|---|---|
| e1 | least_inflight | 2 | 1x | none | 3 | 10.0% [9.7%, 10.6%] | 0.58 [0.58, 0.58] | 103 [102, 104] | 269 [268, 272] | 0 [0, 0] | rejection_rate=8.9%; ttft_p95_ms=~265 |
| e1 | random | 2 | 1x | none | 3 | 16.3% [16.0%, 16.6%] | 0.54 [0.54, 0.54] | 102 [102, 104] | 270 [268, 281] | 0 [0, 0] | rejection_rate=15.7%; ttft_p95_ms=~265 |
