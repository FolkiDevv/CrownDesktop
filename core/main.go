package main

import (
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"runtime"
	runtimeDebug "runtime/debug"
	"runtime/metrics"
	"runtime/pprof"
	"syscall"
	"time"

	"github.com/xtls/xray-core/core"

	crownapi "ThroneCore/crown/api"
	"ThroneCore/crown/telemetry"
	crownupdate "ThroneCore/crown/update"
	"ThroneCore/internal/boxmain"
	"ThroneCore/internal/capcheck"
	"ThroneCore/internal/elevation"
	"ThroneCore/internal/guard"
	"ThroneCore/internal/ipc"
	"ThroneCore/internal/parentcheck"
	"ThroneCore/internal/rpc"
	"ThroneCore/internal/sysdns"

	C "github.com/sagernet/sing-box/constant"

	_ "ThroneCore/internal/distro/all"
)

const (
	// memoryPanicThreshold stays under memoryLimit: that much live under the soft limit means the GC is thrashing.
	memoryLimit           = 2 * 1024 * 1024 * 1024
	memoryPanicThreshold  = 1536 * 1024 * 1024
	memoryCheckInterval   = 2 * time.Second
	memoryForcedGCBackoff = 30 * time.Second
)

// Not HeapAlloc: it counts unswept garbage and sawtooths up to the GC target, so a bare threshold on it fires on a healthy heap.
func liveHeap() uint64 {
	sample := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(sample)
	return sample[0].Value.Uint64()
}

func watchMemory() {
	for {
		time.Sleep(memoryCheckInterval)

		if liveHeap() < memoryPanicThreshold {
			continue
		}

		// The metric is only as fresh as the last cycle, which during a burst can mark short-lived objects live.
		runtimeDebug.FreeOSMemory()
		live := liveHeap()
		if live < memoryPanicThreshold {
			// FreeOSMemory is stop-the-world; do not repeat it every tick while a busy core sits near the threshold.
			time.Sleep(memoryForcedGCBackoff)
			continue
		}

		log.Printf("memory watchdog: %d MiB live after a forced GC, %d goroutines",
			live>>20, runtime.NumGoroutine())
		if path, err := writeHeapProfile(); err != nil {
			log.Printf("memory watchdog: could not write heap profile: %v", err)
		} else {
			log.Printf("memory watchdog: heap profile written to %s", path)
		}
		panic(fmt.Sprintf("Live heap reached %d MiB after a forced GC, this is not normal", live>>20))
	}
}

func writeHeapProfile() (string, error) {
	// Core runs privileged: a guessable clock-derived name lets a planted symlink turn this into a root-owned write anywhere.
	f, err := os.CreateTemp("", "throne-core-heap-*.pprof")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err = pprof.WriteHeapProfile(f); err != nil {
		return "", err
	}
	return f.Name(), f.Sync()
}

// The deadline includes a Start holding lifecycleMu, a stuck box close and even a blocked log write.
func exitCore(reason ...any) {
	if runtime.GOOS == "linux" {
		time.AfterFunc(5*time.Second, func() { os.Exit(1) })
		<-rpc.StopForExit()
	} else {
		sysdns.ReleaseForExit()
	}
	log.Fatalln(reason...)
}

func watchParent(pid int, name string) {
	parent, err := os.FindProcess(pid)
	if err != nil {
		if runtime.GOOS == "linux" {
			exitCore("find "+name+":", err)
		}
		log.Fatalln("find "+name+":", err)
	}
	if runtime.GOOS == "windows" {
		state, err := parent.Wait()
		log.Fatalln(name+" exited:", state, err)
	} else {
		for {
			time.Sleep(time.Second * 10)
			err = parent.Signal(syscall.Signal(0))
			if err != nil {
				exitCore(name+" exited:", err)
			}
		}
	}
}

// Logout and shutdown end the core with SIGTERM, whose default action would leave the system DNS on a listener that is gone.
func releaseOnSignal() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	received := <-signals
	sysdns.ReleaseForExit()
	log.Fatalln("received", received)
}

