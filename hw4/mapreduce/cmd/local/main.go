package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"slices"
	"time"

	"mapreduce/wc"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatalf("usage: %s <input.txt> <output.json>", os.Args[0])
	}

	// data, err := os.ReadFile(os.Args[1])
	// if err != nil {
	// 	log.Fatal(err)
	// }
	readStart := time.Now()
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	readElapsed := time.Since(readStart)

	start := time.Now()
	counts := wc.Count(string(data))
	elapsed := time.Since(start)

	out, err := json.MarshalIndent(counts, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(os.Args[2], out, 0644); err != nil {
		log.Fatal(err)
	}

	total := 0
	for _, n := range counts {
		total += n
	}
	fmt.Printf("bytes:          %d\n", len(data))
	fmt.Printf("distinct words: %d\n", len(counts))
	fmt.Printf("total words:    %d\n", total)
	fmt.Printf("count time:     %v\n", elapsed)
	fmt.Printf("CSV,%s,%d,%.3f,%.3f\n", os.Args[1], len(data),
	float64(readElapsed.Microseconds())/1000, float64(elapsed.Microseconds())/1000)

	type pair struct {
		word string
		n    int
	}

	//切片 ： 1长度可变 2知道长度 3越界检查 4元素类型一致 5共享内存
	pairs := make([]pair, 0, len(counts))
	for w, n := range counts {
		pairs = append(pairs, pair{w, n})
	}
	slices.SortFunc(pairs, func(a, b pair) int {
		if c := cmp.Compare(b.n, a.n); c != 0 {
			return c
		}
		return cmp.Compare(a.word, b.word)
	})

	fmt.Println("\ntop 10:")
	for _, p := range pairs[:min(10, len(pairs))] {
		fmt.Printf("  %-10s %d\n", p.word, p.n)
	}
}
