# Final Mastery — Album Store: Short Report

**Jian Zhang · CS6650 Fall 2026** · ChaosArena nickname `jz-album` · **Best score 190 / 190** (correctness 110/110, load 80/80)
Code and setup: [README.md](README.md) · Raw ChaosArena reports: [`runs/`](runs/)

| Run | Change                                                              | Score   | S12 p95 (POST→completed) |
| --- | ------------------------------------------------------------------- | ------- | ------------------------ |
| 1   | first deploy: 2 × m5.large, photos table keyed (album_id, photo_id) | 182     | 3814 ms (8/15)           |
| 2   | added per-phase timing logs                                         | 183     | 3582 ms (8/15)           |
| 3   | 4 × m5.large, 128 workers per instance                              | 182     | 4464 ms (7/15)           |
| 4   | photos table re-keyed by `photo_id`                                 | **190** | **1958 ms (15/15)**      |

---

**1. Submissions before passing all critical scenarios; most common failure?**
One. The first submission passed all ten correctness scenarios, because I had already run the contract locally with unit tests and my own simulator (Q14). After that, the only failure was performance: S12 lost 7–8 points in runs 1–3. Deployment also failed twice because of Learner Lab's policy: before run 1 it denied a gp3 root volume with custom IOPS/throughput, and before run 3 it denied the c5.xlarge instance type.

**2. Where are photo files stored, and why?**
In S3, under `photos/<album_id>/<photo_id>`. The `photos/` prefix is public-read, and the photo URL is the plain S3 URL. S3 is shared by every instance and is durable, and S3 serves the file itself instead of my servers. Deletes are strongly consistent, so the URL stops returning 200 as soon as DELETE finishes. I rejected the alternatives:

- **Local disk:** not shared between instances behind the load balancer, and lost when an instance is replaced.
- **The database:** DynamoDB items max out at 400 KB, but uploads go up to 200 MB.
- **Presigned URLs:** they would expire with the lab's temporary credentials.

**3. Deployment setup.**

![Album Store architecture and upload path](figures/architecture.png)

- **Compute:** four m5.large EC2 instances in two availability zones (us-west-2a/b), behind one Application Load Balancer. Each instance runs the Go binary under systemd.
- **Data:** three on-demand DynamoDB tables and one S3 bucket.
- **Access:** instances reach DynamoDB and S3 over HTTPS with the lab IAM role. Their security group only accepts port 8080 from the ALB's security group; only the ALB is public.
- **Provisioning:** everything except the bucket is Terraform. Instances download the cross-compiled binary from S3 at boot, and redeploys are a rolling restart over SSH.

**4. Reverse proxy / load balancer?**
Yes, an ALB, which is an L7 reverse proxy:

- It gives ChaosArena one stable URL and spreads requests round-robin across the four stateless instances.
- It checks `/health` every 5 s and stops routing to an instance that fails.
- This let me do rolling restarts with no failed requests.
- I raised its idle timeout to 300 s so 200 MB uploads are not cut off.

**5. How does the worker learn about a new photo?**
Through an in-process queue, a buffered Go channel with 128 worker goroutines per instance. Idle workers block on the channel and wake as soon as the handler sends a job, so there is no polling delay. I chose this over SQS because the upload is already spooled on that instance's local disk, so the job has to run on the same machine anyway. SQS would have added a network round trip to a latency-scored path. Durability comes from the spool file plus the `processing` record in DynamoDB (Q7).

**6. Why assign `seq` in the POST handler, and how is it correct under concurrency?**
`seq` is part of the 202 response, and it must reflect upload order. If the worker assigned it, the number would not exist yet when the 202 is sent, and it would follow processing order instead: a small photo would finish before an earlier large one.

Under concurrency, each album has a counter item. The handler calls `UpdateItem ADD next_seq 1` with `ReturnValues=UPDATED_NEW`. DynamoDB performs that read-modify-write atomically on one item, so concurrent uploads from any of the four instances get distinct, gap-free numbers. There are no lost updates, unlike a read-then-write. The number is assigned only after the body is validated, so a rejected upload never leaves a gap. This was tested with 50 concurrent uploads into each of two albums, and ChaosArena's S10 passed.

**7. What if the worker crashes halfway?**
The record stays `processing` and the spool file stays on disk. systemd restarts the process within 1 s, and `Recover()` re-queues every spool file whose record is still `processing`. Redoing the work is safe for two reasons:

- The S3 PUT overwrites the same key.
- The completion write is conditional.

Transient S3 errors are retried 3 times with backoff before the photo is marked `failed`. The gap: if the whole instance is lost, its spool disk goes with it, and those photos stay `processing` forever (Q15).

**8. Database schema.**

- `albums`: PK `album_id`, with title, description and owner.
- `counters`: PK `album_id`, with `next_seq`. It is a separate table so that re-PUTting an album, which replaces the item, can never reset the counter. It also means an upload to an unknown album never creates a fake album in GET /albums.
- `photos`: PK `photo_id`, with `album_id`, seq, status and url. Originally the key was (`album_id`, `photo_id`); I changed it in run 4 (Q10).

