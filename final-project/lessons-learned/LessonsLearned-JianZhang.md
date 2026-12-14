---
title: "Lessons Learned: TIDE"
subtitle: "CS6650 Final Project, Fall 2026 · Jian Zhang · WS4: data path (simulated replica, SSE, gateway)"
---

## Where I started

I came into CS6650 from physics and then ML engineering, where I worked on LLM inference. I knew how a model server behaves on one GPU. I had never thought hard about what happens between machines: who decides where a replica runs, what happens when the process making that decision dies, and how to tell a real result from an artifact of the test harness.

The homework built that up one layer at a time:

- HW1 was a single Gin service and a load test.
- HW3 was mutexes, `sync.Map` and RPC.
- HW2, HW4, HW5 and HW6 put services on EC2 and ECS with Terraform and added Prometheus and Grafana.
- HW7 compared synchronous and asynchronous order processing.
- HW8 compared MySQL with DynamoDB.
- HW10 built a replicated key-value store, leader-follower and leaderless.

TIDE used almost all of it. Our team built a small LLM inference cluster:

- three schedulers keep the control state in Raft;
- two agents host simulated GPU replicas;
- a gateway routes each request and streams tokens back.

I owned WS4, the data path: the simulated replica engine (`internal/sim`), the Server-Sent Events writer and reader (`internal/sse`), and the gateway (`internal/gateway`, `cmd/gateway`). Later I also wrote `cmd/scheduler`, ran the pilot that fixed our load level, and ran local dry runs of all three experiments.

Below are the things that went wrong, why, and what I would do next time.

## 1. The bug I wrote and my tests could not see

My simulated replica runs continuous batching. Each iteration takes the waiting sequences out of `joining`, sleeps for the modelled step time without holding the lock, and then emits one token for every sequence. `Stop()` ends every live sequence with `stream_broken`. It found them by walking `active` and `joining`.

The hole: during the sleep, the sequences that had just joined were in neither list. They lived only in a local variable of the loop goroutine. A `Stop()` in that window never reached them. Their channels never closed, their KV budget was never freed, and the gateway relay waited for its 60-second deadline. In the first iteration every sequence is in that state, so stopping an agent during prefill hung the whole batch.

I didn't find it; Siyue did, after the first merge (PR #8). I had 13 tests, and the timing tests were exact to the millisecond because I injected the sleep function. But my `Stop` test called `Stop()` immediately after `Admit()`, so the sequences were almost always still in `joining`. The test passed for a reason unrelated to what it was meant to check.

To confirm the fix, I wrote a test that injects a sleep which signals when it starts and then blocks until `stop` closes. That forces `Stop()` into the middle of an iteration every time. On `main` it hung. On the fix it passed 20 times in a row under `-race`.

**What I learned.** This is HW3's lesson, in a form I didn't recognize. A lock protects the data it covers, but a sequence moved into a local variable is no longer covered, and nothing complains. The invariant I should have written down is: *every admitted, unfinished sequence is reachable from the engine's fields.* Next time I would:

- state that invariant in a comment;
- test it at every point where the loop gives up the lock;
- use the injected clock to stop at each blocking point on purpose, not only to make timing exact.

I already had the right tool and used it for the wrong purpose.

## 2. Measuring recovery is harder than recovering

While reviewing Jingyu's Raft store and checker (PR #5), I found that a leader kill could look like it recovered in 0.10 s when the real catalog recovery was 2.40 s. There were two causes:

- The fault script stamped the kill time *before* sending the kill.
- The analysis counted a successful catalog read from *any* scheduler, so the old leader, still alive for a few hundred milliseconds, counted as "recovered".

Later a native test produced a 0.04 s recovery for a different reason. The killed process lingered as a zombie, so the script's "is it gone yet?" check passed a second late.

Both errors made the system look *better* than it was, which is what makes them dangerous. What caught them was that the design doc had a sanity bound written down in advance. A follower starts an election 1–2 s after the leader's last contact, so catalog recovery must land between 1 and 2.5 s. A number below 1 s is not good news; it is a measurement bug.

**What I learned.** This is the habit from physics I most want to keep: write the expected range *before* the experiment, from first principles, and treat a result outside it as a question. In this course it connects to failure detection and leader election. "Recovered" has to be defined precisely: the first successful read from a scheduler *other than the one killed*, timed from the moment the kill is known to have landed. Clocks matter too. The checker, the replayer and the fault script all run on one host so they share a clock, and that was a deliberate design decision, not an accident.

## 3. One shared seed is not a prediction

Our offline model (Python) predicted a 38.9% rejection rate at r = 0.25. The pilot measured 44.9% on my laptop, and Siyue's Docker run gave 44.6%. At first we accepted a plausible mechanism: each decode step overshoots the cost model a little, so slots are held longer and near saturation that becomes many more 429s. It went into the PR discussion as "the sentence for the report".

It was mostly wrong. Measured, the overshoot was only about 0.8% per step. The real issue was that the gateway (Go) and the model (Python) use different random number generators, so "seed 42" routes requests differently in each. The model's seed 42 happened to sit at the bottom of its own spread: over 20 seeds the model gives 38.9–43.7%. We switched every prediction to a median and [min, max] over 20 seeds. Against that range the r = 0.25 pilot is 1.2 points above the top, not 6 points off, and 17 of the report's 22 experiment medians fall inside their ranges.

**What I learned.**

- A mechanism that sounds right is a hypothesis until it is measured. I knew this from physics and still let it slide when the explanation was convenient.
- One run of a stochastic model is one sample, not a prediction. That's obvious for measurements and easy to forget for models.

