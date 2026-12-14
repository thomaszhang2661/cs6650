# TIDE: a replicated control plane and gateway for simulated LLM inference

Nov 17, 2026 · @Siyue Chen

CS6650 Homework 9 · Project liftoff · Due Nov 23, 2026

Team: Siyue Chen, Jingyu Zhang, Tian Lu, Jian Zhang

## 1. Problem, Team, and Overview of Experiments

**Why this project.** Decisions about LLM serving, such as which replica gets a request or how many replicas to run, only show their effect under real inference traffic on many GPUs. Students and most small teams do not have that cluster. Teams that do have one rarely run failure experiments on it, because a mistake hits real users.

Synthetic load does not fill the gap. Inference requests vary a lot in size: in the Azure trace, prompts average 1,112 tokens and outputs average 274, with a long tail. A typical request holds a batch slot for about 7 s, so a few long ones can fill a replica. Requests also arrive in bursts, and a replica runs its whole batch together, so one 4,000-token prompt slows every request beside it. A load generator that sends same-sized requests at a steady rate misses all of this.

TIDE keeps the distributed parts real and simulates only the GPU. The Raft control plane, node agents, gateway, network, token streaming and fault injection run as real Go processes on EC2. Each replica replaces the GPU with a cost model: it batches requests, waits as long as a real step would take, and streams tokens back. We replay real arrival times and token counts from the Azure LLM Inference 2023 trace, and speed the replay up or slow it down to change the load. The whole cluster is seven `t3.small` instances at about $0.15 per hour.

This gives inference platform teams a cheap way to compare routing, scaling and recovery policies on production-shaped traffic before they buy GPUs. The simulator's constants are not fitted to real hardware, so our results compare policies rather than predict absolute latency. Fitting the model to a real vLLM replica is our first piece of future work.

**Stakeholders and questions.** Our stakeholders are the inference platform team and the application teams that call its API. TIDE answers three questions:

1. Does load-aware routing reject fewer requests than random routing, and does that still hold while a node is down?
2. Does going from 2 to 4 replicas double capacity?
3. After the leader or a node dies, how long does recovery take, how many requests fail, and does the system ever double-book a slot or send traffic to a replaced replica?

**Team.**

| Member | Owns | Brings |
| --- | --- | --- |
| Siyue Chen | Scheduler, node agent, the shared `api` contract | Wrote the design doc. Has built a GPU job control plane as a personal project. |
| Jingyu Zhang | Raft state machine, recovery, invariant checker | Built backend services at a fintech startup, including retry and per-endpoint failure tracking for webhook delivery. |
| Tian Lu | Trace replay, AWS deployment, observability | Proposed the LLM inference gateway that this project grew from. Familiar with AWS observability stack. |
| Jian Zhang | Gateway, simulated replica engine, streaming | **\[TODO Jian: one line on background\]** |

**Experiments.** Each experiment answers one of the questions above. E1 compares the `random` and `least_inflight` routing policies by rejection rate (the share of requests that get HTTP 429), goodput and time to first token (TTFT). E2 runs 2 and 4 replicas at two load levels and compares goodput. E3 kills the Raft leader or a node agent during a replay and measures recovery time, failed requests by cause, and invariant violations.

**Role of AI.** No model runs inside TIDE. AI matters in two places: the workload we simulate is LLM inference, and we write the code with AI coding tools working from a locked design doc (Section 2).

**Observability.** Every process exports Prometheus metrics and JSON logs. The replayer writes one CSV row per request, and every figure comes from those rows. A checker polls all three schedulers every 100 ms and tests five safety invariants on each snapshot.

## 2. Project Plan and Recent Progress

The design is finished and has been checked against a model. Coding starts at M0 on Nov 18.

**Progress so far.**

- **Oct 26.** We merged two project ideas, a GPU scheduler and Tian's inference gateway. We cut training jobs, quotas and preemption so four people can finish in time.
- **Nov 3.** Design doc v1.0 fixed every interface between members, including the shared Go `api` package, the Raft commands, HTTP status codes, the result CSV and the metric names. It also lists the acceptance tests each person must pass.
- **Nov 16.** We built the 400-request trace window and an offline model of the data path. Running the model exposed five problems in the experiment plan, which design doc v1.1 fixes (Section 6).
- **Nov 17.** The repository is created. No Go code is merged yet.

