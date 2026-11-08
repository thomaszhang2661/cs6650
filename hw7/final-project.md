Final Project Proposal: TIDE, a Raft-coordinated LLM inference control plane
Updated 5 days ago by Siyue Chen
Team: Siyue Chen, Jingyu Zhang, Tian Lu, Jian Zhang

Problem and stakeholders Teams that serve LLMs run many model replicas on scarce GPU slots. Service quality depends on two systems: the gateway that routes each request, and the control plane that decides where replicas run and recovers them after failures. For inference platform teams (and the application teams calling their API), we answer three questions:

Under real bursty traffic, does load-aware routing lower p95 time-to-first-token and rejections compared with random routing?
Does doubling replicas (2 to 4) double goodput?
After the control-plane leader or a node dies, how long until routing and replicas recover, how many requests fail, and do the safety rules still hold (no double-booked slot, no traffic to a superseded replica)? GPUs are replaced by a fixed cost-model simulator, so the whole study runs on seven t3.small instances, about $0.15 per hour.
Evaluation and observability We replay the Azure LLM Inference 2023 conversation trace open-loop. Every configuration runs 3 times; we report the median and the range.

E1: random vs least-inflight routing (TTFT p95, 429 rate, ITL)
E2: 2 vs 4 replicas (goodput)
E3: kill the Raft leader or a node agent (recovery time, failed requests, invariant checks)
Observability:

A per-request CSV from the load generator
Prometheus metrics from every process (leader, term, ready replicas, in-flight requests, KV usage)
JSON logs in CloudWatch
A checker that polls all schedulers every 100 ms and verifies state-machine invariants
Why it is a distributed system Seven processes on seven EC2 instances: three schedulers forming a Raft cluster (hashicorp/raft) that replicates placement state, one gateway, two node agents and a load generator. It covers leader election and failover, heartbeat failure detection with re-placement, generation numbers as fencing tokens against stale commands and routes, bounded-staleness catalog reads, and explicit partial-failure handling.

Course concepts Consensus and leader election, replicated state machines, consistency and CAP (linearizable leader reads; no placement without quorum), failure detection, fencing, load balancing, backpressure (bounded admission returns 429 instead of queueing), horizontal scaling, observability, and cloud deployment and cost.

Roles

Siyue: scheduler placement and reconciliation, node agent, shared API contract
Jingyu: Raft state machine and storage, invariant checker, fault injection (E3)
Tian: trace replay, AWS deployment (Terraform), metrics and logging, E1/E2 analysis
Jian: gateway routing and streaming, simulated replica engine (batching, KV budget)
