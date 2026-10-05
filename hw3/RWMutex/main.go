package main

import (
	"fmt"
	"sync"
	"time"
)

type SafeMap struct {
	mu sync.RWMutex // 改动 1：换成读写锁
	m  map[int]int
}

// 写操作：仍然用独占的写锁
func (s *SafeMap) Set(k, v int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
}

// 读操作：改动 2，用读锁，多个读者可以同时进入
func (s *SafeMap) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}

func main() {
	sm := &SafeMap{m: make(map[int]int)}
	var wg sync.WaitGroup

	start := time.Now()

	for g := range 50 {
		wg.Go(func() {
			for i := range 1000 {
				sm.Set(g*1000+i, i)
			}
		})
	}

	wg.Wait()
	elapsed := time.Since(start)

	fmt.Println("len:", sm.Len())
	fmt.Println("time:", elapsed)
}