**Timeline.** A gate counts as passed only when its demo runs from a clean checkout of `main`.

| Gate | Date | Demo |
| --- | --- | --- |
| M0 Contracts | Nov 18 | All four approve v1.1. The shared packages and CI are merged. |
| M1 Data path | Nov 23 | The gateway serves simulated replicas on two agents. A local replay lands within 3 points of the model's rejection rate. |
| M2 Control plane | Dec 1 | Three schedulers elect a leader, place replicas, and keep every placement after the leader is killed. |
| M3 Recovery and AWS | Dec 5 | Killing an agent moves its replica. The full stack runs on 7 EC2 instances, and the code is frozen. |
| M4 Results | Dec 10 | All 27 runs are done, and a script generates every figure. |
| Final | Dec 14 | Report and demo. |

**Who is doing what.**

| Owner | Workstream | Tasks | Experiments |
| --- | --- | --- | --- |
| Siyue | WS1 Control logic | Placement, reconcile loop, failure detector, node agent, generation fencing | E2, E3 |
| Jingyu | WS2 Raft and recovery | State machine, `hashicorp/raft` integration, invariant checker, fault scripts | E3 |
| Tian | WS3 Bench and deploy | Trace replayer, analysis scripts, Docker Compose, Terraform, Prometheus, CloudWatch | E1, E2 |
| Jian | WS4 Data path | Simulated replica, gateway routing, SSE streaming | E1 |

**AI in the plan.** Each member hands their sections of the locked design doc to an AI coding tool with the same prompt. The tool first lists the types it will create, then writes the tests the doc names, then the code. Finally it reports every place where the doc was unclear. It may only write inside its owner's packages and must use the shared contract unchanged.

The main benefit is speed. Four people can build about ten packages in three and a half weeks. Writing a spec precise enough for an AI also forced us to settle every status code and timeout before coding, and an AI review of the plan found five problems before any code existed.

The main cost is review. AI-written Raft and concurrency code often looks right and is wrong, so every package needs `go test -race` and a human reviewer. Separate AI sessions drift apart on names and behavior unless the contract is frozen, which is why the design doc took several rounds. Each owner also explains their package at the weekly sync, so nobody owns code they do not understand.

## 3. Objectives

**Short-term (by Dec 14).** Pass all five gates and finish the 27 runs on AWS. Report a measured answer to each question in Section 1, next to the model's prediction. Show that the five invariants hold in every checker snapshot, including during leader and node kills.

**Long-term (after the course).** The first step is to replace one simulated replica with a real vLLM replica on a GPU and fit the cost model to it. That turns our policy comparisons into absolute numbers. After that, we plan to add:

1. Health-aware routing, with outlier ejection and one retry, to remove the failures E3 finds.
2. Prefix-affinity routing, so requests that share a prompt prefix reuse a replica's KV cache.
3. Autoscaling driven by the gateway's rejection rate, including scale-down.
4. Several gateways, each seeing only part of the traffic.
5. Training jobs with quotas and preemption on the same GPUs.

**Observability.** Metric names, log events and CSV columns are part of the frozen contract, so later work can keep the same dashboards and analysis scripts. The next steps are distributed tracing keyed on the request id, and running the checker continuously as an alert.

**Performance, reliability and cost for deployers.** TIDE has no AI component at runtime. A team that puts it in front of real models still gets these controls:

- **Performance.** The gateway measures TTFT, inter-token latency and rejection rate for each replica.
- **Reliability.** A leader failure does not interrupt running streams, and generation fencing keeps traffic away from replaced replicas.
- **Cost.** Each slot is one GPU, and E2 shows how many rejections an extra slot removes. Bounded admission stops one overloaded replica from slowing every request it holds.

## 4. Related Work

**Course readings.**

