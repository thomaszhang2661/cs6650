package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// The tests run against a real 5-node cluster with the real 200/100/50ms
// delays. By default the cluster is started in-process on loopback ports.
// To run the same tests against a deployed cluster, set
//
//	KV_LF_NODES=http://leader:8080,http://f1:8080,...   (leader first)
//	KV_LL_NODES=http://n0:8081,http://n1:8081,...
//
// and run `go test -run Cluster -v ./...`.

type cluster struct {
	urls []string
}

func startCluster(t *testing.T, mode string, envVar string) *cluster {
	t.Helper()
	if v := os.Getenv(envVar); v != "" {
		c := &cluster{urls: strings.Split(v, ",")}
		resetCluster(t, c)
		return c
	}
	const n = 5
	lns := make([]net.Listener, n)
	urls := make([]string, n)
	for i := range lns {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		lns[i], urls[i] = ln, "http://"+ln.Addr().String()
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for i := range lns {
		role := RoleLeaderless
		if mode == "leader-follower" {
			role = RoleFollower
			if i == 0 {
				role = RoleLeader
			}
		}
		node, err := NewNode(i, role, urls, 0, Config{R: 1, W: n}, DefaultDelays, log)
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: node.Routes()}
		go srv.Serve(lns[i])
		t.Cleanup(func() { srv.Close() })
	}
	return &cluster{urls: urls}
}

func resetCluster(t *testing.T, c *cluster) {
	t.Helper()
	resp, err := http.Post(c.urls[0]+"/admin/reset", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

// ------------------------------------------------------------------ client

type kv struct {
	status  int
	Value   string  `json:"value"`
	Version Version `json:"version"`
	Node    int     `json:"node"`
}

func call(t *testing.T, method, u string, body any) kv {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, u, rd)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out kv
	_ = json.NewDecoder(resp.Body).Decode(&out)
	out.status = resp.StatusCode
	return out
}

func set(t *testing.T, node, key, value string) kv {
	return call(t, http.MethodPost, node+"/set", map[string]string{"key": key, "value": value})
}
func get(t *testing.T, node, key string) kv {
	return call(t, http.MethodGet, node+"/get?key="+url.QueryEscape(key), nil)
}
func localRead(t *testing.T, node, key string) kv {
	return call(t, http.MethodGet, node+"/local_read?key="+url.QueryEscape(key), nil)
}
func configure(t *testing.T, node string, w, r int) {
	t.Helper()
	if got := call(t, http.MethodPut, node+"/config", Config{W: w, R: r}); got.status != http.StatusOK {
		t.Fatalf("PUT /config w=%d r=%d: status %d", w, r, got.status)
	}
}

var lfConfigs = []struct {
	name string
	w, r int
}{{"W5R1", 5, 1}, {"W1R5", 1, 5}, {"W3R3", 3, 3}}

// ------------------------------------------------------------- API basics

func TestClusterAPI(t *testing.T) {
	c := startCluster(t, "leader-follower", "KV_LF_NODES")
	leader, follower := c.urls[0], c.urls[1]
	configure(t, leader, 5, 1)

	if got := set(t, leader, "", "x"); got.status != http.StatusBadRequest {
		t.Errorf("empty key: status %d, want 400", got.status)
	}
	if got := get(t, leader, "missing"); got.status != http.StatusNotFound {
		t.Errorf("missing key: status %d, want 404", got.status)
	}
	if got := set(t, leader, "empty", ""); got.status != http.StatusCreated {
		t.Errorf("empty value: status %d, want 201", got.status)
	}
	if got := get(t, follower, "empty"); got.status != http.StatusOK || got.Value != "" {
		t.Errorf("read empty value: status %d value %q", got.status, got.Value)
	}
	if got := set(t, follower, "k", "v"); got.status != http.StatusMisdirectedRequest {
		t.Errorf("write to follower: status %d, want 421", got.status)
	}
	if got := call(t, http.MethodPut, leader+"/config", Config{W: 6, R: 1}); got.status != http.StatusBadRequest {
		t.Errorf("w > n: status %d, want 400", got.status)
	}
	// Versions go up by one per write.
	a, b := set(t, leader, "v", "1"), set(t, leader, "v", "2")
	if b.Version.Counter != a.Version.Counter+1 {
		t.Errorf("versions %v then %v, want +1", a.Version, b.Version)
	}
}

// ------------------------------------------- D.1 leader-follower consistency

// After the leader acknowledges a write, a read from the leader and a read
// from every follower must return that write, in all three configurations.
func TestClusterLeaderFollowerConsistency(t *testing.T) {
	c := startCluster(t, "leader-follower", "KV_LF_NODES")
	leader := c.urls[0]
	for _, cfg := range lfConfigs {
		t.Run(cfg.name, func(t *testing.T) {
			configure(t, leader, cfg.w, cfg.r)
			key := "consistency-" + cfg.name
			for i := range 3 {
				value := fmt.Sprintf("%s-%d", cfg.name, i)
				start := time.Now()
				w := set(t, leader, key, value)
				if w.status != http.StatusCreated {
					t.Fatalf("set: status %d", w.status)
				}
				t.Logf("write %d acked after %v with version %v", i, time.Since(start).Round(time.Millisecond), w.Version)

				if got := get(t, leader, key); got.status != http.StatusOK || got.Value != value || got.Version != w.Version {
					t.Errorf("read from leader: got %q %v (status %d), want %q %v", got.Value, got.Version, got.status, value, w.Version)
				}
				for f := 1; f < len(c.urls); f++ {
					if got := get(t, c.urls[f], key); got.status != http.StatusOK || got.Value != value || got.Version != w.Version {
						t.Errorf("read from follower %d: got %q %v (status %d), want %q %v", f, got.Value, got.Version, got.status, value, w.Version)
					}
				}
			}
		})
	}
}

// --------------------------------------- D.2 leader-follower update window

// observeWindow sends a write to coordinator in the background and, until it
// is acknowledged, polls local_read (or get) on every other node every 10ms.
// It returns how many polls saw a node behind the write being made, and the
// acknowledged write.
func observeWindow(t *testing.T, c *cluster, coord int, key, oldValue, newValue string, read func(*testing.T, string, string) kv) (stale, polls int, ack kv) {
	t.Helper()
	done := make(chan kv, 1)
	go func() { done <- set(t, c.urls[coord], key, newValue) }()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case ack = <-done:
			return stale, polls, ack
		case <-tick.C:
			for i, u := range c.urls {
				if i == coord {
					continue
				}
				polls++
				if got := read(t, u, key); got.Value == oldValue {
					stale++
				}
			}
		}
	}
}

