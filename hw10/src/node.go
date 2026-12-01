package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

// Role of a node in the cluster.
type Role string

const (
	RoleLeader     Role = "leader"     // leader-follower: takes every write
	RoleFollower   Role = "follower"   // leader-follower: rejects writes, serves reads
	RoleLeaderless Role = "leaderless" // any node coordinates writes and reads
)

// Config is the replication setting. N is fixed by the peer list; R and W can
// be changed at run time with PUT /config.
type Config struct {
	N int `json:"n"`
	R int `json:"r"`
	W int `json:"w"`
}

func (c Config) validate() error {
	if c.R < 1 || c.R > c.N || c.W < 1 || c.W > c.N {
		return fmt.Errorf("need 1 <= r,w <= n=%d, got r=%d w=%d", c.N, c.R, c.W)
	}
	return nil
}

// Delays simulates storage and network time so the inconsistency window is
// wide enough to observe. Values are the ones the assignment specifies.
type Delays struct {
	AfterSend    time.Duration // coordinator sleeps after each replication message (200ms)
	ReplicaApply time.Duration // a replica sleeps on receiving an update, before replying (100ms)
	ReplicaRead  time.Duration // a follower sleeps on an internal read, before replying (50ms)
}

var DefaultDelays = Delays{AfterSend: 200 * time.Millisecond, ReplicaApply: 100 * time.Millisecond, ReplicaRead: 50 * time.Millisecond}

// Node is one member of the cluster. The same type runs all three roles; only
// the role decides who may coordinate a write and which peers are replicas.
type Node struct {
	ID     int
	Role   Role
	Peers  []string // base URLs of all N nodes, indexed by node id (Peers[ID] is this node)
	Leader int      // leader id (leader-follower only)

	store  *Store
	cfg    atomic.Pointer[Config]
	delays Delays
	client *http.Client
	log    *slog.Logger

	// counters for GET /stats
	writes, reads, replFail, diverged, staleRepl atomic.Int64
	// diagnostics: simulated sleeps that overran by >100ms, and replica
	// round trips (seen from the coordinator) that took >250ms
	sleepOverrun, slowFetch atomic.Int64
	fenced                  atomic.Int64 // replication messages refused as from an old epoch
}

// sleep is time.Sleep that counts large overruns, to tell a slow host (timer
// or scheduler delay) apart from slow code.
func (n *Node) sleep(d time.Duration) {
	start := time.Now()
	time.Sleep(d)
	if time.Since(start)-d > 100*time.Millisecond {
		n.sleepOverrun.Add(1)
	}
}

func NewNode(id int, role Role, peers []string, leader int, cfg Config, d Delays, log *slog.Logger) (*Node, error) {
	if id < 0 || id >= len(peers) {
		return nil, fmt.Errorf("node id %d out of range for %d peers", id, len(peers))
	}
	cfg.N = len(peers)
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	n := &Node{
		ID: id, Role: role, Peers: peers, Leader: leader,
		store: NewStore(), delays: d, log: log,
		client: &http.Client{
			Timeout:   3 * time.Second,
			Transport: &http.Transport{MaxIdleConns: 1024, MaxIdleConnsPerHost: 256, IdleConnTimeout: 90 * time.Second},
		},
	}
	n.cfg.Store(&cfg)
	return n, nil
}

func (n *Node) Config() Config { return *n.cfg.Load() }

// replicaTargets are the nodes a write coordinated here must reach, in the
// fixed order the coordinator contacts them. Leader: the followers.
// Leaderless: every other node.
func (n *Node) replicaTargets() []int {
	out := make([]int, 0, len(n.Peers)-1)
	for i := range n.Peers {
		if i != n.ID {
			out = append(out, i)
		}
	}
	return out
}

// ---------------------------------------------------------------- write path

// ErrNotLeader is returned when a follower is asked to coordinate a write.
var ErrNotLeader = errors.New("not the leader")

// ErrQuorum means fewer than W (or R) nodes answered.
type ErrQuorum struct {
	Op        string
	Got, Need int
}

func (e ErrQuorum) Error() string {
	return fmt.Sprintf("%s quorum not reached: %d of %d nodes answered", e.Op, e.Got, e.Need)
}

