Source: `results/combined_results.json` (300 records: 150 MySQL + 150 DynamoDB).

| Metric | MySQL | DynamoDB | Winner | Margin |
|---|---|---|---|---|
| Avg Response Time (ms) | 36.9 | 41.7 | MySQL | 4.8 ms (12% lower) |
| P50 Response Time (ms) | 34.4 | 38.0 | MySQL | 3.6 ms (9% lower) |
| P95 Response Time (ms) | 42.9 | 58.5 | MySQL | 15.6 ms (27% lower) |
| P99 Response Time (ms) | 91.0 | 87.1 | DynamoDB | 3.9 ms (4% lower) |
| Success Rate (%) | 100.0 | 100.0 | tie | – |
| Total Operations | 150 | 150 | | |

| Operation | MySQL Avg (ms) | DynamoDB Avg (ms) | Faster By | MySQL store avg (ms) | DynamoDB store avg (ms) |
|---|---|---|---|---|---|
| CREATE_CART | 35.1 | 45.2 | MySQL by 10.1 ms | 2.23 | 6.61 |
| ADD_ITEMS | 37.9 | 39.8 | MySQL by 1.9 ms | 6.31 | 5.25 |
| GET_CART | 37.8 | 40.2 | MySQL by 2.4 ms | 6.12 | 3.43 |
