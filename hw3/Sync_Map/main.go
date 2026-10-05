package main

import (
	"fmt"
	"sync"
	"time"
)

func main() {
	// 零值即可用，不需要 make，也不需要自己加锁
	var m sync.Map
	var wg sync.WaitGroup

	start := time.Now()

	for g := range 50 {
		wg.Go(func() {
			for i := range 1000 {
				// Store 内部自己处理并发安全
				m.Store(g*1000+i, i)
			}
		})
	}

	wg.Wait()
	elapsed := time.Since(start)

	// sync.Map 没有 Len()，只能遍历计数。
	// Range 对每个键值对调用一次回调函数，回调返回 true 表示继续遍历
	count := 0
	m.Range(func(key, value any) bool {
		count++
		return true
	})

	fmt.Println("len:", count)
	fmt.Println("time:", elapsed)
}