// attached is set in the elevated child of a Windows stub, which already holds Throne's pipe and has no parentcheck parent.
func RunCore(attached *elevation.Attached) {
	socketName := os.Getenv("THRONE_CORE_SOCKET")
	if socketName == "" {
		log.Fatal("THRONE_CORE_SOCKET not set")
	}
	debug := os.Getenv("THRONE_CORE_DEBUG") == "1"

	if attached == nil {
		parentcheck.CheckParentProcess()
	}
	if err := guard.ApplyIdentity(); err != nil {
		fmt.Fprintf(os.Stderr, "kill switch: cannot adopt the guard group: %v\n", err)
		os.Exit(guard.IdentityExitCode)
	}
	guard.CleanupStale()
	sysdns.RestoreStale()
	if runtime.GOOS == "darwin" {
		go releaseOnSignal()
	} else if runtime.GOOS == "linux" {
		// Register synchronously before Serve can accept a Start.
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, syscall.SIGTERM)
		go func() { exitCore("received", <-signals) }()
	}

	go watchParent(parentcheck.ParentPID, "parent")
	if attached != nil {
		go watchParent(attached.StubPID, "stub")
	}

	boxmain.DisableColor()

	var conn net.Conn
	if attached != nil {
		conn = attached.Conn
	} else {
		var err error
		for i := 0; i < 10; i++ {
			conn, err = ipc.ConnectIPC(socketName, parentcheck.ParentPID)
			if err == nil {
				break
			}
			log.Printf("IPC connect attempt %d/10 failed: %v", i+1, err)
			time.Sleep(500 * time.Millisecond)
		}
		if err != nil {
			log.Fatalf("failed to connect to GUI socket after 10 attempts: %v", err)
		}
	}

	fmt.Println("Core Has Successfully Connected to Crown!")
	// Crown: the check configuration lives in the client's data directory and refreshes in the background.
	crownapi.Setup(os.Getenv("XRAY_LOCATION_ASSET"))
	// Crown: the telemetry build values; the state lives in the client (CrownTelemetryExportState).
	telemetry.Setup()
	rpc.Serve(conn, debug)
	exitCore("IPC connection dropped, exiting")
}

func printVersions() {
	fmt.Println("sing-box:", C.Version)
	fmt.Println("Xray-core:", core.Version())
	fmt.Println("Go:", runtime.Version())
}

func runCore(attached *elevation.Attached) {
	defer func() {
		if err := recover(); err != nil {
			// The exit code is all the GUI has to tell a panic from a clean stop.
			fmt.Fprintf(os.Stderr, "Core panicked: %v\n%s\n", err, runtimeDebug.Stack())
			os.Exit(2)
		}
	}()
	printVersions()
	fmt.Println()
	runtimeDebug.SetMemoryLimit(memoryLimit)
	go watchMemory()

	RunCore(attached)
}

func runAttached(attached elevation.Attached) {
	if attached.Mode == elevation.ModeGuard {
		guard.PermitExecutable(attached.Core)
		guard.Run(attached.GuiPID, attached.StubPID)
	}
	runCore(&attached)
}

func main() {
	// Before anything prints: stdout is the guard's protocol channel and the --check line.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--attach":
			elevation.RunAttach(os.Args[2:], runAttached)
		case "--guard":
			parentcheck.CheckParentProcess()
			if elevation.Requested() {
				elevation.RunStub(elevation.ModeGuard)
			}
			guard.Run(parentcheck.ParentPID)
		case "--check":
			parentcheck.CheckParentProcess()
			if err := capcheck.Print(os.Stdout); err != nil {
				fmt.Fprintf(os.Stderr, "check: %v\n", err)
				os.Exit(1)
			}
			os.Exit(0)
		case "--restore-dns":
			parentcheck.CheckParentProcess()
			sysdns.RestoreStale()
			os.Exit(0)
		case "--version":
			printVersions()
			os.Exit(0)
		case "--crown-update-install":
			// Crown on Linux and macOS: an unprivileged copy of the core puts a verified release over the installation.
			os.Exit(crownupdate.RunInstall(os.Args[2:], os.Stderr))
		case "--crown-update-recover":
			// Crown on Linux and macOS, at start: the same copy finishes or rolls back an update that was cut short.
			os.Exit(crownupdate.RunRecover(os.Args[2:], os.Stderr))
		}
	}

	// The stub prints nothing: stdout belongs to the elevated child.
	if elevation.Requested() {
		parentcheck.CheckParentProcess()
		elevation.RunStub(elevation.ModeCore)
	}
	runCore(nil)
}
