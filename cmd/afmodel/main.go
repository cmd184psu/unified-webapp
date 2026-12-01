// afmodel is a stand-in for a model server, used to test agentflow's own
// mechanics without depending on a real model.
//
//	afmodel record -listen :11435 -upstream http://ollama:11434 -dir /tmp/afm
//	afmodel replay -listen :11435 -dir /tmp/afm [-script name]
//
// record is a transparent proxy that saves every exchange. replay serves the
// saved exchanges back (see replay.go). It speaks the OpenAI-compatible
// chat-completions protocol that agentflow's ollama backend uses.
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: afmodel record|replay [flags]")
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	listen := fs.String("listen", ":11435", "address to listen on")
	dir := fs.String("dir", "/tmp/afm", "directory holding the recording")
	upstream := fs.String("upstream", "", "record: real model server URL")
	script := fs.String("script", "", "replay: scenario script (JSON) overriding the recording")
	_ = fs.Parse(args)
	var err error
	switch cmd {
	case "record":
		err = record(*listen, *upstream, *dir)
	case "replay":
		err = replay(*listen, *dir, *script)
	default:
		err = fmt.Errorf("unknown mode %q", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "afmodel:", err)
		os.Exit(1)
	}
}
