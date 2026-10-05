package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"strings"
)

func main() {
	conn, err := net.Dial("tcp4", "localhost:8080")
	if err != nil {
		fmt.Print("Error connecting!")
	}
	fmt.Fprintf(conn, "DUMP\n")
	input_reader := bufio.NewReader(conn)
	msg, err := input_reader.ReadString('\n')
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to read message from connection: %v", err.Error())
		return
	}
	msg = strings.TrimRight(msg, "\n")
	for {
		msg, _ := input_reader.ReadString('\n')
		msg = strings.TrimRight(msg, "\n")
		if strings.Contains(msg, "END") {
			break
		}
		fmt.Println(msg)
	}
	fmt.Fprintf(conn, "GET 1\n")
	msg, _ = input_reader.ReadString('\n')
	msg = strings.TrimRight(msg, "\n")
	fmt.Printf("\"%v\"\n", msg)

	fmt.Fprintf(conn, "STORE title:author:24.99\n")
	msg, _ = input_reader.ReadString('\n')
	fmt.Printf("\"%v\"\n", msg)

	fmt.Fprintf(conn, "SEARCH Blue\n")
	msg, _ = input_reader.ReadString('\n')
	msg = strings.TrimRight(msg, "\n")
	for {
		msg, _ := input_reader.ReadString('\n')
		msg = strings.TrimRight(msg, "\n")
		if strings.Contains(msg, "END") {
			break
		}
		fmt.Println(msg)
	}

	fmt.Fprintf(conn, "DUMP\n")
	msg, _ = input_reader.ReadString('\n')
	msg = strings.TrimRight(msg, "\n")
	for {
		msg, _ := input_reader.ReadString('\n')
		msg = strings.TrimRight(msg, "\n")
		if strings.Contains(msg, "END") {
			break
		}
		fmt.Println(msg)
	}

	
	fmt.Fprintf(conn, "CLOSE\n")
	conn.Close()

}


// // readList 读取一个 START ... END 格式的回复，打印中间的每一行
// func readList(r *bufio.Reader) error {
// 	first, err := r.ReadString('\n')
// 	if err != nil {
// 		return err
// 	}
// 	if strings.TrimRight(first, "\r\n") != "START" {
// 		return fmt.Errorf("expected START, got %q", first)
// 	}
// 	for {
// 		line, err := r.ReadString('\n')
// 		if err != nil {
// 			return err
// 		}
// 		line = strings.TrimRight(line, "\r\n")
// 		if line == "END" {
// 			return nil
// 		}
// 		fmt.Println(line)
// 	}
// }