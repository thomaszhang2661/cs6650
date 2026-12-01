# TurboQuant through the lens of scalability

**Jian Zhang · CS6650 HW10 Part I (second reading)**

**Reading.** Zandieh, Daliri, Hadian and Mirrokni, *TurboQuant: Online Vector Quantization with Near-optimal Distortion Rate* (arXiv 2504.19874, Apr 2025; ICLR 2026). I also used the Google Research blog post of 24 Mar 2026. Where the two disagree I give the paper's numbers and say what the blog claims.

**What it does, in one paragraph.** TurboQuant compresses high-dimensional vectors to 2–4 bits per coordinate. It targets two uses: the KV cache of an LLM, and the index of a vector database. It works in three steps:
1. Multiply each vector by a random rotation. After the rotation every coordinate follows the same known distribution, a Beta that approaches N(0, 1/d) in high dimension, and the coordinates are nearly independent.
2. Quantize each coordinate on its own, with a scalar Lloyd–Max quantizer precomputed for that distribution. This gives the MSE version.
3. For inner products, run that MSE quantizer at b−1 bits, then spend the last bit on a 1-bit Quantized Johnson–Lindenstrauss (QJL) sketch of the residual. This makes inner-product estimates unbiased.

The paper proves the distortion is within a constant factor of about 2.7 of the information-theoretic lower bound (1/4^b). It reports "absolute quality neutrality with 3.5 bits per channel and marginal quality degradation with 2.5 bits per channel".

---

## 1. Find the real bottleneck first. Here it is data movement, not arithmetic.

The first lesson of this course: before scaling anything, find what saturates. In HW8 that was the database round trip, not the Go handler. In HW10 it is the replication messages, not the hash table.

The paper starts the same way. LLM latency is "primarily attributed to communication bottlenecks between HBM and SRAM on accelerators, or across distributed clusters". In autoregressive decoding, each new token reads the whole KV cache of its sequence once and does little arithmetic per byte. So the GPU waits on memory, much as a service waits on its database.

**Back of the envelope.** I assume these model dimensions (they are not from the paper): Llama-3.1-8B, the model the paper evaluates, has 32 layers, 8 KV heads and head dimension 128.
- KV cache per token: 2 (K and V) × 32 × 8 × 128 values × 2 bytes ≈ 128 KiB in 16-bit.
- A 128k-token context: about 16 GiB per sequence.
- At 3.5 bits per value: about 3.5 GiB.

On an 80 GB GPU with about 16 GB of weights, that is the difference between 4 concurrent long-context sequences and about 18. **Compression increases capacity, capacity allows a bigger batch, and the bigger batch is the throughput.** This is the same chain as "more connections in the pool → more requests in flight → more throughput" in HW8, once Little's law (L = λW) is applied to sequences instead of requests.

## 2. No coordination: the algorithm is stateless and data-oblivious.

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

## 3. Randomization removes hot spots: a random rotation works like hashing a skewed workload.

Real KV caches have **outlier channels**: a few coordinates with much larger magnitude than the rest. A quantizer must then choose its range for the outliers, which wastes resolution on the many normal channels, or clip them. This is the hot-key problem from this course. My HW10 load generator draws keys from a Zipf distribution, and the hottest key gets about 26% of all traffic. In a partitioned store that one shard becomes the bottleneck, and the usual fix is to hash keys so load spreads evenly.

TurboQuant's random rotation does the same thing to the energy of a vector. After the rotation no coordinate is special, and every coordinate has the same known distribution. **One fixed quantizer is then near-optimal for every coordinate**, just as uniform hashing lets one shard size fit every shard.

The paper still handles the leftover skew explicitly, like a "hot tier". For the 2.5-bit setting, 32 outlier channels get 3 bits and the other 96 get 2 bits: (32×3 + 96×2)/128 = 2.5 effective bits. This is skew-aware capacity allocation, the analogue of giving a hot partition more replicas.

