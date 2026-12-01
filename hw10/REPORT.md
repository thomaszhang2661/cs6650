# HW10: Replicated Key-Value Store — Leader-Follower vs Leaderless

**Jian Zhang · CS6650 · individual submission** \
**Repository:** <https://github.com/thomaszhang2661/cs6650/tree/main/hw10>

| Deliverable | Where |
|---|---|
| Leader-follower and leaderless database (one Go binary, three roles) | `src/` (`node.go`, `store.go`, `handlers.go`, `main.go`) |
| Load tester | `loadtest/main.go` (generator), `loadtest/analyze.py` (staleness and charts) |
| Dockerfiles, compose, deployment | `src/Dockerfile`, `loadtest/Dockerfile`, `docker-compose.yml`, `terraform/` |
| Unit tests | `src/cluster_test.go`, `src/store_test.go` |
| Raw data | `loadtest/results/aws/` and `loadtest/results/local/`: one CSV row per request, 16 runs each, plus each run's node `/stats`. Earlier, discarded local passes are kept in `loadtest/results/discarded-noisy-run/` (4.3). |
| TurboQuant write-up (Part I) | Section 7 below, and `TURBOQUANT.md` |

**What was measured, where.** The same 16 runs (4 configurations × 4 read/write mixes, 60 s each, about 12,000 operations per run) were done twice:

1. **AWS EC2, us-west-2a: the primary data set.**
   - Five `t3.small` nodes, each running a leader-follower container (:8080) and a leaderless container (:8081). The images were built on the instances from `src/Dockerfile`.
   - A `t3.medium` load tester in the same subnet, so no internet round trip is included.
   - Run on 1 Dec 2026, 05:40–05:58 UTC.
2. **Locally: a reproduction.** Both clusters as 10 processes on one laptop.

Both data sets give the same conclusions (Section 4.4). The Part D tests pass in both places.

**Headline results.**
- **Not one of ~240,000 reads returned a value older than an already-acknowledged write**, in any configuration, on either platform. This is R + W > N working.
- What the configurations trade is **latency, availability and how often a read lands inside an update window**. Within a window, follower reads saw the previous value up to **69%** of the time (W5R1, 90% writes) and essentially never with W1R5.
- **On latency alone, W=5/R=1 is best at 1% writes and W=1/R=5 at 10% and above.** The crossover is at about 4% writes, set by the ratio of one W=5 write (~1210 ms) to one R=5 read (~52 ms). W=3/R=3 never wins on latency, but it is the only configuration that survives a failed node for both reads and writes.

---

## 1. Design: how a write and a read work

### 1.1 One binary, three roles

Every node runs the same code. `MODE` and `NODE_ID` pick its role:

- **leader** (leader-follower, node 0): the only node that accepts `set`.
- **follower** (leader-follower, nodes 1–4): rejects `set` with 421 and the leader's URL, and serves reads.
- **leaderless** (nodes 0–4): any node accepts `set` and becomes that write's *coordinator*.

Discovery is static. Every node starts with the full ordered peer list (`PEERS`), and its index in that list is its id. Locally the peers are loopback ports. On AWS they are fixed private IPs chosen by Terraform before the instances exist, which is the "launch ahead and tell every container the IPs" approach the assignment suggests.

N is the size of the peer list (5). R and W can be changed at run time with `PUT /config {"w":3,"r":3}` on any node, which applies the change to every node. Validation rejects anything outside 1 ≤ R, W ≤ N.

### 1.2 Versions

Each key stores `(value, version)` with `version = (counter, node)`:

- **Leader-follower.** The leader is the only writer, so `counter` alone orders writes. The leader increments it under the store lock, so two concurrent writes to one key can never get the same version.
- **Leaderless.** The coordinator takes its local counter + 1 and attaches its own node id. Two coordinators can pick the same counter for concurrent writes. The node id then breaks the tie, the same way on every replica, so all replicas converge on one winner (last writer wins by version, not by wall clock).

Replicas apply an update **only if it is newer** (`Store.Apply`). This matters because each write replicates from its own goroutine, so two writes to one key can reach a follower out of order. `TestStoreApplyIgnoresOlder` checks this, and `/stats` counts how often it happened (`out_of_order_replicas_ignored`).

### 1.3 Write path (`Node.Write`, `replicateAll`)

1. Validate: the key must be non-empty, and the value must be present (`""` is allowed).
2. Store locally with the next version. **The coordinator counts as the first of the W acks.**
3. Replicate to the other N−1 nodes **one at a time, in a fixed order**, as the assignment specifies. For each node: send `POST /internal/replicate`. The receiver sleeps 100 ms, applies the update if newer, and replies 200. The coordinator then sleeps 200 ms.
4. As soon as W nodes hold the value, answer the client `201 Created` with the version. **Replication to the remaining N−W nodes continues in the background**: every node gets every write, but the client does not wait for the rest.

Write latency is therefore about **(W−1) × 300 ms**: W=5 ≈ 1.2 s, W=3 ≈ 0.6 s, W=1 ≈ 0. The last of N−1 replicas has the value about (N−2)×300 + 100 = 1000 ms after the write starts.

**Errors.** Each replica call has a 3 s timeout. A failed replica is logged and counted, and the coordinator moves on to the next. If fewer than W nodes ack, the client gets **503** with "write quorum not reached: k of W". **Nothing is rolled back**: the coordinator and the replicas that acked keep the value, so a later read may return a write the client was told failed. This is the primary/backup failure case from DSFFP Chapter 4. Fixing it needs a commit protocol (2PC or consensus), not just replication. A request to a follower answers 421 instead of forwarding, so the client learns where writes go.

### 1.4 Read path (`Node.Read`)

The node that receives `get` coordinates the read:

1. Read its own copy with no sleep (this is a client read, not a replica read).
2. If R > 1, read **R−1 other nodes in parallel**, chosen at random from all peers. For a follower this includes the leader. The replica answers `GET /internal/read`; followers sleep 50 ms first, the leader does not sleep.
3. Return the entry with the **highest version** among the R answers. If the R answers disagree, the response says `"diverged": true` (header `X-Replicas-Diverged`). This is how I measure how often "return the most recent version" actually had to choose.
4. If a replica fails, a spare is tried. If R answers cannot be collected, the client gets **503**.