- **Raft** (Ongaro and Ousterhout, 2014). Our three schedulers replicate placement state with the `hashicorp/raft` library, which Consul and Nomad also use. We do not implement consensus ourselves. We measure what happens to placement and traffic when the leader dies.
- **Time, clocks and ordering** (Lamport, 1978). Raft terms and per-replica generation numbers act as logical clocks, so no decision in TIDE depends on wall-clock time.
- **CAP** (Gilbert and Lynch, 2002) and **FLP** (Fischer, Lynch and Paterson, 1985). Without a quorum, TIDE refuses to place replicas, so it picks consistency over availability. Raft's random election timeouts keep it live in practice.
- **MapReduce** (Dean and Ghemawat, 2004). MapReduce reruns a failed worker's task on another machine. TIDE does the same with the replicas of a lost node.
- **Amdahl's law.** E2 checks whether the single gateway limits scaling before the replicas do.

**Outside work.**

- **Borg** (Verma et al., 2015) and **Kubernetes**. TIDE copies their basic shape: a declared desired state, a reconcile loop, and heartbeats from node agents.
- **Fencing tokens** (Kleppmann, *Designing Data-Intensive Applications*, ch. 8). The replica generation number is a fencing token, and the agent checks it on every command and request.
- **Orca** (OSDI 2022) and **vLLM** (SOSP 2023). Our simulated replica follows their continuous batching. New requests join a running batch between token steps, and KV-cache memory limits how many fit.
- **Vidur** (MLSys 2024). Vidur is the closest work. It also simulates LLM inference to avoid GPU cost, and it fits its model to real hardware. Vidur runs the whole deployment inside one simulator, while TIDE runs the control plane and gateway as real networked processes, so leader elections, stale routes and node failures actually happen.
- **Splitwise** (ISCA 2024). The source of the Azure trace we replay.
- **Load balancing.** "The Power of Two Choices" (Mitzenmacher, 2001) shows why a little load information beats random choice. The Google SRE book (ch. 20) warns that least-loaded balancing sends extra traffic to a backend that fails fast. Our model predicts this effect in E3.

**Class projects.** RegRush checks invariants such as "no seat oversold" after each load test, and our checker does the same for slots during every run. The mail routing team kills a worker mid-delivery to show that no message is lost, which is the same method as E3.

## 5. Methodology

**System.** TIDE runs as seven processes, one per EC2 instance, or as seven containers on a laptop.

- **Three schedulers** form a Raft group. The leader stores which replica runs in which slot. A reconcile loop places pending replicas on the node with the fewest replicas. A node that sends no heartbeat for 6 s is marked lost, and its replicas go back to pending.
- **Two node agents** offer two slots each, host the simulated replicas, and send a heartbeat every 2 s.
- **One gateway** fetches the list of ready replicas from the leader every 500 ms, picks a replica for each request, and streams tokens back. It never retries.
- **One bench host** runs the replayer, the checker, the fault scripts and Prometheus.

**Raft stays off the data path.** No request or token passes through Raft. The gateway keeps using its cached replica list while a new leader is elected, so a leader failure should not break running streams. This also lets E3 measure control-plane recovery separately from request handling.

**Simulated replica.** A replica batches up to 4 requests within a KV-cache budget of 12,288 tokens. Each batch step takes 20 ms, plus 2 ms per request in the batch, plus 0.06 ms per prompt token of newly joined requests. Every request in the batch gets one token per step. A full replica answers 429 right away instead of queueing, so overload shows up as rejections rather than latency. The constants are fixed and not fitted to a GPU.

**Generation fencing.** Every placement increases the replica's generation number, and the agent rejects any command or request that carries an older one. Without this, a late message from a deposed leader or a stale gateway route could reach a replica that has already been replaced. The checker verifies that generations never go backwards.

**Experiments and tradeoffs.** Every run replays the same 400-request window in open loop. Each request is sent at its trace time divided by a rate factor, whether or not earlier requests have finished. A pilot run picks the rate factor where `random` routing rejects about 20% of requests. Each configuration runs with three gateway seeds, and we report the median and range.

