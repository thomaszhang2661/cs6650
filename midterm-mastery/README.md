# Midterm Mastery

- **Part 1 (conceptual):** Parnas presentation, `parnas-midterm.pdf`, with the script in `english.md` / `chinese.md`.
- **Part 2 (empirical):** three experiments on the FTP_6650 file transfer service ([dnunez02/file-transfer-playservice](https://github.com/dnunez02/file-transfer-playservice), forked outside this repo). Everything below is Part 2.

**The experiment presentation itself:** [`EXPERIMENT-PRESENTATION.pdf`](EXPERIMENT-PRESENTATION.pdf), with the spoken script (also the slides' speaker notes) in [`experiment-presentation-script.md`](experiment-presentation-script.md).

## The service in one paragraph

A client calls `GET /files?name=<file>` on an ALB. A Go gateway (max 4 downloads in flight per task, 5 s queue wait, then 503) turns it into the custom UDP protocol FTP_6650 and talks to the backend through an internal NLB. The backend reads the file from S3, cuts it into 64-byte chunks and sends them all as datagrams. The gateway asks for each missing chunk with one `RETY <file> <id>` datagram per chunk, up to 5 rounds, waiting 2 s of silence per round. The backend has 8 workers behind a 32-slot queue (`workers × 4`); when the queue is full it silently drops the datagram and logs `Overloaded`. Every RETY re-fetches and re-chunks the whole file. The gateway auto-scales on ALB requests per target (target 100/min); the backend auto-scales on average CPU (target 60%), because an NLB has no per-target request metric.

## Service changes

**No Go code was changed.** I measured everything from the service's existing logs (`Processing OPEN/RETY`, `Overloaded`, `Simulated loss`, the client's `Missing chunks`), the gateway's status codes, and CloudWatch. The only changes are deployment settings:

| Setting | Where | Values used | Why |
|---|---|---|---|
| `-send-loss` / `SEND_LOSS` | local flag / `backend_send_loss` in `terraform.tfvars` | local 0, 1, 5, 10 %; AWS 1 % and 0 % | the loss to study; AWS 0 % is the control for real network loss |
| `-workers` | local flag | 2, 8, 32 | the intervention in Experiment 1 (queue = 4 × workers) |
| `files_bucket` | `terraform.tfvars` | my own bucket | required by the setup |

Everything else is the repo's default: recv-loss 0, 5 OPEN attempts, 5 RETY rounds, 2 s read timeout, gateway `MAX_INFLIGHT=4`, 2–4 tasks per tier, 256 CPU units / 512 MB per task, scale-out cooldown 60 s, scale-in cooldown 120 s.

## Experiment 1 — Why do large files fail at low loss?

**Question.** With 5 retry rounds, a chunk is lost for good only if all 6 sends fail, so pure probability (model A) gives success = (1 − p⁶)^N: at least 93.7 % in every cell below. Code reading suggested a second model (B): the client fires every RETY at once, so the backend queue overflows, and each round recovers at most about C chunks; downloads fail once the expected missing count pN exceeds about 5C.

**Fixed:** recv-loss 0, client retry settings, one download at a time. **Varied:** file size (4 KB–4 MB, N = 64–65,536 chunks), send-loss (0–10 %), workers (2, 8, 32). **Where:** locally with the backend in `-dir` mode (250 runs), then on AWS through the ALB (80 runs).

**Results (local, workers = 8, 10 runs per cell)** — [figure](experiment1/figures/fig1_success_heatmap.png)

| | 0 % | 1 % | 5 % | 10 % |
|---|---|---|---|---|
| 4 KB | 10/10 | 10/10 | 10/10 | 10/10 |
| 64 KB | 10/10 | 10/10 | 10/10 | 10/10 |
| 512 KB | 10/10 | 10/10 | **1/10** | **0/10** |
| 4 MB | 10/10 | **0/10** | **0/10** | **0/10** |

- Model A is wrong: it predicts ≥ 93.7 % everywhere; 4 MB at 1 % succeeds 0/10. The cliff sits on the diagonal pN ≈ 100–400, as model B predicts.
- **Intervention** ([figure](experiment1/figures/fig2_success_vs_pN.png)): changing only the backend's workers moves the cliff. workers = 32 turns 512 KB / 10 % and 4 MB / 1 % from 0/10 into 5/5; workers = 2 turns 64 KB / 10 % and 512 KB / 1 % into 0/5. Four times the queue holds about four times the missing chunks.
- **Mechanism** ([figure](experiment1/figures/fig3_missing_per_round.png)): missing chunks fall linearly (512 KB / 5 %: 397 → 276 → 177 → 104 → 49 → 9), not geometrically. In all 250 runs, RETYs sent by the client = RETYs handled + `Overloaded` drops, exactly. For 4 MB / 1 %, 2,714 RETYs were sent and 2,425 (89 %) were dropped at the queue. Kernel socket drops: 16 in total, so not the cause.

**On AWS** (2 backend tasks, 8 workers, files from S3; [data](experiment1/results/)):

| File | Local 1 % | AWS 1 % | AWS 0 % (control) | Missing after OPEN, AWS 0 % (median, range) |
|---|---|---|---|---|
| 4 KB | 10/10 | 10/10 | 10/10 | 0 |
| 64 KB | 10/10 | 9/10 | 8/10 | 5 (0–378) |
| 512 KB | 10/10 | **0/10** | **0/10** | 2,845 (562–4,243) |
| 4 MB | 0/10 | 0/10 | 0/10 | 7,602 (3,823–20,776) |

- **C drops to its floor.** Every saturated round on AWS recovered exactly about 40 chunks (848 → 809 → 769 → …) = 32 queue slots + 8 workers. Each RETY waits on an S3 GET, so no worker finishes during the burst. Locally C was 57–275.
- **A second, real loss source.** With simulated loss at 0 %, 512 KB still loses 7–52 % of its OPEN reply, often in contiguous runs. The backend sends thousands of datagrams back to back and they are dropped on the way, most likely at the gateway's UDP receive buffer (Linux default about 208 KB, on a 0.25 vCPU task), possibly at a Fargate packet-rate limit; I could not separate the two without shell access to the task. 4 KB (64 datagrams) never loses any.
- Together: thousands missing after OPEN, at most 5 × 40 = 200 recovered, so 512 KB fails on AWS even with no simulated loss.

## Experiment 2 — What does one retry cost the backend?

**Method.** No new runs: `handleOpen` and `handleRetry` each call `source.Fetch` once, so the backend's `Processing OPEN` + `Processing RETY` lines count full-file reads. Computed from Experiment 1's runs by [analyze_exp2.py](experiment2/analyze_exp2.py). This is a lower bound on demand, since RETYs dropped at the queue never reach `Fetch`.

**Results** — [figure](experiment2/figures/fig4_goodput_ratio.png), [full table](experiment2/results/amplification.md)

| Cell | Success | Full-file reads | Bytes read per download | Delivered | Goodput |
|---|---|---|---|---|---|
| 4 KB / 1 % / w8 | 10/10 | 2 | 7 KB | 4 KB | 59 % |
| 512 KB / 1 % / w8 | 10/10 | 82 | 43 MB | 512 KB | 1.2 % |
| 4 MB / 1 % / w8 | 0/10 | 290 | 1.2 GB | 0 | 0 |
| 4 MB / 1 % / w32 | 5/5 | 677 | 2.8 GB | 4 MB | 0.15 % |

- To send one 64-byte chunk, the backend re-reads and re-chunks the whole file; for 4 MB that is 65,536× read amplification. Goodput ≈ 1 / (1 + RETYs handled).
- More workers is not a fix; it only pays the cost. Going from w8 to w32 turns "failed after reading 1.2 GB" into "succeeded after reading 2.8 GB".
- With chunks cached server-side, the same w32 download would read about 4.24 MB (99 % goodput). That figure is computed, not measured.

## Experiment 3 — Do the auto scalers see the overload?

**Question.** The backend scales on CPU because the NLB cannot count requests. Does CPU reflect the overload Experiment 1 found, and does scaling help? I first guessed that dropped datagrams cost no CPU, so CPU would stay low. Experiment 1 already argued against that guess, so I tested it rather than assumed it.

**Method.** Locust ([locustfile.py](experiment3/locustfile.py)) through the ALB. The file mix is one third each of 64 KB, 512 KB and 4 MB. Users are added 4 at a time every 6 minutes, from 4 to 24 (36 minutes total). Each step is held for 6 minutes because the target-tracking alarms need 3 consecutive one-minute datapoints above target to scale out and 15 below 90 % of it to scale in (read from the alarms after deploy). [collect_metrics.py](experiment3/collect_metrics.py) polled the task counts every 15 s and then pulled per-minute CloudWatch metrics: ALB requests/target, 5XX, ECS CPU, NLB UDP flows/bytes, and `Overloaded`/RETY counts via Logs Insights. **Fixed:** 1 % send loss, every scaling and in-flight setting at its default. **Varied:** number of users.

**Results** — [timeline figure](experiment3/figures/fig5_timeline.png), [summary](experiment3/results/summary.md)

| Users | Requests | 200 | 503 | 504 | Backend tasks | Backend CPU avg | Overloaded / min | ALB req / target / min |
|---|---|---|---|---|---|---|---|---|
| 4 | 81 | 36 % | 0 % | 64 % | 2 → 3 | 70 % | 27,879 | 6 |
| 8 | 162 | 25 % | 14 % | 60 % | 3 → 4 | 71 % | 33,545 | 13 |
| 12 | 354 | 17 % | 55 % | 28 % | 4 | 71 % | 50,080 | 29 |
| 16 | 605 | 9 % | 75 % | 16 % | 4 | 66 % | 46,931 | 50 |
| 20 | 879 | 7 % | 82 % | 11 % | 4 | 70 % | 41,881 | 72 |
| 24 | 1,134 | 4 % | 88 % | 8 % | 4 | 71 % | 48,024 | 92 |

- **My first guess was wrong: the backend's CPU does see the overload.** At 4 users, backend CPU averaged 70–85 %, with the busiest task near 100 %, because workers keep re-reading and re-chunking files. The backend scaled out at minute 6.6 and reached its max of 4 tasks at minute 9.6.
- **Scaling the backend did not help.** `Overloaded` stayed at 30–55 k/min and 504s did not fall after scaling. The NLB keeps one download's flow on one task, so a single download's RETY storm always hits one 32-slot queue; more tasks only spread different downloads. A failure also takes 13–34 s, while scale-out takes 4–6 minutes.
- **The gateway is the blind spot.** At 24 users 96 % of requests failed, yet the gateway never scaled: its metric, requests per target, peaked at 97/min against a target of 100. It counts requests, not failures. The ALB's `HTTPCode_Target_5XX_Count` (about 180/min) was available but is not used for scaling.
- **The failure spreads from the backend to the gateway.** A failing download holds one of the gateway's 4 slots for 13–34 s, so the gateway fills up and everyone else gets 503. As load grows, 504s shrink and 503s take over. The backend did not get better; requests simply stopped reaching it.

## Conclusions and fixes

1. **Symptom:** large files fail at loss rates where retries should be plenty. On AWS, 512 KB fails even with no simulated loss.
2. **Cause:** retries have no flow control (thousands of RETYs at once into a 32-slot queue), and each retry costs a full file read. On AWS the first send itself is also lost in bursts.
3. **Consequence:** auto scaling is mismatched. The backend scales but cannot help a single download; the gateway is overwhelmed but its metric does not count failures.

| Fix | Changes | Addresses |
|---|---|---|
| Pace / back off RETYs (≤ queue size per batch) | client only | queue overflow |
| Batch RETY (`RETY f 7,19,23,…`; about 160 ids fit the backend's 1,024-byte read) | protocol | overflow and read amplification; backend stays stateless |
| Cache chunked files in the backend | backend only | read amplification (needs a lock and eviction) |
| Pace the backend's sends / larger client receive buffer | backend or client | burst loss of the OPEN reply (AWS only) |
| Scale the gateway on 5XX rate, the backend on an `Overloaded` log metric filter | configuration only | the mismatched scaling signals |

## Limitations

- Local runs used loopback and local disk. AWS repeated 1 % and 0 % only, with workers = 8; the workers intervention was not repeated on AWS.
- Experiment 1's intervention cells have 5 runs (main grid 10); the conclusions rest on whole cells flipping between 0/5 and 5/5.
- Experiment 3 is a single 36-minute run. Scale-in was not observed: it needs 15 quiet minutes, and the stack was torn down after the run.
- recv-loss, the client's retry counts, and `MAX_INFLIGHT` were left at their defaults.

## Files

| Path | What |
|---|---|
| `experiment1/run_exp1.py` | local driver: starts the backend, runs the stock client, parses logs, writes `results/grid.csv`, `results/workers.csv` |
| `experiment1/analyze_exp1.py` | `results/summary.md`, figures 1–3 |
| `experiment1/run_exp1_aws.py` | AWS driver through the ALB → `results/aws_loss1.csv`, `results/aws_loss0.csv` (+ `_rounds`, `_metrics` from `collect_metrics.py`) |
| `experiment2/analyze_exp2.py` | `results/amplification.md`, figure 4 |
| `experiment3/locustfile.py` | load test with status classification and a per-request log |
| `experiment3/collect_metrics.py` | `watch` (task counts), `pull` (CloudWatch per minute), `rounds` (missing chunks per download from the gateway log) |
| `experiment3/analyze_exp3.py` | `results/summary.md`, figure 5 |
| `note.md` | my working notes (Chinese), including the design of each experiment and the predictions made before running them |
