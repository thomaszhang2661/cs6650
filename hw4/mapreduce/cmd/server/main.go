package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mapreduce/api"
	"mapreduce/store"
	"mapreduce/wc"
)

var st *store.Store

func main() {
	bucket := os.Getenv("BUCKET")
	if bucket == "" {
		log.Fatal("BUCKET environment variable is not set")
	}

	var err error
	st, err = store.New(context.Background(), bucket)
	if err != nil {
		log.Fatal(err)
	}

	r := gin.Default()
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.GET("/map", handleMap)
	r.GET("/split", handleSplit)   
	r.GET("/reduce", handleReduce)
	log.Fatal(r.Run(":8080"))
}

// type mapResponse struct {
// 	Output    string  `json:"output"`
// 	Bytes     int     `json:"bytes"`
// 	Words     int     `json:"words"`
// 	Distinct  int     `json:"distinct"`
// 	ReadMs    float64 `json:"read_ms"`
// 	ComputeMs float64 `json:"compute_ms"`
// 	WriteMs   float64 `json:"write_ms"`
// }

func handleMap(c *gin.Context) {
	chunk := c.Query("chunk")
	if chunk == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing chunk parameter"})
		return
	}
	out := mapOutputKey(chunk)

	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()

	t0 := time.Now()
	data, err := st.Get(ctx, chunk)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	t1 := time.Now()
	counts := wc.Count(string(data))

	t2 := time.Now()
	body, err := json.MarshalIndent(counts, "", "  ")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := st.Put(ctx, out, body); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	t3 := time.Now()

	total := 0
	for _, n := range counts {
		total += n
	}
	c.JSON(http.StatusOK, api.MapResponse{
		Output:    out,
		Bytes:     len(data),
		Words:     total,
		Distinct:  len(counts),
		ReadMs:    ms(t1.Sub(t0)),
		ComputeMs: ms(t2.Sub(t1)),
		WriteMs:   ms(t3.Sub(t2)),
	})
}

// mapOutputKey derives a fixed output key from the chunk key:
// jobs/run-001/chunks/chunk-0.txt -> jobs/run-001/map-output/chunk-0.json
func mapOutputKey(chunk string) string {
	name := strings.TrimSuffix(path.Base(chunk), path.Ext(chunk)) + ".json"
	return path.Join(path.Dir(path.Dir(chunk)), "map-output", name)
}

func ms(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}


// type splitResponse struct {
// 	Chunks    []string `json:"chunks"`
// 	Sizes     []int    `json:"sizes"`
// 	ReadMs    float64  `json:"read_ms"`
// 	ComputeMs float64  `json:"compute_ms"`
// 	WriteMs   float64  `json:"write_ms"`
// }

func handleSplit(c *gin.Context) {
	input := c.Query("input")
	if input == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing input parameter"})
		return
	}
	n, err := strconv.Atoi(c.DefaultQuery("n", "3"))
	if err != nil || n < 1 || n > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "n must be an integer between 1 and 100"})
		return
	}
	job := c.DefaultQuery("job", "run-"+time.Now().Format("20060102-150405"))

	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()

	t0 := time.Now()
	data, err := st.Get(ctx, input)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	t1 := time.Now()
	chunks := wc.Split(data, n)

	t2 := time.Now()
	keys := make([]string, n)
	sizes := make([]int, n)
	for i, chunk := range chunks {
		key := fmt.Sprintf("jobs/%s/chunks/chunk-%d.txt", job, i)
		if err := st.Put(ctx, key, chunk); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		keys[i] = key
		sizes[i] = len(chunk)
	}
	t3 := time.Now()

	c.JSON(http.StatusOK, api.SplitResponse{
		Chunks:    keys,
		Sizes:     sizes,
		ReadMs:    ms(t1.Sub(t0)),
		ComputeMs: ms(t2.Sub(t1)),
		WriteMs:   ms(t3.Sub(t2)),
	})
}

// type reduceResponse struct {
// 	Output    string  `json:"output"`
// 	Inputs    int     `json:"inputs"`
// 	Words     int     `json:"words"`
// 	Distinct  int     `json:"distinct"`
// 	ReadMs    float64 `json:"read_ms"`
// 	ComputeMs float64 `json:"compute_ms"`
// 	WriteMs   float64 `json:"write_ms"`
// }

func handleReduce(c *gin.Context) {
	param := c.Query("inputs")
	if param == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing inputs parameter"})
		return
	}
	keys := strings.Split(param, ",")
	out := path.Join(path.Dir(path.Dir(keys[0])), "final", "result.json")

	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()

	t0 := time.Now()
	raw := make([][]byte, len(keys))
	for i, key := range keys {
		data, err := st.Get(ctx, key)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		raw[i] = data
	}

	t1 := time.Now()
	parts := make([]map[string]int, len(raw))
	for i, data := range raw {
		if err := json.Unmarshal(data, &parts[i]); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "decode " + keys[i] + ": " + err.Error()})
			return
		}
	}
	total := wc.Merge(parts...)

	t2 := time.Now()
	body, err := json.MarshalIndent(total, "", "  ")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := st.Put(ctx, out, body); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	t3 := time.Now()

	words := 0
	for _, n := range total {
		words += n
	}
	c.JSON(http.StatusOK, api.ReduceResponse{
		Output:    out,
		Inputs:    len(keys),
		Words:     words,
		Distinct:  len(total),
		ReadMs:    ms(t1.Sub(t0)),
		ComputeMs: ms(t2.Sub(t1)),
		WriteMs:   ms(t3.Sub(t2)),
	})
}