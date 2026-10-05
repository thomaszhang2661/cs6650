package main

import (
	"bufio"
	"fmt"
	"os"
	"time"
)

const N = 100000 // 写入行数

// 无缓冲：每一行都直接调用一次 f.Write，即一次系统调用
func writeUnbuffered(path string) time.Duration {
	f, err := os.Create(path) // 创建文件，已存在则清空
	if err != nil {
		panic(err)
	}

	start := time.Now()
	for i := range N {
		line := fmt.Sprintf("line %d\n", i)
		if _, err := f.Write([]byte(line)); err != nil {
			panic(err)
		}
	}
	if err := f.Close(); err != nil {
		panic(err)
	}
	return time.Since(start)
}

// 有缓冲：先写进内存中的缓冲区，攒满了才真正写入文件
func writeBuffered(path string) time.Duration {
	f, err := os.Create(path)
	if err != nil {
		panic(err)
	}

	w := bufio.NewWriter(f) // 默认 4KB 缓冲区

	start := time.Now()
	for i := range N {
		line := fmt.Sprintf("line %d\n", i)
		if _, err := w.WriteString(line); err != nil {
			panic(err)
		}
	}
	// 必须 Flush，把缓冲区里剩下不满 4KB 的数据写进文件，否则会丢失
	if err := w.Flush(); err != nil {
		panic(err)
	}
	if err := f.Close(); err != nil {
		panic(err)
	}
	return time.Since(start)
}

func main() {
	unbuf := writeUnbuffered("out_unbuffered.txt")
	buf := writeBuffered("out_buffered.txt")

	fmt.Println("unbuffered:", unbuf)
	fmt.Println("buffered:  ", buf)
	fmt.Printf("speedup:    %.1fx\n", float64(unbuf)/float64(buf))
}