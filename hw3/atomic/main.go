package main

import (
	"fmt"
	"sync"
)

func main() {

    //var ops atomic.Uint64
    var ops int
    var wg sync.WaitGroup

    // 启动 50 个 goroutine
    for range 50 {
    	// wg.Go：计数器加 1，在新的 goroutine 里运行这个匿名函数，
		// 函数结束时自动调用 Done() 让计数器减 1。
		// 它启动 goroutine 后立即返回，不会等函数执行完。
        // func（） 是匿名函数，即 wg.Go(func() {})包着的部分
        wg.Go(func() {
            // 每个 goroutine 把共享计数器加 1000 次

            for range 1000 {
				// 原子版本：Add 是一条不可分割的 CPU 指令，不会丢失更新
				//ops.Add(1)

				// 非原子版本：ops 通过闭包引用 main 中的同一个变量，
				// ops++ 实际是"读取、加一、写回"三步，
				// 多个 goroutine 交错执行时会丢失更新，结果小于 50000
                ops++
            }
        })
    }
	// 阻塞等待，直到所有 goroutine 都调用了 Done()（计数器归零）。
	// 这同时建立了 happens-before 关系，保证下面打印时能看到所有写入的最终值。
    wg.Wait()

    //fmt.Println("ops:", ops.Load())
    fmt.Println("ops:", ops)
}