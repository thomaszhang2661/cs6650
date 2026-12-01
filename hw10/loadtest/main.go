// Command kvload is the load-test client for the replicated KV store.
//
// It is an open-loop generator: operations arrive as a Poisson process at
// -rate per second, independent of how long earlier operations take. Each
// operation picks
//
//   - its kind: a write with probability -write-ratio, otherwise a read;
//   - its key: Zipf(-zipf-s) over -keys keys (rank 1 is the hottest key);
//   - its node: writes go to the leader (leader-follower) or a random node
//     (leaderless); reads go to a random node in both modes.
//
// Every operation is logged to -out as one CSV row with its start and end time
// (microseconds since the run began), the node, the status and the version
// returned. Staleness is decided afterwards by analyze.py, which can see every
// write's start and acknowledgement time.
//
// Why the reads and writes of one key are close in time: with Poisson arrivals
// at rate λ and key k chosen with probability p_k, operations on key k form a
// Poisson process of rate λ·p_k (thinning), and writes on key k one of rate
// λ·w·p_k. So the gap from a read back to the last write of its key is
// exponential with mean 1/(λ·w·p_k). With λ=200/s, 200 keys and s=1.2, the
// hottest key has p≈0.26: about 52 operations per second.
package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type record struct {
	Op               byte // 'w' or 'r'
	Key              string
	Node             int
	Start, End       time.Duration
	Status           int
	Counter, VerNode int64
	Diverged         bool
	Replicas         int
	Value            string
	Err              string
}

type kvResp struct {
	Value   string `json:"value"`
	Version struct {
		Counter int64 `json:"counter"`
		Node    int64 `json:"node"`
	} `json:"version"`
	Node     int  `json:"node"`
	Replicas int  `json:"replicas"`
	Diverged bool `json:"diverged"`
}

func main() {
	mode := flag.String("mode", "lf", "lf (leader-follower, nodes[0] is the leader) or ll (leaderless)")
	nodesFlag := flag.String("nodes", "", "comma-separated node base URLs")
	rate := flag.Float64("rate", 200, "operations per second (Poisson arrivals)")
	duration := flag.Duration("duration", 60*time.Second, "how long to generate load")
	writeRatio := flag.Float64("write-ratio", 0.1, "fraction of operations that are writes")
	keys := flag.Int("keys", 200, "number of distinct keys")
	zipfS := flag.Float64("zipf-s", 1.2, "Zipf exponent (> 1); 0 means uniform keys")
	w := flag.Int("w", 0, "if > 0, PUT /config with this W before the run")
	r := flag.Int("r", 0, "if > 0, PUT /config with this R before the run")
	out := flag.String("out", "run.csv", "CSV output")
	seed := flag.Uint64("seed", 1, "random seed")
	flag.Parse()

	nodes := strings.Split(*nodesFlag, ",")
	if len(nodes) < 2 || nodes[0] == "" {
		fatal("need -nodes with at least two URLs")
	}
	client := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{MaxIdleConns: 4096, MaxIdleConnsPerHost: 2048, IdleConnTimeout: 90 * time.Second}}

	if *w > 0 || *r > 0 {
		body, _ := json.Marshal(map[string]int{"w": *w, "r": *r})
		req, _ := http.NewRequest(http.MethodPut, nodes[0]+"/config", bytes.NewReader(body))
		mustOK(client.Do(req))
	}
	mustOK(client.Post(nodes[0]+"/admin/reset", "application/json", nil))

	keyName := func(i int) string { return "key-" + strconv.Itoa(i) }
	writeNode := func(rng *rand.Rand) int {
		if *mode == "lf" {
			return 0
		}
		return rng.IntN(len(nodes))
	}

	// Prefill every key once (concurrently, not logged), so reads find a value
	// and the measured run starts from a steady state.
	{
		var wg sync.WaitGroup
		rng := rand.New(rand.NewPCG(*seed, 99))
		for i := range *keys {
			n := writeNode(rng)
			wg.Add(1)
			go func() { defer wg.Done(); doSet(client, nodes[n], keyName(i), "prefill") }()
		}
		wg.Wait()
		time.Sleep(1500 * time.Millisecond) // let W<N background replication finish
	}

	rng := rand.New(rand.NewPCG(*seed, 7))
	var pickKey func() int
	if *zipfS > 0 {
		z := rand.NewZipf(rng, *zipfS, 1, uint64(*keys-1))
		pickKey = func() int { return int(z.Uint64()) }
	} else {
		pickKey = func() int { return rng.IntN(*keys) }
	}

	var (
		mu   sync.Mutex
		recs []record
		wg   sync.WaitGroup
	)
	begin := time.Now()
	next := time.Duration(0)
	seq := 0
	for next < *duration {
		next += time.Duration(rng.ExpFloat64() / *rate * float64(time.Second))
		if d := next - time.Since(begin); d > 0 {
			time.Sleep(d)
		}
		key := keyName(pickKey())
		isWrite := rng.Float64() < *writeRatio
		node := rng.IntN(len(nodes))
		if isWrite {
			node = writeNode(rng)
		}
		seq++
		value := "v" + strconv.Itoa(seq)
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := record{Key: key, Node: node, Start: time.Since(begin)}
			var resp *http.Response
			var err error
			if isWrite {
				rec.Op = 'w'
				resp, err = doSet(client, nodes[node], key, value)
			} else {
				rec.Op = 'r'
				resp, err = client.Get(nodes[node] + "/get?key=" + url.QueryEscape(key))
			}
			if err == nil {
				var kr kvResp
				_ = json.NewDecoder(resp.Body).Decode(&kr)
				resp.Body.Close()
				rec.Status, rec.Value, rec.Counter, rec.VerNode = resp.StatusCode, kr.Value, kr.Version.Counter, kr.Version.Node
				rec.Diverged = resp.Header.Get("X-Replicas-Diverged") == "true"
				rec.Replicas, _ = strconv.Atoi(resp.Header.Get("X-Replicas-Read"))
			} else {
				rec.Err = err.Error()
			}
			rec.End = time.Since(begin)
			mu.Lock()
			recs = append(recs, rec)
			mu.Unlock()
		}()
	}
	wg.Wait()

	slices.SortFunc(recs, func(a, b record) int { return int(a.Start - b.Start) })
	if err := writeCSV(*out, recs); err != nil {
		fatal(err.Error())
	}
	summarize(recs, time.Since(begin))
}

