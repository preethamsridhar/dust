package server

import (
	"log"
	"runtime/debug"
)

// safely runs background work, logging a panic instead of letting it take the whole server down:
// nothing else recovers a panic in a goroutine of our own.
func safely(what string, fn func()) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("%s panicked: %v\n%s", what, p, debug.Stack())
		}
	}()
	fn()
}
