package main

import (
	"fmt"
	"sync"
)

func main() {
	// 创建一个普通 map。必须用 make 初始化，nil map 写入会 panic
	m := make(map[int]int)

	var wg sync.WaitGroup

	// 启动 50 个 goroutine，g 是每个 goroutine 的编号（0 到 49）
	// Go 1.22+ 每轮循环都会创建新的 g，闭包捕获的是各自的值
	for g := range 50 {
		wg.Go(func() {
			// 每个 goroutine 写入 1000 个不同的 key：
			// g=0 写 0~999，g=1 写 1000~1999，以此类推，key 互不重叠
			for i := range 1000 {
				// 多个 goroutine 同时写同一个 map，没有任何同步保护
				m[g*1000+i] = i
			}
		})
	}

	// 等待所有 goroutine 结束
	wg.Wait()

	// 预期 50 × 1000 = 50000，但程序通常在这之前就崩溃了
	fmt.Println("len(m):", len(m))
}