**Why a read from a follower is consistent in all three LF configurations.** With R+W > N, every read set of R nodes overlaps every acknowledged write set of W nodes in at least one node, and that node has the newest version. W=5/R=1: every node has it. W=1/R=5: the read includes the leader, which always has it. W=3/R=3: 3+3 > 5. This is why a follower must coordinate its own quorum read rather than return its local copy. A follower answering locally with R=5/W=1 would return stale data right after the ack, because the followers are updated up to a second later.

**Leaderless W=N, R=1.** A read returns the receiving node's own copy, with no coordination. Every acknowledged write is on all N nodes, so a read *after* the ack is consistent. A read *during* the write can hit a node not yet updated: that is the inconsistency window the tests and the load test show.

### 1.5 Handover notes: the tricky parts

- **Background replication outlives the request.** `replicateAll` runs in its own goroutine and does not use the request context. The client may disconnect, and W<N writes return early, but the remaining nodes must still be updated. A crash of the coordinator mid-way leaves some replicas behind, and there is no anti-entropy or read repair yet. This is the first thing to add (see 5.7).
- **Resets are fenced by epochs.** Without this, replication still in flight from before a reset puts old data back afterwards. This was a real bug, found by the load test (4.3).
- **Out-of-order delivery.** Never assign the incoming value blindly. `Apply` compares versions.
- **The 200 ms sleep comes after every replication message**, including the one that completes the quorum. That is how I read "sleep for 200ms following each message to a Follower". It makes W=3 cost 2×300 ms, not 300+100 ms.
- **Config is not atomic across the cluster.** `PUT /config` writes locally, then broadcasts. During the broadcast, nodes can briefly disagree on R/W. The load tester changes config only between runs, after `/admin/reset`.
- **`local_read` is for tests only.** It bypasses the read protocol on purpose.
- **Diagnostics.** `/stats` shows per-node counts of coordinated writes and reads, divergent reads, replication failures and out-of-order replicas. It also counts *sleep overruns*: a simulated sleep that took more than 100 ms longer than asked. That counter separates host noise (scheduler or timer delay) from slow code; Section 4.3 explains why I needed it.

---

## 2. Tests (Part D)

`go test -race ./...` starts two real 5-node clusters in-process on loopback ports, with the real 200/100/50 ms delays. Setting `KV_LF_NODES` / `KV_LL_NODES` runs the same tests against a deployed cluster.

**All tests pass locally and against the AWS deployment.** The outputs are in `loadtest/results/local/unit-tests-local.txt` and `loadtest/results/aws/unit-tests-against-aws.txt`. The numbers in the table are from the local run. On AWS the test client was on my laptop, about 30 ms from Oregon, so it gets fewer polls per window: for example 16 of 40 stale `local_read`s for W=5, and 16–18 of 36–48 stale gets in the leaderless test. The fractions are similar, with fewer and coarser samples.

| Test | What it does | Result |
|---|---|---|
| `TestClusterLeaderFollowerConsistency` (W5R1, W1R5, W3R3) | `set` on the leader. After the ack, `get` on the leader and on **every** follower. | All return the acknowledged value and version, in all three configurations. Acks after ≈1.21 s (W=5), ≈0 ms (W=1), ≈604 ms (W=3). |
| `TestClusterLeaderFollowerLocalReadWindow` | Seed an old value, then `set` a new one. Every 10 ms during the write, `local_read` every follower. | W=5: **219 of 480** follower `local_read`s returned the old value during the write, and 0 followers were behind at the ack. W=3: **170 of 240** stale during the write, and exactly **N−W = 2** followers still old at the ack. W=1: ack is immediate, and **4** followers still old. All converge within about 1 s. |
| `TestClusterLeaderFollowerLocalReadUnderLoad` | 40 concurrent writes to different keys, each probed by `local_read` on a follower every 25 ms. | 798 of 1768 probes inside the windows were inconsistent. |
| `TestClusterLeaderlessWindow` | Write to node *c* (a different coordinator each round). During the write, `get` every other node. After the ack, `get` the coordinator and every other node. | During: **≈219 of 480** gets returned the old value (each round). After: coordinator and all others return the new value and version. |
| `TestClusterLeaderlessConvergence` | Five concurrent writes to one key through five coordinators. | All five got version counter 1. The node-id tie-break picks the same winner (`from-4`, version (1,4)) on every node. |
| `TestClusterResetFencesInFlightReplication` | W=1 write, reset while it is still replicating, then wait. | The old write does not reappear (regression test for the bug in 4.3; it fails with the epoch check removed). |
| `TestClusterAPI`, `store_test.go` | Empty key → 400, missing key → 404, `""` is a valid value, write to follower → 421, W>N → 400, versions +1 per write, older replica updates ignored, epochs never go back. | Pass. |

**The stale counts match a closed-form prediction.** This is how I know the tests measure the mechanism and not noise. Replica k (k = 1..4 in contact order) gets the update about t_k = 100 + 300(k−1) ms after the write starts: 100, 400, 700 and 1000 ms.

- **W=5 or leaderless, window ≈ 1200 ms.** A uniformly timed probe of a random non-coordinator sees the old value with probability (100+400+700+1000)/(4·1200) = **45.8%**. Measured: 219/480 = **45.6%**.
- **W=3, window ≈ 600 ms.** Followers 3 and 4 are old for the whole window. The prediction is (100/600 + 400/600 + 1 + 1)/4 = **70.8%**. Measured: 170/240 = **70.8%**.

---

## 3. Load-test methodology

### 3.1 How the generator works (`loadtest/main.go`)

`kvload` is an **open-loop** generator. Operations arrive as a Poisson process at λ = 200/s, whatever the latency of earlier operations. I chose open-loop for two reasons:

- A closed loop (N workers, each waiting for its last reply) would let the 1.2 s W=5 writes throttle the arrival rate. The read/write mix and the key timing would then depend on the configuration under test. With open-loop arrivals, all 16 runs see **statistically identical** traffic. They even use the same seed, so the same sequence of keys and operation types.
- Open-loop latency is not hidden by coordinated omission.

