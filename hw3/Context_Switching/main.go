package main

import (
	"fmt"
	"runtime"
	"sync"
	"time"
)

const Rounds = 1_000_000 // 来回次数

// pingPong 让两个 goroutine 通过无缓冲 channel 来回传递信号，返回总耗时
func pingPong() time.Duration {
	// struct{} 是空结构体，不占内存，只用来表示"有一个信号"
	ping := make(chan struct{}) // 无缓冲：发送会阻塞，直到对方接收
	pong := make(chan struct{})
	var wg sync.WaitGroup

	start := time.Now()

	// goroutine A：发 ping，等 pong
	wg.Go(func() {
		// runtime.LockOSThread()
		// defer runtime.UnlockOSThread()	
		for range Rounds {
			ping <- struct{}{}
			<-pong
		}
	})

	// goroutine B：等 ping，回 pong
	wg.Go(func() {
		// runtime.LockOSThread()
		// defer runtime.UnlockOSThread()
		for range Rounds {
			<-ping
			pong <- struct{}{}
		}
	})

	wg.Wait()
	return time.Since(start)
}

func main() {
	fmt.Println("CPU cores:", runtime.NumCPU())

	// 情况一：只用一个 OS 线程
	runtime.GOMAXPROCS(1)
	single := pingPong()
	fmt.Printf("GOMAXPROCS=1:  total %v, avg switch %v\n",
		single, single/time.Duration(2*Rounds))

	// 情况二：恢复默认，使用所有 CPU 核心
	runtime.GOMAXPROCS(runtime.NumCPU())
	multi := pingPong()
	fmt.Printf("GOMAXPROCS=%d: total %v, avg switch %v\n",
		runtime.NumCPU(), multi, multi/time.Duration(2*Rounds))
}