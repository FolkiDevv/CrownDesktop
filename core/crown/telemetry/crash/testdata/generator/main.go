package main

import (
	"fmt"
	"os"
	"reflect"
	"runtime"
	"unsafe"
)

type conn struct{ peer *string }

//go:noinline
func (c *conn) handle() int { return len(*c.peer) }

//go:noinline
func serve(c *conn) int { return c.handle() + 1 }

//go:noinline
func badValue() {
	panic(fmt.Sprintf("dial tcp 203.0.113.7:443 via https://secret.example/sub?token=1 profile 3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b at C:\\Users\\alice\\AppData\\Roaming\\Crown\\config.json ptr 0xc000123456 host vpn.secret.example %s", string(make([]byte, 0))+repeat("x", 400)))
}

func repeat(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}

//go:noinline
func mapWriter(m map[int]int) {
	for i := 0; ; i++ {
		m[i%100] = i
	}
}

func goexitEntry() uintptr {
	ch := make(chan uintptr)
	go func() {
		pcs := make([]uintptr, 64)
		n := runtime.Callers(0, pcs)
		for _, pc := range pcs[:n] {
			if f := runtime.FuncForPC(pc); f != nil && f.Name() == "runtime.goexit" {
				ch <- f.Entry()
				return
			}
		}
		ch <- 0
	}()
	return <-ch
}

func rva(fn any) uintptr { return reflect.ValueOf(fn).Pointer() - base() }

var _ = unsafe.Pointer(nil)

func main() {
	b := base()
	fmt.Printf("goexit_rva=0x%x serve_rva=0x%x handle_rva=0x%x badvalue_rva=0x%x mapwriter_rva=0x%x\n",
		goexitEntry()-b, rva(serve), rva((*conn).handle), rva(badValue), rva(mapWriter))
	os.Stdout.Sync()
	switch os.Args[1] {
	case "nil":
		done := make(chan int)
		go func() { done <- serve(&conn{}) }()
		<-done
	case "value":
		badValue()
	case "fatal":
		m := map[int]int{}
		go mapWriter(m)
		mapWriter(m)
	}
}