For each arrival the generator draws three things:

1. **Read or write.** A write with probability w ∈ {1%, 10%, 50%, 90%}.
2. **The key.** Zipf over K = 200 keys with exponent s = 1.2 (Go's `rand.Zipf`, P(rank k) ∝ (1+k)^−1.2). The hottest key gets **25.9%** of operations, the top 10 keys 63.9%, and the coldest 0.045%.
3. **The node.**
   - Leader-follower: writes go to the leader, reads to a uniformly random node (leader included).
   - Leaderless: both reads and writes go to a uniformly random node.

Every key is written once before the run starts (prefill, not measured), so reads find a value. Every operation is logged with its start and end time (µs, one monotonic clock), node, status and the version returned. The run lasts 60 s, about 12,000 operations. `analyze.py` decides staleness afterwards, from the full log.

### 3.2 Why reads and writes of the same key are close in time

The guarantee follows from the **thinning property of Poisson processes**. If operations arrive as Poisson(λ) and each independently picks key k with probability p_k and "write" with probability w, then:

- **writes to key k form a Poisson process of rate λ·w·p_k**, independent of everything else;
- the time from a read of key k back to the previous write of key k is therefore **exponential with mean 1/(λ w p_k)**;
- the chance that a read lands within T of a write to its key is Σ_k p_k (1 − e^(−λ w p_k T)).

Zipf concentrates p_k on a few keys, so these gaps are short exactly where most reads are. At w = 10%, the hottest key gets a write every **193 ms** on average, well inside the 1.2 s update window of a W=5 write. With the same λ but *uniform* keys (p_k = 1/200), that gap would be 10 s. Predicted share of reads within one W=5 window (1.2 s) of a write to the same key:

| writes | 1% | 10% | 50% | 90% |
|---|---|---|---|---|
| predicted, reads within 1.2 s of a write | 17.6% | 56.2% | 76.8% | 82.8% |
| predicted, median read-after-write gap | 8.0 s | 0.80 s | 160 ms | 89 ms |
| mean gap on the hottest key | 1.93 s | 193 ms | 39 ms | 21 ms |

The measured interval distributions (Section 4, third panel of each figure) match these predictions (Section 4.1). So the generator produces "local-in-time" traffic because of the Poisson-plus-Zipf structure, not by chance. Knobs: `-keys`, `-zipf-s`, `-rate`. More keys, a lower s or a lower rate spread the gaps out.

### 3.3 How staleness is measured

For each read of key k that started at t and returned version v:

- **Stale (vs acknowledged).** Some write to k was **acknowledged before t** with a version > v. This breaks "read your acknowledged writes". With R + W > N it must never happen.
- **In-window.** Not stale, but some successful write to k was **issued before t** with a version > v. The read landed in an update window and saw the previous value. This is allowed, since the write had not returned yet, and it is the inconsistency window as seen from outside.
- **Sanity check.** A read must never return a version that had not been issued by the time the read finished. Section 4.3 explains why I added this check.

Reads are split by who served them, as the assignment asks:

- Leader-follower: leader vs **follower**.
- Leaderless: the coordinator of the latest write to the key vs **another node**.

The server also reports whether the R replicas it read **disagreed** (`diverged`). This counts how often "return the most recent version" actually had to choose.

### 3.4 Environment

**AWS (`terraform/`).**
- **Nodes.** Five `t3.small` instances (2 vCPU, 2 GiB, Amazon Linux 2023) in the default VPC, us-west-2a, with fixed private IPs .200–.204. Each runs two containers with host networking: leader-follower on :8080 (node 0 is the leader) and leaderless on :8081.
- **Load tester.** A `t3.medium` (.205) in the same subnet. It waits until all 10 nodes are healthy, runs the 16 runs back to back and uploads the CSVs and the nodes' `/stats` to S3.
- **Build.** Terraform zips `src/` and `loadtest/` to S3, and each instance runs `docker build` with the same Dockerfiles used locally.
- **Learner Lab workaround.** Learner Lab's policy blocks a call that Terraform's `aws_s3_bucket` resource needs, so the bucket is created with the CLI and passed in.

**Local.** The same binaries as 10 processes on one laptop (Intel i7-8559U, 4 cores / 8 threads) over loopback, with the load tester on the same machine.

On both platforms the simulated delays (50–200 ms) are 2–3 orders of magnitude larger than a network hop (~0.3 ms loopback, ~0.5 ms in-VPC), so they dominate every result.

## 4. Results

All figures and tables are from AWS unless marked "local". The local versions of every figure are in `figures/local/`. The offered load was about 200 operations per second in every run (open loop), and there were **0 errors** in all 32 runs.

### 4.1 Latency and locality, per read/write mix

Each figure has three panels:
- **Left:** read latency.
- **Middle:** write latency.
- **Right:** the time from each read back to the latest write of the same key, as generated by the load tester.

Both axes are logarithmic, so a long tail shows up as a line that stays high on the right.

![](figures/aws/latency_w01.png)
![](figures/aws/latency_w10.png)
![](figures/aws/latency_w50.png)
![](figures/aws/latency_w90.png)

| Writes | Configuration | Read p50 | Read p99 | Write p50 | Write p99 | Mean per op |
|---|---|---|---|---|---|---|
| 1% | LF W5R1 | 0.7 ms | 2.1 ms | 1211 ms | 1239 ms | **14.7 ms** |
| 1% | LF W1R5 | 52.1 ms | 63.5 ms | 1 ms | 5 ms | 51.9 ms |
| 1% | LF W3R3 | 52.0 ms | 58.0 ms | 605 ms | 611 ms | 58.5 ms |
| 1% | Leaderless W5R1 | 0.7 ms | 2.0 ms | 1211 ms | 1226 ms | 14.8 ms |
| 10% | LF W5R1 | 0.6 ms | 2.7 ms | 1210 ms | 1239 ms | 124.1 ms |
| 10% | LF W1R5 | 52.1 ms | 61.3 ms | 1 ms | 4 ms | **47.1 ms** |
| 10% | LF W3R3 | 52.0 ms | 60.5 ms | 605 ms | 617 ms | 108.6 ms |
| 10% | Leaderless W5R1 | 0.6 ms | 2.5 ms | 1210 ms | 1228 ms | 126.7 ms |
| 50% | LF W5R1 | 0.6 ms | 3.3 ms | 1209 ms | 1259 ms | 607.8 ms |
| 50% | LF W1R5 | 52.1 ms | 60.7 ms | 1 ms | 3 ms | **26.5 ms** |
| 50% | LF W3R3 | 52.0 ms | 60.1 ms | 605 ms | 624 ms | 329.7 ms |
| 50% | Leaderless W5R1 | 0.6 ms | 2.3 ms | 1209 ms | 1227 ms | 607.8 ms |
| 90% | LF W5R1 | 0.6 ms | 6.6 ms | 1209 ms | 1402 ms | 1093.5 ms |
| 90% | LF W1R5 | 52.2 ms | 63.9 ms | 1 ms | 4 ms | **6.0 ms** |
| 90% | LF W3R3 | 52.0 ms | 58.2 ms | 605 ms | 643 ms | 550.4 ms |
| 90% | Leaderless W5R1 | 0.6 ms | 1.9 ms | 1209 ms | 1227 ms | 1088.5 ms |

*Bold: the lowest mean among the three leader-follower configurations at that mix.*

*Mean = average over all operations of the run (reads and writes), the cost a client sees per request at this mix.*

**The read–write interval panel is the same in all four configurations.** That is the point of an open-loop generator with a fixed seed: the workload does not depend on the system under test. Its shape matches the Poisson–Zipf prediction of Section 3.2:

| Writes | 1% | 10% | 50% | 90% |
|---|---|---|---|---|
| predicted: reads within 1.2 s of a write to the same key | 17.6% | 56.2% | 76.8% | 82.8% |
| measured (AWS, mean over the 4 configurations) | 21.0% | 56.2% | 76.3% | 82.6% |

(At 1% writes there are only 139 writes in the run, so the measured share has about ±8% relative sampling noise.)

### 4.2 Long tails

The complementary CDF, P(latency > x) on log–log axes, makes tails visible down to 1 request in 10,000:

![](figures/aws/latency_tails.png)

### 4.3 Staleness

![](figures/aws/in_window_reads.png)

| Writes | Configuration | Follower reads | Stale (vs acked) | In-window | In-window, % of follower reads | Diverged (R>1) |
|---|---|---|---|---|---|---|
| 1% | LF W5R1 | 9454 | **0** | 982 | 10.4% | — |
| 1% | LF W1R5 | 9454 | **0** | 0 | 0.0% | 18.0% |
| 1% | LF W3R3 | 9454 | **0** | 143 | 1.5% | 14.8% |
| 1% | Leaderless W5R1 | 10414 | **0** | 1024 | 9.8% | — |
| 10% | LF W5R1 | 8594 | **0** | 3318 | 38.6% | — |
| 10% | LF W1R5 | 8594 | **0** | 3 | 0.0% | 53.3% |
| 10% | LF W3R3 | 8594 | **0** | 719 | 8.4% | 48.7% |
| 10% | Leaderless W5R1 | 8944 | **0** | 3043 | 34.0% | — |
| 50% | LF W5R1 | 4772 | **0** | 2973 | 62.3% | — |
| 50% | LF W1R5 | 4772 | **0** | 0 | 0.0% | 74.2% |
| 50% | LF W3R3 | 4772 | **0** | 945 | 19.8% | 70.7% |
| 50% | Leaderless W5R1 | 4914 | **0** | 2507 | 51.0% | — |
| 90% | LF W5R1 | 939 | **0** | 648 | 69.0% | — |
| 90% | LF W1R5 | 939 | **0** | 0 | 0.0% | 80.9% |
| 90% | LF W3R3 | 939 | **0** | 239 | 25.5% | 78.2% |
| 90% | Leaderless W5R1 | 962 | **0** | 529 | 55.0% | — |

*Follower reads = reads served by a follower (leader-follower) or by a node other than the coordinator of the key's latest write (leaderless). Stale = older than a write already acknowledged when the read began. In-window = older than a write issued but not yet acknowledged. Diverged = the R replicas did not agree, so "return the most recent version" had to choose.*

**Two problems the measurements caught.** Both are fixed, and the data above is the final pass.

1. **Host noise, on the first local pass.** I ran `terraform` and package installs on the laptop during the first local pass, and the tails stretched to 1–2.6 s. To tell host noise from slow code, I added a counter of *simulated sleeps that overran by > 100 ms*. It was non-zero exactly where the tails were long. I discarded that pass and reran on an idle machine. On AWS the counter is **0 in all 16 runs**. The final local pass has small non-zero counts, which explains its somewhat heavier tails.
2. **A real bug: writes surviving a reset.** On one run (local W3R3, 90% writes), **912 reads returned versions that had not yet been issued in that run**.
   - **Cause.** With W=1 the leader acks at once and keeps replicating for ~1.2 s, so the previous run's replication was still in flight when the next run's `/admin/reset` cleared the followers. The late messages then put the old data back.
   - **Fix.** The epoch idea from DSFFP Chapter 4. A reset starts a new epoch, every replication message carries the epoch of its write, and a replica refuses older epochs (409) under the same lock as the store.
   - **Checks.** `TestClusterResetFencesInFlightReplication` fails without the fix and passes with it. `analyze.py` now checks every run for "versions from the future": 0 in all 32 runs. In the final local pass the fence refused 2–244 such leftover messages per W3R3 run.

### 4.4 Local vs AWS

| Writes | Configuration | In-window % (AWS / local) | Read p99 ms (AWS / local) | Write p99 ms (AWS / local) | Sleep overruns (AWS / local) |
|---|---|---|---|---|---|
| 1% | LF W5R1 | 10.4 / 10.5 | 2.1 / 15.1 | 1239 / 1427 | 0 / 4 |
| 1% | LF W1R5 | 0.0 / 0.0 | 63.5 / 121.7 | 5 / 16 | 0 / 35 |
| 1% | LF W3R3 | 1.5 / 1.3 | 58.0 / 87.7 | 611 / 703 | 0 / 15 |
| 1% | Leaderless W5R1 | 9.8 / 9.8 | 2.0 / 1.9 | 1226 / 1279 | 0 / 0 |
| 10% | LF W5R1 | 38.6 / 38.8 | 2.7 / 28.0 | 1239 / 1352 | 0 / 24 |
| 10% | LF W1R5 | 0.0 / 0.0 | 61.3 / 71.3 | 4 / 5 | 0 / 7 |
| 10% | LF W3R3 | 8.4 / 8.5 | 60.5 / 52.4 | 617 / 621 | 0 / 3 |
| 10% | Leaderless W5R1 | 34.0 / 33.9 | 2.5 / 0.9 | 1228 / 1228 | 0 / 0 |
| 50% | LF W5R1 | 62.3 / 62.0 | 3.3 / 1.0 | 1259 / 1278 | 0 / 6 |
| 50% | LF W1R5 | 0.0 / 0.3 | 60.7 / 87.4 | 3 / 10 | 0 / 114 |
| 50% | LF W3R3 | 19.8 / 20.6 | 60.1 / 79.9 | 624 / 690 | 0 / 29 |
| 50% | Leaderless W5R1 | 51.0 / 51.0 | 2.3 / 5.4 | 1227 / 1301 | 0 / 29 |
| 90% | LF W5R1 | 69.0 / 69.0 | 6.6 / 11.8 | 1402 / 1389 | 0 / 317 |
| 90% | LF W1R5 | 0.0 / 0.2 | 63.9 / 79.2 | 4 / 9 | 0 / 34 |
| 90% | LF W3R3 | 25.5 / 26.1 | 58.2 / 100.9 | 643 / 740 | 0 / 84 |
| 90% | Leaderless W5R1 | 55.0 / 55.4 | 1.9 / 8.9 | 1227 / 1262 | 0 / 0 |

Stale reads vs acknowledged writes: **0** of 119,805 reads on AWS and **0** of 119,805 locally. Errors: 0 and 0.

The staleness numbers agree to within about one percentage point, because they are set by the simulated delays and the generator, not by the platform. The local tails are heavier: 11 processes compete for 4 cores, and the sleep-overrun counter is non-zero there. On AWS each node has its own 2 vCPUs.

## 5. Discussion

### 5.1 Every latency number follows from the protocol

With sequential replication, the simulated delays fix the latency of each operation type almost exactly. The measured p50s on AWS sit within 1–10 ms of these formulas.

| Operation | Formula | Predicted | Measured p50 (AWS) |
|---|---|---|---|
| write, W=5 | 4 × (100 + 200) | 1200 ms | 1209–1211 ms |
| write, W=3 | 2 × (100 + 200) | 600 ms | 605 ms |
| write, W=1 | local store only | ≈ 0 | 0.6–0.7 ms |
| read, R=1 | local map lookup | ≈ 0 | 0.6–0.7 ms |
| read, R=3 or R=5 | R−1 replicas in parallel; followers sleep 50 ms, the leader does not | ≈ 50 ms | 52 ms |

So the mean cost per operation at write fraction w is roughly **w·L_write + (1−w)·L_read**:

- W5R1 ≈ 1210·w
- W1R5 ≈ 52·(1−w)
- W3R3 ≈ 605·w + 52·(1−w)

The measured means in the table of 4.1 follow these lines. This simple model answers "which is best".

### 5.2 Which leader-follower configuration does best at each mix

The crossover between W5R1 and W1R5 is where 1210·w = 52·(1−w), that is **w ≈ 4%**. One W=5 write costs as much as about 23 R=5 reads, so W5R1 wins only when reads outnumber writes by more than about 23 to 1. W3R3 has the same read cost as W1R5 and a higher write cost, so on latency **it is always beaten by W1R5**. It beats W5R1 only above w ≈ 8%.

| Writes | Best on latency | Why | What I would deploy |
|---|---|---|---|
| **1%** | **W5R1**: mean 14.7 ms vs 51.9 (W1R5) and 58.5 (W3R3) | 99% of requests are 0.6 ms local reads. The rare 1.2 s writes add 12 ms to the mean. Reads also spread over all 5 nodes, so read capacity grows with N. | W5R1, as long as a failed node may block writes until it is replaced. |
| **10%** | **W1R5**: 47.1 ms vs 108.6 (W3R3) and 124.1 (W5R1) | Past the 4% crossover. W5R1 now pays 0.1 × 1210 = 121 ms per operation in write latency. | W3R3. W1R5 is only 2.3× faster on the mean, and it gives up durability and read availability (5.3). |
| **50%** | **W1R5**: 26.5 ms vs 329.7 and 607.8 | Half of all operations would otherwise wait 0.6–1.2 s. | W3R3, unless losing the last ~1 s of acknowledged writes is acceptable. |
| **90%** | **W1R5**: 6.0 ms vs 550.4 and 1093.5 | Writes dominate, and W=1 writes cost ~0.6 ms. | W1R5 only for loss-tolerant ingest. Otherwise W3R3. |

### 5.3 Why latency is not the whole answer

The three configurations are equally *consistent*: 0 stale reads each, because R + W = 6 > 5 in all of them. They differ in what they cost elsewhere:

- **Availability under failure.**
  - W5R1 cannot complete a write if *any* node is down (W=5 needs all five).
  - W1R5 cannot complete a read if any node is down (R=5).
  - W3R3 survives **two** failed nodes for both reads and writes. It is the only one of the three that tolerates a failure at all. This is the same majority-overlap argument as in Chapter 4.
- **Durability.**
  - W1R5 acknowledges a write held on one node only. The followers get it 100–1000 ms later. A leader crash in that window loses an acknowledged write.
  - W3R3 holds every acknowledged write on 3 nodes.
- **Load per request.** Every write costs N−1 replica messages in every configuration, because every node is eventually updated. A read costs R−1. So:
  - W1R5 sends **every read to all five nodes**: the cluster's read capacity is that of one node.
  - W5R1 reads touch one node, so read capacity scales with N.
  - The leader handles every write in all three configurations, so it is the write bottleneck. Its tail shows this (5.6).
- **Tail amplification.** An R=5 read waits for the slowest of 4 replica replies, and an R=3 read for the slowest of 2. On AWS the read p99 is 61–64 ms for W1R5 vs 58–61 ms for W3R3 at the same p50. Locally the difference is larger (p99 122 vs 88 ms at 1% writes), because a slow replica is more likely there.

### 5.4 Staleness: who sees the window, and why

**Stale vs acknowledged: 0 everywhere.** That includes leaderless W=N/R=1, where every acknowledged write is already on every node. This is the result R + W > N predicts. The ~240,000 reads give it real weight: with up to 83% of reads issued within 1.2 s of a write to the same key, the windows were exercised constantly.

**In-window reads (follower reads that saw the previous value while a newer write was in flight):**

- **W5R1: 10% → 69%.** A follower read returns the follower's own copy, which is behind until the leader's sequential chain reaches it. Followers get the update after about 100, 400, 700 and 1000 ms. The model of 3.2 (Poisson writes per key, Zipf keys) predicts the share of follower reads that fall inside "their" follower's window: **8.8, 38.7, 62.7, 70.3%**. Measured: **10.4, 38.6, 62.3, 69.0%**. The window is fully explained by the replication schedule and the workload.
- **W1R5: about 0% (≤ 6 reads per run on AWS).** Every read includes the leader, and the leader stores a write before it starts replicating. The rare exceptions are reads that reached the leader a fraction of a millisecond before a write that the client had sent earlier.
- **W3R3: 1.5% → 25.5%.** A follower reads itself plus 2 random other nodes. It returns the old value only if **none of the three** has the write yet. That is likely early in a write, when only the leader and the first follower have it, and impossible after ~400 ms, when 3 of 5 nodes have it. Leader-coordinated reads (1/5 of reads) never see the window. So W3R3 cuts the in-window share to about a third of W5R1's.
- **Leaderless W=N/R=1: 9.8% → 55%.** The same sequential window as W5R1, but each node coordinates 1/5 of the writes and holds those versions immediately. So a node is more often already current, and at high write rates the share is lower than W5R1's (55% vs 69%).

**Divergent quorum reads.** For R > 1, the R replicas disagreed in **15% → 81%** of reads. Under a local-in-time workload, "return the most recent version" is the common case, not an edge case. That is exactly the logic the version numbers exist for.

**Caveat: in-window is not "linearizable".** One client can see the new value from a read that includes the leader, and another client can then see the old value from two lagging followers. A consistent snapshot across readers would need read repair or a read through the leader.

### 5.5 Leaderless: concurrent writes and lost updates

The `out_of_order` counter (replicas receiving an older version after a newer one) shows the difference between one sequencer and many:

- **Leader-follower: ≤ 823 per run on AWS.** These are only reorderings of a single sequence. Two writes 1 ms apart can swap order by the time they reach the fourth follower, and `Apply` correctly keeps the newer one.
- **Leaderless at 90% writes: 23,100.** Here concurrent writes to a hot key are numbered by **different coordinators**. Both get **201 Created**, but last-writer-wins by (counter, node) means one of them is silently discarded on every replica. That is a **lost update**: a client was told its write succeeded, and no read will ever return it. `TestClusterLeaderlessConvergence` shows the mechanism with five concurrent writers: all replicas converge, but on only one of the five values.

### 5.6 The long tails

- **Writes are nearly deterministic.** The distribution is a spike at the formula value, and the AWS p99 is within 1–3% of the p50 at low write rates. The tail grows with the write rate: W5R1 p99 is 1239 ms at 1% writes and **1402 ms at 90%**, where the single leader runs about 220 replication chains concurrently on 2 vCPUs. Leaderless W5R1 at 90% keeps a p99 of **1227 ms**, because the same chains are spread over five coordinators. The leader is a hotspot, and its tail shows it.
- **R=1 reads** have p50 ≈ 0.6 ms and p99 2–7 ms, with rare outliers up to ~50 ms (scheduler and GC pauses). W5R1 read p99 rises with the write rate (2.1 → 6.6 ms) because the nodes are busy with replication. Leaderless stays near 2 ms.
- **R>1 reads** have a hard floor at 52 ms and a short tail. The local tails are heavier on every metric, for the CPU-contention reason in 4.4.

### 5.7 Limits of this implementation, and what I would add next

- **No failover.** The leader is a single point of failure; I would add leader election with terms (Raft). No failures were injected in these runs.
- **No anti-entropy or read repair.** A coordinator that crashes mid-chain leaves some replicas behind for good.
- **Failed writes are not rolled back.** A write without quorum gets 503 but stays on the nodes that took it.
- **Sequential replication** is what makes write latency linear in W. A parallel fan-out would make W=5 cost about one round (~300 ms) instead of four, and the in-window share would drop with it.

## 6. Which database for which application

| Database | Strengths | Weaknesses | Good fit |
|---|---|---|---|
| **Leader-follower W=5, R=1** (synchronous replication) | Sub-ms reads from any node. Read capacity scales with N. Every acknowledged write is on every node, so durability is the strongest of the four. | Writes cost (N−1)·300 ms here, and any failed node blocks writes. | **Read-mostly data that must be fresh wherever it is read**: configuration and feature flags, product catalogs, user profiles, permission and directory data. Changes are rare and may be slow; reads are constant. |
| **Leader-follower W=1, R=5** (async replication, read-all) | Sub-ms acknowledged writes. Reads still return the latest acknowledged write. | One copy of a write for up to ~1 s, so a leader crash loses it. Every read touches every node, and any failed node blocks reads. | **Write-heavy ingest that is read rarely and can lose the last second on a crash**: telemetry or metrics "latest value", activity logs read by occasional reports. In practice I would rarely choose it over W3R3. |
| **Leader-follower W=3, R=3** (majority quorums) | Tolerates 2 of 5 nodes down for both reads and writes. Every acknowledged write is on 3 nodes. Cost is balanced between reads and writes. | Neither path is fast: ~52 ms reads and ~605 ms writes here. Still has one leader for writes. | **The default for mixed read/write data that must be consistent and available**: shopping carts and orders, inventory, account settings, session state. This is how majority-based stores (Raft logs, Cassandra `QUORUM`) are run. |
| **Leaderless W=N, R=1** | Any node accepts writes, so there is no leader to route to or to overload. Write load is spread (lower write tail than W5R1). Local sub-ms reads. | W=N blocks writes if any node is down. Concurrent writes to one key are resolved last-writer-wins, so **acknowledged writes can be silently lost** (5.5). | Data where **last write wins is the right semantics** and writes come from many places: presence and "last seen", user preferences, caches, device or session tokens. Not for counters, carts or anything read-modify-write, unless replaced by vector clocks or CRDTs. Real Dynamo-style systems use W < N with hinted handoff to stay writable. |

**Rule of thumb from these results.**
- Read/write ratio decides the latency winner. Here the crossover is ~4% writes, set by the cost ratio of one W=5 write to one R=5 read.
- Failure tolerance and durability decide what to deploy, and usually point to a **majority quorum** (W3R3).
- Leaderless is the choice when the *write path* must not depend on a single node, at the price of conflict resolution.

## 7. Part I: TurboQuant and scalability

**Reading.** Zandieh, Daliri, Hadian and Mirrokni, *TurboQuant: Online Vector Quantization with Near-optimal Distortion Rate* (arXiv 2504.19874, Apr 2025; ICLR 2026). I also used the Google Research blog post of 24 Mar 2026. Where the two disagree I give the paper's numbers and say what the blog claims.

**What it does, in one paragraph.** TurboQuant compresses high-dimensional vectors to 2–4 bits per coordinate. It targets two uses: the KV cache of an LLM, and the index of a vector database. It works in three steps:
1. Multiply each vector by a random rotation. After the rotation every coordinate follows the same known distribution, a Beta that approaches N(0, 1/d) in high dimension, and the coordinates are nearly independent.
2. Quantize each coordinate on its own, with a scalar Lloyd–Max quantizer precomputed for that distribution. This gives the MSE version.
3. For inner products, run that MSE quantizer at b−1 bits, then spend the last bit on a 1-bit Quantized Johnson–Lindenstrauss (QJL) sketch of the residual. This makes inner-product estimates unbiased.

The paper proves the distortion is within a constant factor of about 2.7 of the information-theoretic lower bound (1/4^b). It reports "absolute quality neutrality with 3.5 bits per channel and marginal quality degradation with 2.5 bits per channel".

### 1. Find the real bottleneck first. Here it is data movement, not arithmetic.

The first lesson of this course: before scaling anything, find what saturates. In HW8 that was the database round trip, not the Go handler. In HW10 it is the replication messages, not the hash table.

The paper starts the same way. LLM latency is "primarily attributed to communication bottlenecks between HBM and SRAM on accelerators, or across distributed clusters". In autoregressive decoding, each new token reads the whole KV cache of its sequence once and does little arithmetic per byte. So the GPU waits on memory, much as a service waits on its database.

**Back of the envelope.** I assume these model dimensions (they are not from the paper): Llama-3.1-8B, the model the paper evaluates, has 32 layers, 8 KV heads and head dimension 128.
- KV cache per token: 2 (K and V) × 32 × 8 × 128 values × 2 bytes ≈ 128 KiB in 16-bit.
- A 128k-token context: about 16 GiB per sequence.
- At 3.5 bits per value: about 3.5 GiB.

On an 80 GB GPU with about 16 GB of weights, that is the difference between 4 concurrent long-context sequences and about 18. **Compression increases capacity, capacity allows a bigger batch, and the bigger batch is the throughput.** This is the same chain as "more connections in the pool → more requests in flight → more throughput" in HW8, once Little's law (L = λW) is applied to sequences instead of requests.

### 2. No coordination: the algorithm is stateless and data-oblivious.

The property I find most "distributed systems" is that TurboQuant needs no knowledge of the data:
- no calibration;
- no codebook trained with k-means;
- no per-dataset tuning.

The rotation and the scalar codebooks depend only on the dimension d and the bit width b. So every vector is compressed independently, the moment it is produced. KV entries can be quantized as tokens stream out of the model, and vectors can be inserted into an index one at a time.

Compare this with Product Quantization (PQ), which runs k-means over the dataset before indexing. That is a global, synchronizing pass over all the data, like a MapReduce job that must finish before anyone can be served. The paper's Table 2 reports 4-bit quantization time:

| d | PQ | RabitQ | TurboQuant |
|---|---|---|---|
| 1536 | 239.75 s | 2267.59 s | **0.0013 s** |
| 3072 | 494.42 s | 3957.19 s | **0.0021 s** |

This mirrors why stateless services scale horizontally and stateful ones need coordination. When the work for each item depends on nothing shared, you add workers and the work splits with no shared state to coordinate on. The same holds for GPU threads quantizing coordinates and for nodes building shards of an index. There is also no retraining step when the data distribution drifts, which is otherwise operational state you have to manage.

### 3. Randomization removes hot spots: a random rotation works like hashing a skewed workload.

Real KV caches have **outlier channels**: a few coordinates with much larger magnitude than the rest. A quantizer must then choose its range for the outliers, which wastes resolution on the many normal channels, or clip them. This is the hot-key problem from this course. My HW10 load generator draws keys from a Zipf distribution, and the hottest key gets about 26% of all traffic. In a partitioned store that one shard becomes the bottleneck, and the usual fix is to hash keys so load spreads evenly.

TurboQuant's random rotation does the same thing to the energy of a vector. After the rotation no coordinate is special, and every coordinate has the same known distribution. **One fixed quantizer is then near-optimal for every coordinate**, just as uniform hashing lets one shard size fit every shard.

The paper still handles the leftover skew explicitly, like a "hot tier". For the 2.5-bit setting, 32 outlier channels get 3 bits and the other 96 get 2 bits: (32×3 + 96×2)/128 = 2.5 effective bits. This is skew-aware capacity allocation, the analogue of giving a hot partition more replicas.

### 4. Metadata overhead is a scalability tax, and per-item overhead adds up.

The blog notes that conventional block quantizers store a scale and zero point per small block in full precision. That "can add 1 or 2 extra bits per number", which is a 30–60% tax at a 3-bit target. The paper's MSE quantizer needs no per-block constants: for non-unit vectors it stores one L2 norm per vector. (The blog attributes the "no normalization" property to the polar-coordinate stage, PolarQuant. The paper itself presents the rotation plus Lloyd–Max design and lists PolarQuant as a baseline.)

This is a lesson I kept relearning in the homeworks: per-request headers, per-message acks and per-row index entries look negligible alone and dominate at scale. Replication in HW10 shows it plainly. Every write costs 2(N−1) extra messages, so going from N=3 to N=5 doubles the replication traffic, before any extra waiting for acks.

### 5. Know the lower bound, so you know how much headroom is left.

The course keeps returning to impossibility results and limits: CAP, FLP, Amdahl's law, the speed of light between regions. Their practical value is telling you when to stop optimizing one thing. TurboQuant proves:
- a lower bound: no quantizer can beat D_mse ≥ 1/4^b;
- an upper bound: its own D_mse is at most (√3·π/2)/4^b, about 2.7× the lower bound, and closer at low bit widths (about 1.45× at b=1).

So the remaining gain from better quantization at a fixed bit budget is bounded and small. Further gains must come from elsewhere, such as fewer bits on fewer tokens (eviction or sparsity) or better scheduling. The decision is the same as in HW10: R+W>N is necessary for strong reads, and once you have it, more replicas buy durability and availability, not more consistency.

### 6. A correctness guarantee for the aggregate, not for each piece.

The MSE-optimal quantizer is **biased** for inner products, "particularly exhibiting significant bias at lower bit-widths". Attention scores and nearest-neighbor search both depend on inner products. TurboQuant's fix does not spend more bits on the first stage. It adds a cheap 1-bit QJL correction on the residual, whose estimate is unbiased with bounded variance (Var ≤ (π/2d)·‖y‖² per the paper's lemma).

