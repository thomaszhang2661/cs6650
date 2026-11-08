## Load tests

| Test | Requests | Status codes | Accepted/s | p50 ms | p95 ms | max ms |
|---|---|---|---|---|---|---|
| sync_normal | 9 | 200: 9 | 0.33 | 11,567 | 14,637 | 14,637 |
| sync_flash | 19 | 200: 19 | 0.33 | 30,100 | 56,191 | 56,191 |
| async_w1 | 3371 | 202: 3371 | 56.63 | 45 | 63 | 243 |
| async_w5 | 3299 | 202: 3299 | 55.64 | 47 | 97 | 336 |
| async_w20 | 3306 | 202: 3306 | 55.80 | 47 | 90 | 348 |
| async_w100 | 3344 | 202: 3344 | 56.18 | 46 | 74 | 334 |

## Worker scaling (async, 20 users, 60 s)

| Workers | Accepted | Peak backlog | Peak at (s) | Measured rate (orders/s) | Theory (w/3) | Empty after (s from load start) | Processor CPU max (of 256 units) | Memory max (MiB of 512) |
|---|---|---|---|---|---|---|---|---|
| 1 | 3371 | 3,350 | 66 | 0.33 | 0.33 | not empty in window | 2.4 | 8 |
| 5 | 3299 | 3,194 | 65 | 1.66 | 1.67 | 1995 | 6.1 | 8 |
| 20 | 3306 | 2,886 | 66 | 6.65 | 6.67 | 506 | 12.0 | 8 |
| 100 | 3344 | 1,420 | 61 | 33.10 | 33.33 | 111 | 43.3 | 9 |