| Experiment | What changes | What we measure | Tradeoff |
| --- | --- | --- | --- |
| E1 Routing, 6 runs | `random` or `least_inflight`, 2 replicas | Rejection rate, goodput, TTFT p50 and p95 | Tracking per-replica load in the gateway in exchange for fewer rejections |
| E2 Scaling, 12 runs | 2 or 4 replicas, at 2× and 8× the pilot rate | Goodput and rejection rate | Paying for more GPU slots in exchange for fewer rejections |
| E3 Recovery, 9 runs | Kill the leader, or kill an agent under each policy | Recovery time, failed requests by cause, invariant violations | Refusing placements without a quorum, and a 6 s timeout that trades detection speed against false alarms |

**AI use.** AI is used only during development (Section 2). We keep it under control with contract-first work. The shared `api` package is committed before anyone codes, and each workstream builds against mocks it writes itself until it meets the real packages at a gate. When the doc is silent, the AI tool must pick the conservative option and leave a `SPEC-GAP` comment, which we resolve at the weekly sync.

**Observability.**

| Signal | Source | Used for |
| --- | --- | --- |
| Per-request CSV | Replayer | Every figure and table |
| 17 Prometheus metrics, scraped every second | All processes | Explaining a result |
| 14 JSON log events, such as role changes and stale-generation rejects | All processes, collected in CloudWatch | Reconstructing a failure |
| Checker timeline | All three schedulers, every 100 ms | Recovery times and safety checks |

The replayer, checker and fault scripts run on the same host, so their timestamps share one clock.

## 6. Preliminary Results

No TIDE code runs yet, so every number here is a **prediction from our offline model**, not a measurement. The model replays the trace through the same batching rules, routing policies and failure timeline, without network or Raft. Each real run will be compared with it.

**Trace window.** The window holds 400 requests over 76.5 s. Prompts average 1,112 tokens, and 6% are longer than 4,000. Outputs average 274 tokens, so one replica can serve about 0.55 requests per second.

**Pilot.** The pilot sweep showed that our original rate grid was too high. With 2 replicas and `random` routing, 4% of requests are rejected at rate factor 0.0625, 17% at 0.125 and 40% at 0.25, rising to 79% at full trace speed. We use 0.125.

| Experiment | Model prediction (median of 3 seeds) | What it means |
| --- | --- | --- |
| E1 Routing | `random` rejects 15.7% of requests and `least_inflight` rejects 8.9%. TTFT p95 is about 265 ms for both. | Load-aware routing removes about 40% of rejections. TTFT stays the same because replicas reject instead of queueing. |
| E2 at 2× the pilot rate | Goodput rises from 0.86 to 1.28 requests per second, or 1.49 times. | Four replicas already serve almost all of the offered load, so goodput cannot double. |
| E2 at 8× the pilot rate | Goodput rises from 0.99 to 1.91 requests per second, or 1.94 times. | At saturation, capacity scales almost linearly. |
| E3 Agent kill | The replica runs again 7.8 to 8.9 s after the kill. Across three seeds, 26 requests arrive before the gateway drops the dead replica. `least_inflight` sends 24 of them to it, and `random` sends 13. | During a failure, `least_inflight` is worse than `random`. A dead replica fails fast, so it always looks idle. |
| E3 Leader kill | Not modelled. From the timeouts we expect a new leader within 1 to 2.5 s, at most about one request rejected with 503, and no broken streams. | Requests never pass through Raft. |

We call the requests that reach a dead replica before the gateway drops it **gap failures**. E3 reports them for both policies.

**What the model changed.** Running the model before writing code changed five things in design doc v1.1:

1. The pilot rates are lower, because the old grid started at 40% rejected.
2. E1 reports rejection rate as its main metric, because TTFT does not change between policies.
3. The gateway seed changes on every run. With one fixed seed, `random` made the same choices three times and gave 17.14% each time.
4. E2 adds the 8× rate, the only one that measures capacity.
5. E3 runs the agent kill under both policies to measure gap failures.

**Left to collect.** At M1 (Nov 23) we compare the first local replay at rate 0.125 with the model's 17%. At M2 (Dec 1) we measure leader-election time locally. From Dec 5 to Dec 10 we run all 27 experiments on AWS and collect the checker results.