// Write coordinates one set. It stores the value locally with the next version
// (this counts as the first of the W acks), then replicates to the other nodes
// one at a time, sleeping AfterSend after each message. It returns as soon as
// W nodes hold the value. Replication to the rest carries on in the background,
// so every node gets every write eventually.
//
// If the cluster cannot reach W acks, Write returns ErrQuorum. The value is not
// rolled back: the coordinator and any replica that acked keep it, and a later
// read may return it. This is the "client thinks it failed but it committed"
// case of primary/backup replication.
func (n *Node) Write(key, value string) (Entry, int, error) {
	if n.Role == RoleFollower {
		return Entry{}, 0, ErrNotLeader
	}
	n.writes.Add(1)
	w := n.Config().W
	e, epoch := n.store.NextWrite(key, value, n.ID)

	acked := make(chan int, 1) // receives the ack count once W is reached, or the final count
	if w == 1 {
		acked <- 1
	}
	go n.replicateAll(key, e, epoch, w, acked)
	acks := <-acked
	if acks < w {
		return e, acks, ErrQuorum{Op: "write", Got: acks, Need: w}
	}
	return e, acks, nil
}

// replicateAll sends e to every replica target in order. It reports on acked
// exactly once: when the W-th ack arrives, or after the last target if W was
// never reached. It always runs to the end, independent of the client request.
func (n *Node) replicateAll(key string, e Entry, epoch uint64, w int, acked chan<- int) {
	acks, reported := 1, w == 1
	for _, t := range n.replicaTargets() {
		err := n.sendReplicate(t, key, e, epoch)
		n.sleep(n.delays.AfterSend) // the specified 200ms after each message to a replica
		if err != nil {
			n.replFail.Add(1)
			n.log.Warn("replicate failed", "to", t, "key", key, "err", err)
			continue
		}
		acks++
		if !reported && acks >= w {
			acked <- acks
			reported = true
		}
	}
	if !reported {
		acked <- acks
	}
}

type replicateReq struct {
	Key   string `json:"key"`
	Entry Entry  `json:"entry"`
	Epoch uint64 `json:"epoch"`
}

func (n *Node) sendReplicate(target int, key string, e Entry, epoch uint64) error {
	body, _ := json.Marshal(replicateReq{Key: key, Entry: e, Epoch: epoch})
	resp, err := n.client.Post(n.Peers[target]+"/internal/replicate", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("replicate to node %d: status %d", target, resp.StatusCode)
	}
	return nil
}

// ErrStaleEpoch refuses a replication message for a write made before the last reset.
var ErrStaleEpoch = errors.New("write is from an epoch before the last reset")

// ApplyReplica is the receiving side of replication: sleep ReplicaApply, then
// keep the entry only if it is newer than the local one and from the current
// epoch. The epoch is checked after the sleep, so a reset during the sleep
// still fences the message.
func (n *Node) ApplyReplica(key string, e Entry, epoch uint64) (bool, error) {
	n.sleep(n.delays.ReplicaApply)
	applied, stale := n.store.Apply(key, e, epoch)
	switch {
	case stale:
		n.fenced.Add(1)
		return false, ErrStaleEpoch
	case !applied:
		n.staleRepl.Add(1) // an older version arrived after a newer one: correctly ignored
	}
	return applied, nil
}

// ----------------------------------------------------------------- read path

// ReadResult is the answer of a coordinated read.
type ReadResult struct {
	Entry    Entry
	Found    bool
	Replicas int  // how many nodes were read (R)
	Diverged bool // the R nodes did not all hold the same version
}

