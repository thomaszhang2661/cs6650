package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"mapreduce/store"
)

func main() {
	bucket := os.Getenv("BUCKET")
	if bucket == "" {
		log.Fatal("BUCKET environment variable is not set")
	}

	ctx := context.Background()
	st, err := store.New(ctx, bucket)
	if err != nil {
		log.Fatal(err)
	}

	start := time.Now()
	data, err := st.Get(ctx, "input/hamlet.txt")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("get:  %d bytes in %v\n", len(data), time.Since(start))

	start = time.Now()
	if err := st.Put(ctx, "test/hamlet-copy.txt", data); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("put:  %d bytes in %v\n", len(data), time.Since(start))

	back, err := st.Get(ctx, "test/hamlet-copy.txt")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("round trip identical:", bytes.Equal(data, back))
}