**9. Indexes?**
No secondary indexes. Every request reads by primary key: GetItem by `album_id` or by `photo_id`. Listing albums is a full Scan because the contract requires every album; it pages through all results across 16 parallel segments. The design decision that mattered was choosing the primary key itself, not adding an index: I moved the photos partition key from `album_id` to `photo_id`. A GSI on `album_id` would only matter for a "list photos in an album" endpoint, which the contract does not have.

**10. Hardest load scenario and bottleneck?**
S12, concurrent uploads. ChaosArena sent about 2,000 uploads in roughly 3 s, almost all into one album. Because `album_id` was the photos table's partition key, they all landed on one partition. Each upload makes two writes (create the record, mark it completed), which exceeds a partition's write limit of about 1,000 WCU/s. CloudWatch showed 262, 279 and 268 write-throttle events in runs 1–3. The SDK's retry backoff turned those into 600–800 ms stalls on accept and on completion. My first guess was CPU, but doubling the instances in run 3 made S12 no better (4464 ms); per-second CPU peaked at about 80%.

**11. Most impactful change.**
Re-keying the photos table by `photo_id`, a random UUID, so writes and status polls spread over every partition. Afterwards there were zero throttle events. S12 p95 went from 4464 ms to 1958 ms, from 7 to 15 points, and the total from 182 to 190.

**12. Concurrent writes.**
The instances are stateless and the application takes no locks. Every race is settled by a single-item atomic or conditional write in DynamoDB:

- **Album PUT:** an idempotent `PutItem` on the album's key. `ReturnValues=ALL_OLD` tells me in the same round trip whether to answer 201 or 200.
- **`seq`:** the atomic `ADD` (Q6).
- **Upload vs delete:** the worker marks a photo completed only if `album_id = :a AND status = processing`. If a DELETE got there first, the condition fails and the worker deletes the S3 object it just wrote, so no orphan file is left.
- **Delete:** conditional on `album_id = :a`, so a missing photo or the wrong album returns 404 and never 5xx.
- **Throttling:** handled by the SDK's retries, plus my own 3-try retry.

**13. A bug and how I diagnosed it.**
The bug was the S12 latency. ChaosArena reports only p95 for load scenarios, with no event log, so I added my own per-phase timing logs:

- accept phases: body, seq, record write;
- completion phases: queue wait, S3 upload, completion write.

I joined the accept and completion log lines by `photo_id` and bucketed them by 250 ms. That showed the server-side median was only about 45 ms, but periodic 600–800 ms spikes hit the DynamoDB calls. DynamoDB's own `SuccessfulRequestLatency` maximum was about 30 ms, so the time was being spent in client-side retries. `WriteThrottleEvents` on the photos table confirmed throttling, and the slow-request log showed all slow POSTs went to the same album id: a hot partition.

**14. Local testing.**
The store and file backends sit behind interfaces, so the service runs locally with an in-memory store and the local disk. `go test -race` covers:

- CRUD and idempotent PUT;
- upload → completed → fetch the URL → delete → 404;
- 400 responses;
- 50 concurrent uploads per album getting seq 1..50;
- delete while processing (with a slowed file backend);
- delete through the wrong album.

I also wrote `arenasim`, a Go client that runs S1–S10-style checks and S11–S15-style concurrent load with p50/p95/p99. I ran it against localhost and then against the ALB before submitting.

**15. With another week.**
Make the photo pipeline survive the loss of a whole instance. Uploads would be streamed into S3 under a `raw/` prefix first, an SQS message would notify the workers, and a sweeper would mark rows that stay `processing` too long as `failed`. Right now the job lives on one instance's disk (Q7). Second priority: GET /albums. ChaosArena keeps adding albums (196k albums, 27 MB, about 0.8 s server-side and growing linearly), so I would add a cached snapshot plus a recent-writes merge, or compressed streaming output.

**16. How did I add value over and above what Claude could do?**

Claude helped me write code and prose faster, but it only knew what I told it. My contribution was deciding what to build, checking it against the real system, and owning the result:

Design and trade-offs: I chose the architecture (S3 for files, DynamoDB with atomic and conditional writes, an in-process queue, seq assigned at accept). I weighed the contract, Learner Lab's limits, and latency scoring, and I rejected options that didn't fit, such as SQS on the hot path or presigned URLs that would expire with the lab credentials.
Evidence over guessing: When S12 lagged, I tested my first hypothesis (CPU) by doubling the instances. When that failed, I added my own timing logs and read CloudWatch to find the hot partition. Claude could not see my deployment, so the diagnosis depended on data I collected.
Verification: I did not trust generated code because it looked right. I wrote the race tests and arenasim, ran them locally and against the ALB, and checked edge cases like delete-during-processing before every submission.
Running the real system: I deployed in Learner Lab, worked around the denied instance types and volume settings, did rolling restarts, and interpreted ChaosArena's reports.

In short, Claude sped up the typing. Knowing what was actually true about my system, and being responsible for it, was my part.
