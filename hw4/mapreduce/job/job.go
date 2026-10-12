package job

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mapreduce/api"
)

// Config says which workers to use and what to process.
type Config struct {
	Splitter string   // base URL, e.g. http://localhost:8080
	Mappers  []string // one base URL per mapper; also decides the number of chunks
	Reducer  string
	Input    string // S3 key of the input file
	Job      string // job ID, used to separate runs in S3
}

// Result records everything about one run, for verification and experiments.
type Result struct {
	Job       string              `json:"job"`
	Input     string              `json:"input"`
	Mappers   int                 `json:"mappers"`
	Split     api.SplitResponse   `json:"split"`
	Maps      []api.MapResponse   `json:"maps"`
	MapWallMs []float64           `json:"map_wall_ms"`
	Reduce    api.ReduceResponse  `json:"reduce"`
	SplitMs   float64             `json:"split_ms"`
	MapMs     float64             `json:"map_ms"`
	ReduceMs  float64             `json:"reduce_ms"`
	TotalMs   float64             `json:"total_ms"`
}

var client = &http.Client{Timeout: 2 * time.Minute}

// Run executes split, then all maps in parallel, then reduce.
func Run(ctx context.Context, cfg Config) (*Result, error) {
	n := len(cfg.Mappers)
	if n == 0 {
		return nil, errors.New("no mappers configured")
	}
	res := &Result{Job: cfg.Job, Input: cfg.Input, Mappers: n}
	start := time.Now()

	// 1. Split into one chunk per mapper.
	t := time.Now()
	q := url.Values{"input": {cfg.Input}, "n": {fmt.Sprint(n)}, "job": {cfg.Job}}
	if err := getJSON(ctx, cfg.Splitter+"/split?"+q.Encode(), &res.Split); err != nil {
		return nil, fmt.Errorf("split: %w", err)
	}
	res.SplitMs = since(t)

	// 2. Map all chunks at the same time.
	t = time.Now()
	res.Maps = make([]api.MapResponse, n)
	res.MapWallMs = make([]float64, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i, chunk := range res.Split.Chunks {
		wg.Go(func() {
			ti := time.Now()
			q := url.Values{"chunk": {chunk}}
			errs[i] = getJSON(ctx, cfg.Mappers[i]+"/map?"+q.Encode(), &res.Maps[i])
			res.MapWallMs[i] = since(ti)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("map: %w", err)
	}
	res.MapMs = since(t)

	// 3. Reduce all map outputs.
	t = time.Now()
	outputs := make([]string, n)
	for i, m := range res.Maps {
		outputs[i] = m.Output
	}
	q = url.Values{"inputs": {strings.Join(outputs, ",")}}
	if err := getJSON(ctx, cfg.Reducer+"/reduce?"+q.Encode(), &res.Reduce); err != nil {
		return nil, fmt.Errorf("reduce: %w", err)
	}
	res.ReduceMs = since(t)

	res.TotalMs = since(start)
	return res, nil
}

// getJSON sends a GET request and decodes the JSON reply into out.
func getJSON(ctx context.Context, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s: %s: %s", u, resp.Status, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func since(t time.Time) float64 {
	return float64(time.Since(t).Microseconds()) / 1000
}