// Read coordinates one get with the current R. The node always reads its own
// copy (no sleep: this is a client read, not a replica read), then reads R-1
// other nodes in parallel and returns the entry with the highest version.
//
// The other nodes are picked at random among all peers (for a follower that
// includes the leader). If one does not answer, a spare is tried, so a read
// succeeds as long as R nodes are up.
//
// With R+W > N every read set overlaps every acknowledged write set in at least
// one node, so the highest version among the R answers is the latest
// acknowledged write. That is why a read from a follower is consistent in all
// three configurations: W=5/R=1 (every node has it), W=1/R=5 (the leader is in
// every read set) and W=3/R=3 (3+3 > 5).
func (n *Node) Read(ctx context.Context, key string) (ReadResult, error) {
	n.reads.Add(1)
	r := n.Config().R
	local, found := n.store.Get(key)
	res := ReadResult{Entry: local, Found: found, Replicas: 1}
	if r == 1 {
		return res, nil
	}

	others := n.replicaTargets()
	rand.Shuffle(len(others), func(i, j int) { others[i], others[j] = others[j], others[i] })

	type answer struct {
		e     Entry
		found bool
		err   error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	answers := make(chan answer, len(others))
	ask := func(t int) {
		go func() {
			t0 := time.Now()
			e, ok, err := n.fetchReplica(ctx, t, key)
			if time.Since(t0) > 250*time.Millisecond {
				n.slowFetch.Add(1)
			}
			answers <- answer{e, ok, err}
		}()
	}
	next, inflight := 0, 0
	for ; next < r-1 && next < len(others); next++ {
		ask(others[next])
		inflight++
	}
	for got := 1; got < r; {
		if inflight == 0 {
			return res, ErrQuorum{Op: "read", Got: got, Need: r}
		}
		a := <-answers
		inflight--
		if a.err != nil {
			n.log.Warn("replica read failed", "key", key, "err", a.err)
			if next < len(others) { // try a spare
				ask(others[next])
				next++
				inflight++
			}
			continue
		}
		got++
		res.Replicas = got
		if a.found != res.Found || a.e.Version != res.Entry.Version {
			res.Diverged = true
		}
		if a.found && (!res.Found || res.Entry.Version.Less(a.e.Version)) {
			res.Entry, res.Found = a.e, true
		}
	}
	if res.Diverged {
		n.diverged.Add(1)
	}
	return res, nil
}

type replicaReadResp struct {
	Found bool  `json:"found"`
	Entry Entry `json:"entry"`
}

func (n *Node) fetchReplica(ctx context.Context, target int, key string) (Entry, bool, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, n.Peers[target]+"/internal/read?key="+url.QueryEscape(key), nil)
	resp, err := n.client.Do(req)
	if err != nil {
		return Entry{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Entry{}, false, fmt.Errorf("read from node %d: status %d", target, resp.StatusCode)
	}
	var rr replicaReadResp
	if err := json.NewDecoder(resp.Body).Decode(&rr); err != nil {
		return Entry{}, false, err
	}
	return rr.Entry, rr.Found, nil
}

// ReplicaRead serves another node's read. Followers (and leaderless nodes)
// sleep ReplicaRead first; the leader does not sleep on reads.
func (n *Node) ReplicaRead(key string) (Entry, bool) {
	if n.Role != RoleLeader {
		n.sleep(n.delays.ReplicaRead)
	}
	return n.store.Get(key)
}

// LocalRead is the test-only peek at this node's copy: no coordination, no sleep.
func (n *Node) LocalRead(key string) (Entry, bool) { return n.store.Get(key) }

// ------------------------------------------------------------ cluster admin

// SetConfig changes R and W on this node and, unless local, on every peer, so
// the whole cluster switches together. N cannot change (no membership changes).
func (n *Node) SetConfig(c Config, local bool) error {
	if c.N == 0 {
		c.N = len(n.Peers)
	}
	if c.N != len(n.Peers) {
		return fmt.Errorf("n is fixed at %d (the peer list)", len(n.Peers))
	}
	if err := c.validate(); err != nil {
		return err
	}
	n.cfg.Store(&c)
	if local {
		return nil
	}
	return n.broadcast(http.MethodPut, "/config?local=1", c)
}

// Reset clears the store and the counters here and, unless local, on every
// peer, and starts a new epoch. The node that receives the client's reset picks
// the new epoch (its own + 1) and tells every peer to move to it, so writes
// still being replicated from before the reset are refused everywhere.
func (n *Node) Reset(local bool, epoch uint64) error {
	if !local {
		epoch = n.store.Epoch() + 1
	}
	n.store.Reset(epoch)
	for _, c := range []*atomic.Int64{&n.writes, &n.reads, &n.replFail, &n.diverged, &n.staleRepl, &n.sleepOverrun, &n.slowFetch, &n.fenced} {
		c.Store(0)
	}
	if local {
		return nil
	}
	return n.broadcast(http.MethodPost, fmt.Sprintf("/admin/reset?local=1&epoch=%d", epoch), nil)
}

func (n *Node) broadcast(method, path string, v any) error {
	var wg sync.WaitGroup
	errs := make([]error, len(n.Peers))
	for _, t := range n.replicaTargets() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var body []byte
			if v != nil {
				body, _ = json.Marshal(v)
			}
			req, _ := http.NewRequest(method, n.Peers[t]+path, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := n.client.Do(req)
			if err != nil {
				errs[t] = err
				return
			}
			resp.Body.Close()
			if resp.StatusCode >= 300 {
				errs[t] = fmt.Errorf("node %d: %s %s: status %d", t, method, path, resp.StatusCode)
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}
