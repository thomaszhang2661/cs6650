package main

/*
 * Entry point for the server program that implements the KV_PROTOCOL.
 * Defaults to serving on port 8080, but can be configured via command line
 * to serve on another port.
 *
 * OPTIONAL COMMAND LINE ARGS:
 * -port=XYZ : If present and XYZ is a valid port number,
 *             changes the service port to XYZ.
 */

import (
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
)

const DEFAULT_PORT = 8080

func main() {

	args := os.Args[1:] //Removes program name

	port := DEFAULT_PORT
	if len(args) > 0 {
		port = extract_port_number(args)
	}

	// Listen for a connection
	ln, err := net.Listen("tcp", fmt.Sprintf(":%v", port))
	if err != nil {
		fmt.Println("Failed to listen")
	}

	fmt.Printf("Listening on port %v\n", port)

	// Accept the first connection
	conn, err := ln.Accept()
	if err != nil {
		fmt.Println("Error in accepting")
	}


	// 	// 循环接受连接，每来一个客户端就开一个 goroutine 处理
	// for {
	// 	conn, err := ln.Accept()
	// 	if err != nil {
	// 		fmt.Println("Error in accepting:", err)
	// 		continue // 这个连接出错就跳过，继续等下一个
	// 	}
	// 	go Handle_client(conn) // 交给新 goroutine，主循环立刻回去等下一个客户端 go 是 Go 语言里启动一个新 goroutine 的关键字。写在一个函数调用前面，意思是"把这个函数放到后台去运行，我不等它，继续往下走"。
	// }
	Handle_client(conn)
}

// Finds the first occurence of the "-port" command line argument
// and attempts to extract the port number.
//
// Returns the port number as an integer if successful.
// If not an integer or not positive, the error is logged and the program exits.
func extract_port_number(args []string) int {
	for _, arg := range args {
		if strings.Contains(arg, "-port") {
			val := strings.Split(arg, "=")[1]
			val = strings.TrimSuffix(val, "\n")
			port_num, err := strconv.Atoi(val)
			if err != nil || port_num <= 0 {
				log.Fatalf("Unknown port number: \"%v\"", port_num)
			}
		}
	}
	return DEFAULT_PORT// What？
	// return port_num
}