**Worst-case workload.** The worst case is a node dying during a burst of long requests under `least_inflight`. Eight requests with 1,000-token outputs hold every slot on both replicas for about 26 s, so everything else is rejected. A 4,000-token prompt adds about 240 ms to its batch step and delays every request in that batch. When the node dies, almost all new traffic goes to the dead replica for 4 to 7 s while the surviving replica sits underused. For the control plane, the worst case is an agent that keeps going silent for just over 6 s. Each time it is declared lost, its replicas move and their running requests break.

**Base-case workload.** The base case is short prompts well below capacity with no failures. At rate factor 0.0625 only 4% of requests are rejected. The two policies behave the same, extra replicas change nothing, and TTFT is about 22 ms plus 0.06 ms per prompt token, around 85 ms for the median prompt. This is our correctness baseline: at M1, every request in a low-rate replay must succeed.

## 7. Impact

Teams that run several replicas of a model usually compare routing policies by latency. We expect to show that this comparison can mislead. When replicas reject instead of queueing, routing changes how many requests succeed and leaves latency unchanged. We also expect the policy that wins in normal operation to lose during a node failure unless the gateway tracks replica health.

The method is reusable as well. A team can test a serving policy on real traffic shapes with a few cheap instances, and predict each experiment before running it.

Classmates can use and test TIDE:

- `docker compose up` will start the full stack on a laptop, and one script kills the leader or a node during a replay.
- The replayer accepts any CSV with the columns `request_id`, `arrival_s`, `input_tokens` and `output_tokens`. Other teams can replay their own workload, or add a routing policy and compare it with ours.
- The offline model is a single Python file with no dependencies.

We will post the repository on Piazza after M2 and invite classmates to try to break the invariants.

## 8. Team Expectations

- **Time.** Each member spends 8 to 10 hours per week **\[team to confirm\]**, and more in the week of a gate they own.
- **Absences.** If you expect to miss a handoff, say so in the team chat at least two days ahead, or as soon as you know in an emergency. Interviews and exams known in advance go on the shared calendar at M0.
- **Handoff.** Every package has a spec section, a list of named tests and its own mocks, so another member can take it over with the same AI prompt. Before an absence, push your branch and write three lines on what is done, what is mocked and what is still open.
- **Buffer.** Nov 26 to 29 has no scheduled work and can absorb one late handoff. If a gate still slips, we drop work in this order: stretch items, the 8× rate in E2, then the `random` agent-kill runs in E3.
- **Accountability.** Each gate is a checklist with an owner for every item. An item counts as done only when its demo runs from `main`. Owners review every PR to their packages, and git history shows who wrote what.

## 9. Team Communication

- **Platform.** A **Teams group** for day-to-day messages. GitHub issues and pull requests for anything that changes code or the design doc, so that decisions are recorded.
- **Response time.** Within **24 hours**, and within 4 hours on the day of a gate.
- **Sync.** A 30-minute **video call** every Week: each owner demos their gate item, we resolve open `SPEC-GAP` questions in the doc, and we review the next gate. Gate demos between calls are posted as a short screen recording or a CI link.

## 10. Team Responsibilities & Conflict Resolution

**How tasks are divided.** Tasks are divided by package, following the workstreams in Section 2. Each owner decides how to build their own packages. To change someone else's package, open an issue for its owner. A change to a shared interface needs a pull request that updates the design doc and the code together, approved by every owner it affects.

**How will the team address issues related to teamwork?** We raise issues at the weekly sync, or the same day in the chat if they block someone. For technical disagreements, the package owner decides inside the package, and the affected owners decide on shared interfaces. If they cannot agree within 24 hours, all four members vote, and a tie keeps the design doc as written.

**What steps will you take if a member is contributing too little?** We treat a missed handoff or gate item without notice as contributing too little.

1. Within 24 hours, another member checks in privately and asks what is blocking them.
2. At the next sync, we re-plan the item by splitting it, pairing on it, or moving part of it to someone else. The new dates go in the gate checklist.
3. If a second handoff is missed without notice, we reassign the package and record the change in the repository.

**At what point will you escalate issues to the instructor?** We contact the instructor if a member does not respond for five days, or misses two gates in a row after step 2. We also escalate a disagreement about credit that stays open for a week. We write together and attach the gate checklist and git history. Anything involving academic integrity goes to the instructor immediately.