This is the shape of a quorum read in my HW10 store:
- **Individual parts can be wrong.** A single quantized coordinate can be off, and a single replica can be stale.
- **The protocol makes the combined result right.** The estimate is unbiased because of the QJL stage. The read returns the latest acknowledged write because R+W>N forces overlap.

In both cases you reason about the guarantee of the whole protocol, not of any one component.

### 7. A tunable knob between cost and quality, like N/R/W.

Bits per channel is a dial:
- 3.5 bits: LongBench average 50.06, identical to the 16-bit cache, on Llama-3.1-8B-Instruct.
- 2.5 bits: 49.44, which is "marginal degradation".

Needle-in-a-haystack retrieval from 4k to 104k tokens scores 0.997, the same as full precision, at a memory ratio of 0.25 (KIVI scores 0.981 and SnapKV 0.858). This is the same engineering situation as choosing W and R in this assignment. No setting is "correct". You pick the point on the latency/consistency curve, or here the memory/accuracy curve, that the application can tolerate, and you measure it under your workload.

### 8. Smaller state makes the whole distributed system cheaper.

Most benefits beyond one GPU come from moving less state:
- **Disaggregated serving.** Systems that prefill on one pool of GPUs and decode on another ship the KV cache across the network for every request. A 4–5× smaller cache is a 4–5× smaller transfer. This is directly relevant to the gateway and replica simulation I am building for the final project (TIDE), where moving KV state between replicas is a cost the router has to weigh.
- **Prefix and KV caching across requests.** More cached prefixes fit per node, so the hit rate goes up. A larger cache in the same memory is the oldest scalability trick in this course.
- **Vector databases.** A smaller index fits in RAM on fewer shards. Fewer shards mean less scatter-gather fan-out per query, and less fan-out means a lower tail: the more shards a query waits on, the more likely one of them is slow.

