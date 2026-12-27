package main

import (
	"os"
	"strconv"

	"github.com/sushantpardhi/scylla/internal/uci"
)

func main() {
	engine := uci.NewUCIEngine()
	if len(os.Args) >= 2 && os.Args[1] == "bench" {
		depth := 11
		if len(os.Args) >= 3 {
			if d, err := strconv.Atoi(os.Args[2]); err == nil && d > 0 {
				depth = d
			}
		}
		engine.Bench(os.Stdout, depth)
		return
	}
	engine.Loop(os.Stdin, os.Stdout)
}
