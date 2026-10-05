package main

import (
	"fmt"
	"sync"
	"time"
)

// SafeMap 把 map 和保护它的锁放在一起，
// 外部只能通过方法访问 map，不会忘记加锁
type SafeMap struct {
	mu sync.Mutex
	m  map[int]int
}

// Set 写入一个键值对。指针接收者，避免复制锁
func (s *SafeMap) Set(k, v int) {
	s.mu.Lock()
	defer s.mu.Unlock() // 函数返回时自动解锁
	s.m[k] = v
}

// Len 读取 map 长度，读操作同样要加锁
func (s *SafeMap) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

func main() {
	sm := &SafeMap{m: make(map[int]int)}
	var wg sync.WaitGroup

	start := time.Now() // 在启动 goroutine 之前开始计时

	for g := range 50 {
		wg.Go(func() {
			for i := range 1000 {
				sm.Set(g*1000+i, i) // 每次写入都会加锁、解锁
			}
		})
	}

	wg.Wait()
	elapsed := time.Since(start) // 所有 goroutine 结束后停止计时

	fmt.Println("len:", sm.Len())
	fmt.Println("time:", elapsed)
}