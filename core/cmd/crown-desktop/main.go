// Command crown-desktop is the isolated IPC test package. Build as Crown
// beside CrownUI and a stock ThroneCore. It never opens the Qt profile.
package main

import (
	"flag"
	"io"
	"log"
	"os"

	"ThroneCore/crown/desktop"
)

func main() {
	flags := flag.NewFlagSet("Crown", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	tray := flags.Bool("tray", false, "start hidden")
	quit := flags.Bool("quit", false, "stop owner")
	once := flags.Bool("once", false, "stop after protocol check")
	mode := flags.String("probe", "normal", "UI fault injection")
	if flags.Parse(os.Args[1:]) != nil || flags.NArg() > 1 {
		log.Fatal("invalid arguments")
	}
	action := "SHOW"
	switch {
	case *quit:
		action = "QUIT"
	case flags.NArg() == 1:
		action = flags.Arg(0)
	case *tray:
		action = "TRAY"
	}
	if err := desktop.Run(action, *mode, *once); err != nil {
		log.Print("coordinator stopped: ", err)
		os.Exit(1)
	}
}