func doSet(c *http.Client, node, key, value string) (*http.Response, error) {
	body, _ := json.Marshal(map[string]string{"key": key, "value": value})
	return c.Post(node+"/set", "application/json", bytes.NewReader(body))
}

func writeCSV(path string, recs []record) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	cw := csv.NewWriter(f)
	_ = cw.Write([]string{"op", "key", "node", "start_us", "end_us", "status", "ver_counter", "ver_node", "diverged", "replicas", "value", "err"})
	for _, r := range recs {
		_ = cw.Write([]string{string(r.Op), r.Key, strconv.Itoa(r.Node),
			strconv.FormatInt(r.Start.Microseconds(), 10), strconv.FormatInt(r.End.Microseconds(), 10),
			strconv.Itoa(r.Status), strconv.FormatInt(r.Counter, 10), strconv.FormatInt(r.VerNode, 10),
			strconv.FormatBool(r.Diverged), strconv.Itoa(r.Replicas), r.Value, r.Err})
	}
	cw.Flush()
	return cw.Error()
}

func summarize(recs []record, elapsed time.Duration) {
	for _, op := range []byte{'w', 'r'} {
		var lat []float64
		errs := 0
		for _, r := range recs {
			if r.Op != op {
				continue
			}
			if r.Err != "" || r.Status >= 500 {
				errs++
			}
			lat = append(lat, float64(r.End-r.Start)/float64(time.Millisecond))
		}
		if len(lat) == 0 {
			continue
		}
		slices.Sort(lat)
		q := func(p float64) float64 { return lat[int(math.Min(float64(len(lat)-1), p*float64(len(lat))))] }
		fmt.Printf("%s n=%d errors=%d p50=%.1fms p95=%.1fms p99=%.1fms max=%.1fms\n",
			map[byte]string{'w': "write", 'r': "read "}[op], len(lat), errs, q(.5), q(.95), q(.99), lat[len(lat)-1])
	}
	fmt.Printf("total %d ops in %v (%.1f ops/s)\n", len(recs), elapsed.Round(time.Millisecond), float64(len(recs))/elapsed.Seconds())
}

func mustOK(resp *http.Response, err error) {
	if err != nil {
		fatal(err.Error())
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		fatal(fmt.Sprintf("%s: %d %s", resp.Request.URL, resp.StatusCode, b))
	}
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "kvload:", msg)
	os.Exit(1)
}
