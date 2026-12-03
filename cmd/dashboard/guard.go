package main

import (
	"context"
	"log"
	"runtime/debug"
	"time"
)

func guardSymbol(name string, fn func(symbol string)) func(symbol string) {
	if fn == nil {
		return nil
	}
	return func(symbol string) {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("PANIC in %s for %s: %v\n%s", name, symbol, r, debug.Stack())
			}
		}()
		fn(symbol)
	}
}

func guardValue[T any](name string, fn func(T)) func(T) {
	if fn == nil {
		return nil
	}
	return func(v T) {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("PANIC in %s: %v\n%s", name, r, debug.Stack())
			}
		}()
		fn(v)
	}
}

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
