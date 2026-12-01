# Draft: reading-folder post, DSFFP Chapter 4 ("Replication")

*Draft: edit into your own words before posting to the reading folder (due Wed Nov 25, 11:59 PM PT).*

---

**DSFFP Ch. 4: replication is a choice of how many messages you will wait for**

What stuck with me most is how Takada reduces replication to **how many nodes must answer before the client hears back**, and what you get in return for that wait:

- **Synchronous** replication is an N-of-N write: "before a response is returned, it has to be seen and acknowledged by every server in the system". Latency is set by the slowest server, and one dead node blocks writes. In exchange you get strong durability.
- **Asynchronous** replication is 1-of-N: "a response is returned immediately and update propagation occurs sometime later". It is fast and highly available, but durability is only probabilistic, and replicas can diverge.

He then counts the cost in messages: async primary/backup about 1n, sync primary/backup 2n, 2PC and Multi-Paxos 4n, 3PC and Paxos with repeated leader election 6n. He asks: "what are we buying with the added message exchanges?" I liked that framing. It turns "which protocol?" into a cost/benefit question rather than a matter of taste.

Three things I found interesting:

1. **The primary/backup failure case.** The primary sends a write to the backup, the backup persists it and acks, and then the primary crashes before replying. "The client now assumes that the commit failed, but the backup committed it." No timeout fixes this: the client cannot tell "not done" from "done but the ack was lost". I hit exactly this in HW10. When my leader cannot collect W acks it returns an error, but the replicas that did ack keep the value, so a later read can return a write the client was told failed.

2. **2PC is "CA".** I had always thought of 2PC as the safe option. Takada's point is that it is safe only if no one disappears: "a single node failure (participant or coordinator) blocks progress". With no way to safely promote a new coordinator, it simply waits. It is not partition tolerant, and it is sensitive to tail latency because it is N-of-N.

3. **Majorities trade liveness for safety, never the other way round.** With `(N/2 + 1)-of-N`, any two majorities overlap. So "a temporary disagreement can at most block the protocol from proceeding (giving up liveness) but it cannot violate the single-copy consistency criterion (safety property)". Epochs or terms act as a logical clock, so a deposed leader's late messages are simply ignored. This is the same overlap argument as **R + W > N** for quorums. Paxos/Raft use it for agreement on the order of writes; Dynamo-style quorums use it only for the guarantee that a read set meets every write set.

A question for the class: the chapter's summary rates Paxos "less sensitive to tail latency" than 2PC, because it waits for a majority, not for everyone. In my HW10 tests, W=3 of 5 cut write latency roughly in half compared with W=5. Has anyone measured how much of the p99 that removes when one replica is slow, rather than all replicas being equally slow?
