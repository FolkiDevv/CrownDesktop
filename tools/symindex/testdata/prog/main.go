// A program for gotable_test.go: it prints what its own runtime says of the addresses on a stack with inlined calls.
package main

import (
	"fmt"
	"runtime"
)

//go:noinline
func outer(depth int) { middle(depth) } // one line: the call site of everything inlined into outer

func middle(depth int) {
	inner(depth)
}

func inner(depth int) {
	if depth > 0 {
		outer(depth - 1)
		return
	}
	report()
}

//go:noinline
func report() {
	pcs := make([]uintptr, 64)
	pcs = pcs[:runtime.Callers(1, pcs)]
	frames := runtime.CallersFrames(pcs)
	for {
		frame, more := frames.Next()
		// Func is nil for an inlined call: what is left is the function that holds the address and a line of it.
		if frame.Func != nil {
			fmt.Printf("%x %x %s %s:%d\n", frame.Entry, frame.PC, frame.Function, frame.File, frame.Line)
		}
		if !more {
			return
		}
	}
}

// generic calls outer from a closure: the runtime prints it as main.generic[...].func1.
//
//go:noinline
func generic[T any](depth int, _ T) {
	func() {
		defer fmt.Print()
		outer(depth)
	}()
}

func main() { generic(3, struct{ name string }{}) }
