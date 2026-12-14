Median over reps, [min, max] in brackets. Warmup requests excluded unless noted.

| experiment | policy | replicas | rate_name | fault | runs | rejection rate | goodput (rps) | TTFT p50 ms | TTFT p95 ms | gap failures | model prediction |
|---|---|---|---|---|---|---|---|---|---|---|---|
| e3 | least_inflight | 2 | 1x | agent | 3 | 8.2% [7.4%, 8.2%] | 0.56 [0.55, 0.56] | 98 [96, 99] | 287 [286, 291] | 8 [7, 9] | gap_failures_3_seeds=24 of 26; replica_back_s=7.8-8.9 |
| e3 | least_inflight | 2 | 1x | leader | 3 | 9.0% [8.2%, 9.0%] | 0.60 [0.59, 0.60] | 98 [97, 100] | 278 [277, 281] | 0 [0, 0] | new_leader_s=1-2.5; rejected_503=<=1; broken_streams=0 |
| e3 | random | 2 | 1x | agent | 3 | 13.9% [12.3%, 19.7%] | 0.53 [0.50, 0.55] | 98 [94, 99] | 288 [284, 299] | 5 [5, 6] | gap_failures_3_seeds=13 of 26; replica_back_s=7.8-8.9 |