The step-time effect turned out to be real in one place, the saturated E2 cell (8× load, 2 replicas). There, seven processes sharing a few laptop cores made each token about 1.8% slower than the model. Feeding that into the model moved the prediction from 0.991 to 0.910 requests/s, close to the 0.87–0.90 I measured. On AWS, with one process per machine, the cell was in range. So the same explanation was wrong for one cell and right for another, and only measurement told them apart.

## 4. The spec drifted while nobody was looking

Our design doc was meant to be the specification, and the repo had a CI check on every pull request. Still, when I ran the experiments as the doc described them, I found disagreements with the run harness in seven places:

- the harness's seeds were 42–44, while the doc and the model used 43–45;
- the harness rebuilt the cluster between E1 runs, while the doc kept it and restarted only the gateway;
- the pilot ran 3 of the 5 rates;
- E3's fault time was 120 s instead of 60 s;
- the `--limit-s` flag the doc named didn't exist;
- `predictions.json` still held numbers from the proposal;
- `model.py` wasn't in the repo.

I had caused one of these drifts myself. The deploy scripts started the gateway with `-seed`, which my gateway didn't have, so it would have exited at start on AWS (fixed in PR #6).

None of this was anyone being careless. The harness was written before the design settled, and nobody diffed the two afterwards. Freezing a contract first worked well for Go types: `internal/api` let four people build in parallel and merge in two days, because the compiler checks every use. It did not work for command-line flags, shell-script defaults or numbers in a JSON file, because nothing checks those.

**What I learned.** A specification that nothing checks drifts. Next time I would put every experiment parameter (seeds, rates, fault time, limits) in one config file that both the harness and the doc's tables read, and test that the deploy scripts pass only flags the binaries define. Writing the seven items into a GitHub issue (#10) instead of chat also helped. Siyue closed all of them in one PR, and the issue now shows why each change was made.

## 5. The same signal that wins E1 loses E3

The result I find most interesting is one where a design decision helps in one experiment and hurts in another.

- **E1:** `least_inflight` rejected 9.4% of requests against 15.4% for `random` on AWS. Our replicas have no queue, so filling the emptier replica first means a request is rejected only when both replicas are nearly full.
- **E3, agent kill:** the dead replica stayed in the catalog for about 5 s, until the heartbeat detector declared the node lost. When its streams broke, its in-flight count dropped to 0, so to `least_inflight` it looked like the idlest replica in the cluster. Nearly every new request in that window went to it and got a 502. In my local dry runs, new requests under `least_inflight` took 5.4–6.4 s to succeed again, about the length of the gap. Under `random` they took 0.2–1.6 s, because about half the requests went to the live replica anyway.

The fix the course would point to is a passive health check or circuit breaker at the gateway. A failed connection should remove a replica from routing immediately, instead of waiting for the control plane's 4–7 s timeout. The timeout itself is a trade-off from the failure-detection lectures: shorter means faster recovery but more false alarms on nodes that are only slow.

The leader kill showed the other side of our design. Raft is only in the control plane, and the gateway routes on a cached catalog that stays usable for 2 s. So a leader failure failed zero requests in the AWS runs, while the control plane correctly refused to place anything without a quorum. That's the CAP choice from lecture made concrete: consistency for placement decisions, availability for requests, and the cached catalog is what lets us have both.

One smaller surprise: on one scheduler, the Raft commit index was 273 while the applied index was 15. Every linearizable catalog read is a `VerifyLeader` plus a `Barrier`, and each barrier appends a log entry. Before this project, "linearizable reads cost something" was a sentence from lecture. Here the cost showed up as a number in our own logs.

## 6. Working with an AI coding agent

I wrote much of WS4 with Claude Code: the engine, the gateway, `cmd/scheduler`, most of the tests, and the scripts for the pilot and dry runs. I also used it when reviewing teammates' pull requests, including the PR #5 review in section 2. The bottleneck didn't disappear; it moved. Writing code got cheap, and deciding whether it was right became most of the work. Every lesson above is a case where the code looked finished:

- Section 1: the `Stop` bug passed 13 green tests that the same author had written. The code and its tests shared a blind spot.
- Section 2: the 0.10 s recovery came out of tooling that ran without errors.
- Section 3: the overshoot story was a fluent explanation that turned out to be wrong.

What worked was the same discipline I would apply to a new teammate's code:

- review against the design doc, not against the code's own comments;
- reproduce a bug before accepting a fix;
- check every number against a bound written down beforehand.

Next time I would ask for adversarial tests first. For example: "write the test that would fail if `Stop` missed a sequence". That's better than asking for tests after the code exists, because then the tests inherit the code's assumptions.

## What I would do differently

1. **Write invariants, not just tests.** For each concurrent component, write down what must always hold, and use injected clocks to break execution at every point where a lock is released.
2. **Write the predicted range before every measurement**, from first principles or a model run over many seeds, and treat any result outside it as a bug until shown otherwise.
3. **Keep one source of truth for experiment parameters**, read by both the harness and the documentation, and check cross-workstream interfaces (flags, scripts, file formats) the way the compiler checks Go types.
4. **Run the whole experiment early, at small scale.** My local dry runs found more problems in two days than reading the code had, and on AWS two more problems appeared that only real machines expose: heartbeat timing at start-up and container file permissions.
5. **Leave unexplained numbers visible.** In one local run the leader's catalog stalled for 0.78 s just before the kill, and I never reproduced or explained it. I noted it rather than dropping it, and I'd still like to know what it was.

## Looking back

On Day 1 I could write a web service and load-test it. Now I can explain why our leader failure cost nothing and our agent failure cost five seconds, and point to the line of design that causes each. I can also tell when a number is too good to be true. The skill I value most from this project is less about Raft or batching. It is being able to tell, for any number on a slide, how I would know if it were wrong.
