package main

import (
	"context"
	"log"
	"runtime/debug"
	"time"
)

func supervise(ctx context.Context, name string, run func()) {
	for ctx.Err() == nil {
		if runRecovered(name, run) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
			log.Printf("restarting %s after panic", name)
		}
	}
}

func runRecovered(name string, run func()) (clean bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("PANIC in %s: %v\n%s", name, r, debug.Stack())
			clean = false
		}
	}()
	run()
	return true
}