## 4. Metadata overhead is a scalability tax, and per-item overhead adds up.

The blog notes that conventional block quantizers store a scale and zero point per small block in full precision. That "can add 1 or 2 extra bits per number", which is a 30–60% tax at a 3-bit target. The paper's MSE quantizer needs no per-block constants: for non-unit vectors it stores one L2 norm per vector. (The blog attributes the "no normalization" property to the polar-coordinate stage, PolarQuant. The paper itself presents the rotation plus Lloyd–Max design and lists PolarQuant as a baseline.)

This is a lesson I kept relearning in the homeworks: per-request headers, per-message acks and per-row index entries look negligible alone and dominate at scale. Replication in HW10 shows it plainly. Every write costs 2(N−1) extra messages, so going from N=3 to N=5 doubles the replication traffic, before any extra waiting for acks.

## 5. Know the lower bound, so you know how much headroom is left.

The course keeps returning to impossibility results and limits: CAP, FLP, Amdahl's law, the speed of light between regions. Their practical value is telling you when to stop optimizing one thing. TurboQuant proves:
- a lower bound: no quantizer can beat D_mse ≥ 1/4^b;
- an upper bound: its own D_mse is at most (√3·π/2)/4^b, about 2.7× the lower bound, and closer at low bit widths (about 1.45× at b=1).

So the remaining gain from better quantization at a fixed bit budget is bounded and small. Further gains must come from elsewhere, such as fewer bits on fewer tokens (eviction or sparsity) or better scheduling. The decision is the same as in HW10: R+W>N is necessary for strong reads, and once you have it, more replicas buy durability and availability, not more consistency.

## 6. A correctness guarantee for the aggregate, not for each piece.

The MSE-optimal quantizer is **biased** for inner products, "particularly exhibiting significant bias at lower bit-widths". Attention scores and nearest-neighbor search both depend on inner products. TurboQuant's fix does not spend more bits on the first stage. It adds a cheap 1-bit QJL correction on the residual, whose estimate is unbiased with bounded variance (Var ≤ (π/2d)·‖y‖² per the paper's lemma).

This is the shape of a quorum read in my HW10 store:
- **Individual parts can be wrong.** A single quantized coordinate can be off, and a single replica can be stale.
- **The protocol makes the combined result right.** The estimate is unbiased because of the QJL stage. The read returns the latest acknowledged write because R+W>N forces overlap.

In both cases you reason about the guarantee of the whole protocol, not of any one component.

## 7. A tunable knob between cost and quality, like N/R/W.

Bits per channel is a dial:
- 3.5 bits: LongBench average 50.06, identical to the 16-bit cache, on Llama-3.1-8B-Instruct.
- 2.5 bits: 49.44, which is "marginal degradation".

Needle-in-a-haystack retrieval from 4k to 104k tokens scores 0.997, the same as full precision, at a memory ratio of 0.25 (KIVI scores 0.981 and SnapKV 0.858). This is the same engineering situation as choosing W and R in this assignment. No setting is "correct". You pick the point on the latency/consistency curve, or here the memory/accuracy curve, that the application can tolerate, and you measure it under your workload.

## 8. Smaller state makes the whole distributed system cheaper.

Most benefits beyond one GPU come from moving less state:
- **Disaggregated serving.** Systems that prefill on one pool of GPUs and decode on another ship the KV cache across the network for every request. A 4–5× smaller cache is a 4–5× smaller transfer. This is directly relevant to the gateway and replica simulation I am building for the final project (TIDE), where moving KV state between replicas is a cost the router has to weigh.
- **Prefix and KV caching across requests.** More cached prefixes fit per node, so the hit rate goes up. A larger cache in the same memory is the oldest scalability trick in this course.
- **Vector databases.** A smaller index fits in RAM on fewer shards. Fewer shards mean less scatter-gather fan-out per query, and less fan-out means a lower tail: the more shards a query waits on, the more likely one of them is slow.

## 9. Read the benchmark critically, as the course trained us to.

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