### 9. Read the benchmark critically, as the course trained us to.

Two caveats, in the spirit of "measure end to end, and know your baseline".
- **The headline speedup is not an end-to-end number.** The blog's "up to 8x performance increase" is for computing attention logits with 4-bit keys versus *32-bit* unquantized keys on an H100, against a JAX baseline. It is a kernel number. The paper's experiments ran on a single A100. By Amdahl's law the end-to-end speedup depends on what fraction of decode time attention takes, and a 32-bit baseline flatters any method compared with a 16-bit one.
- **The blog's wording is stronger than the paper's.** The blog says "at least 6x" memory reduction and "zero accuracy loss". The paper says "a factor exceeding 5×" (and "at least 4.5×" in the LongBench section) and "quality neutrality at 3.5 bits".

Neither caveat weakens the idea. They are the same discipline as reporting p99 and not only the mean: what matters is which number the system will actually see.

---

**Takeaway.** TurboQuant applies several lessons from this course at once:
- find the bottleneck (bytes moved, not FLOPs);
- remove coordination (data-oblivious, online, each vector independent);
- use randomization to flatten skew (rotation as hashing);
- cut per-item overhead;
- know the theoretical limit;
- guarantee correctness for the aggregate rather than for each part.

The result moves the cost/quality frontier of serving LLMs and vector search at scale.

## 8. Use of AI

As the assignment requires, here is what was AI-assisted. I used **Claude Code (Anthropic)** throughout this assignment:

- **Code.** It wrote the first implementation of the KV service (`src/`), the unit tests, the load generator and analysis (`loadtest/`), the Dockerfiles, the compose file and the Terraform.
- **Experiments.** It ran the local and AWS experiments and produced the figures.
- **Writing.** It drafted this report, the TurboQuant write-up and the draft of the Chapter 4 reading post.
- **Facts.** The TurboQuant numbers were checked against the paper's text. Where the Google blog and the paper differ, the paper is cited.

*[Jian: edit this paragraph to state accurately what you designed, reviewed, changed and verified yourself before submitting.]* For the mock interview, Section 1.5 (handover notes) and Sections 5.1–5.5 are the parts to know: the write path, the read path, R + W > N, the epoch fix, and why each configuration wins where it does.