// Within the update window, local_read on followers returns the old value:
// the leader updates followers one at a time (100ms apply + 200ms sleep each),
// so follower k only has the new value about k*300ms after the write started.
func TestClusterLeaderFollowerLocalReadWindow(t *testing.T) {
	c := startCluster(t, "leader-follower", "KV_LF_NODES")
	leader := c.urls[0]
	for _, cfg := range lfConfigs {
		t.Run(cfg.name, func(t *testing.T) {
			key := "window-" + cfg.name
			configure(t, leader, 5, cfg.r) // seed the old value on every node
			if got := set(t, leader, key, "old"); got.status != http.StatusCreated {
				t.Fatalf("seed: status %d", got.status)
			}
			configure(t, leader, cfg.w, cfg.r)

			// W=1 acks at once, so there is nothing to poll before the ack;
			// for it the window shows up in behindAfterAck below instead
			// (N-W followers are still behind when the client gets 201).
			stale, polls, ack := observeWindow(t, c, 0, key, "old", "new", localRead)
			if ack.status != http.StatusCreated {
				t.Fatalf("set: status %d", ack.status)
			}
			// Probe all followers at once: probed one after another, a remote
			// test client (~30ms per round trip) would reach the last
			// follower after the first one had already been updated (~100ms).
			behind := make(chan bool, len(c.urls)-1)
			for i := 1; i < len(c.urls); i++ {
				go func() { behind <- localRead(t, c.urls[i], key).Value == "old" }()
			}
			behindAfterAck := 0
			for i := 1; i < len(c.urls); i++ {
				if <-behind {
					behindAfterAck++
				}
			}
			t.Logf("during the write: %d of %d local_reads on followers were stale; right after the ack %d followers still had the old value", stale, polls, behindAfterAck)
			if cfg.w > 1 && stale == 0 {
				t.Errorf("expected local_read to expose the update window, saw no stale value in %d polls", polls)
			}
			// The guarantee: at the ack at least W nodes have the write, so at
			// most N-W followers are behind; and with W < N some still are.
			// (Locally the count is exactly N-W. Against a remote cluster the
			// probes land some tens of ms after the ack, and by then the next
			// follower may already be updated, so only the bound is checked.)
			if most := len(c.urls) - cfg.w; behindAfterAck > most {
				t.Errorf("right after the ack %d followers had the old value, want at most N-W = %d", behindAfterAck, most)
			}
			if cfg.w < len(c.urls) && behindAfterAck == 0 {
				t.Errorf("W=%d < N but no follower was behind right after the ack", cfg.w)
			}

			// Eventually every follower converges.
			deadline := time.Now().Add(3 * time.Second)
			for i := 1; i < len(c.urls); i++ {
				for localRead(t, c.urls[i], key).Value != "new" {
					if time.Now().After(deadline) {
						t.Fatalf("follower %d did not converge", i)
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
		})
	}
}

// At load: many concurrent writes to different keys, each probed by
// local_read on a random follower in the middle of its window.
func TestClusterLeaderFollowerLocalReadUnderLoad(t *testing.T) {
	c := startCluster(t, "leader-follower", "KV_LF_NODES")
	leader := c.urls[0]
	configure(t, leader, 5, 1)
	const writes = 40
	type res struct{ stale, probes int }
	out := make(chan res, writes)
	for i := range writes {
		go func() {
			key := fmt.Sprintf("load-%d", i)
			done := make(chan struct{})
			go func() { set(t, leader, key, "v"); close(done) }()
			r := res{}
			for {
				select {
				case <-done:
					out <- r
					return
				case <-time.After(25 * time.Millisecond):
					f := 1 + (i+r.probes)%(len(c.urls)-1)
					r.probes++
					if localRead(t, c.urls[f], key).status == http.StatusNotFound {
						r.stale++
					}
				}
			}
		}()
	}
	var total res
	for range writes {
		r := <-out
		total.stale += r.stale
		total.probes += r.probes
	}
	t.Logf("%d concurrent writes: %d of %d local_read probes inside the window were inconsistent", writes, total.stale, total.probes)
	if total.stale == 0 {
		t.Error("expected inconsistent local_reads under load")
	}
}

// ------------------------------------------- D.3 leaderless update window

// Leaderless, W=N, R=1: the node that takes the write coordinates it. During
// the write, get on the other nodes returns the old value; after the ack the
// coordinator and every other node return the new one.
func TestClusterLeaderlessWindow(t *testing.T) {
	c := startCluster(t, "leaderless", "KV_LL_NODES")
	configure(t, c.urls[0], len(c.urls), 1)
	for round := range 3 {
		coord := (round*2 + 1) % len(c.urls) // a different coordinator each round
		key := fmt.Sprintf("leaderless-%d", round)
		if got := set(t, c.urls[(coord+1)%len(c.urls)], key, "old"); got.status != http.StatusCreated {
			t.Fatalf("seed: status %d", got.status)
		}

		stale, polls, ack := observeWindow(t, c, coord, key, "old", "new", get)
		if ack.status != http.StatusCreated || ack.Node != coord {
			t.Fatalf("set: status %d, coordinator %d (want %d)", ack.status, ack.Node, coord)
		}
		t.Logf("round %d, coordinator %d: %d of %d gets on other nodes during the write returned the old value", round, coord, stale, polls)
		if stale == 0 {
			t.Errorf("expected stale gets inside the window")
		}

		if got := get(t, c.urls[coord], key); got.Value != "new" || got.Version != ack.Version {
			t.Errorf("coordinator after ack: %q %v, want new %v", got.Value, got.Version, ack.Version)
		}
		for i, u := range c.urls {
			if i == coord {
				continue
			}
			if got := get(t, u, key); got.Value != "new" || got.Version != ack.Version {
				t.Errorf("node %d after ack: %q %v, want new %v", i, got.Value, got.Version, ack.Version)
			}
		}
	}
}

// Concurrent writes to one key through different coordinators: every node
// ends up with the same winner, because all replicas order versions the same
// way (counter, then node id).
func TestClusterLeaderlessConvergence(t *testing.T) {
	c := startCluster(t, "leaderless", "KV_LL_NODES")
	configure(t, c.urls[0], len(c.urls), 1)
	done := make(chan kv, len(c.urls))
	for i, u := range c.urls {
		go func() { done <- set(t, u, "race", fmt.Sprintf("from-%d", i)) }()
	}
	for range c.urls {
		if got := <-done; got.status != http.StatusCreated {
			t.Fatalf("set: status %d", got.status)
		}
	}
	first := localRead(t, c.urls[0], "race")
	for i, u := range c.urls {
		if got := localRead(t, u, "race"); got.Value != first.Value || got.Version != first.Version {
			t.Errorf("node %d has %q %v, node 0 has %q %v", i, got.Value, got.Version, first.Value, first.Version)
		}
	}
	t.Logf("all nodes agree on %q %v", first.Value, first.Version)
}

// Regression test for a bug the load test found: with W=1 the leader acks at
// once and keeps replicating for ~1.2s. A reset during that time used to clear
// the followers, and then the late replication messages put the old write
// back. Resets now start a new epoch and replicas refuse older epochs.
func TestClusterResetFencesInFlightReplication(t *testing.T) {
	c := startCluster(t, "leader-follower", "KV_LF_NODES")
	leader := c.urls[0]
	configure(t, leader, 1, 5)
	if got := set(t, leader, "fenced", "before-reset"); got.status != http.StatusCreated {
		t.Fatalf("set: status %d", got.status)
	}
	resetCluster(t, c) // replication of the write above is still in flight
	time.Sleep(1500 * time.Millisecond)
	for i, u := range c.urls {
		if got := localRead(t, u, "fenced"); got.status != http.StatusNotFound {
			t.Errorf("node %d: write from before the reset reappeared: %q %v", i, got.Value, got.Version)
		}
	}
	configure(t, leader, 5, 1)
}
