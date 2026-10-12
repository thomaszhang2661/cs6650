package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"mapreduce/job"
)

func main() {
	local := "http://localhost:8080"
	splitter := flag.String("splitter", local, "splitter base URL")
	mappers := flag.String("mappers", local+","+local+","+local, "comma-separated mapper base URLs")
	reducer := flag.String("reducer", local, "reducer base URL")
	input := flag.String("input", "input/hamlet.txt", "S3 key of the input file")
	runs := flag.Int("runs", 1, "number of measured runs")
	warmup := flag.Bool("warmup", true, "do one unrecorded run first")
	out := flag.String("out", "results.jsonl", "file to append results to")
	flag.Parse()

	cfg := job.Config{
		Splitter: *splitter,
		Mappers:  strings.Split(*mappers, ","),
		Reducer:  *reducer,
		Input:    *input,
	}

	f, err := os.OpenFile(*out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)

	ctx := context.Background()
	if *warmup {
		cfg.Job = jobID("warmup")
		if _, err := job.Run(ctx, cfg); err != nil {
			log.Fatal("warmup: ", err)
		}
	}

	for i := range *runs {
		cfg.Job = jobID(fmt.Sprintf("run%d", i))
		res, err := job.Run(ctx, cfg)
		if err != nil {
			log.Fatal(err)
		}
		if err := enc.Encode(res); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s  split %4.0fms  map %4.0fms  reduce %4.0fms  total %5.0fms  words %d\n",
			res.Job, res.SplitMs, res.MapMs, res.ReduceMs, res.TotalMs, res.Reduce.Words)
	}
}

func jobID(tag string) string {
	return time.Now().Format("20060102-150405.000") + "-" + tag
}