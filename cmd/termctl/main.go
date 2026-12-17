// Command termctl is the CLI for a running termd: it creates, lists, attaches
// to, captures, sends input to, and kills terminal sessions over the unix
// socket termd listens on.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"cmd184psu/unified-webapp/internal/termsvc/client"

	"golang.org/x/term"
)

const defaultSocket = "/tmp/termd.sock"

// termctl holds the per-invocation state.
type termctl struct {
	socket string
	in     io.Reader
	out    io.Writer
	err    io.Writer
}

func socketFromEnv() string {
	return resolveSocket(os.Getenv("TERMD_SOCKET"), func(p string) bool { _, err := os.Stat(p); return err == nil })
}

func main() {
	c := &termctl{in: os.Stdin, out: os.Stdout, err: os.Stderr, socket: socketFromEnv()}
	if err := c.run(os.Args[1:]); err != nil {
		fmt.Fprintln(c.err, "termctl:", err)
		os.Exit(1)
	}
}

// run executes one command line and returns an error, empty on success.
func (c *termctl) run(args []string) error {
	fs := flag.NewFlagSet("termctl", flag.ContinueOnError)
	fs.SetOutput(c.err)
	socketFlag := fs.String("socket", c.socket, "termd unix socket path")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	c.socket = *socketFlag
	rest := fs.Args()
	if len(rest) == 0 {
		fmt.Fprintln(c.out, usageText)
		return nil
	}
	cmd := rest[0]
	cmdArgs := rest[1:]
	switch cmd {
	case "list":
		return c.cmdList(cmdArgs)
	case "new":
		return c.cmdNew(cmdArgs)
	case "attach":
		return c.cmdAttach(cmdArgs)
	case "capture":
		return c.cmdCapture(cmdArgs)
	case "send":
		return c.cmdSend(cmdArgs)
	case "keys":
		return c.cmdKeys(cmdArgs)
	case "kill":
		return c.cmdKill(cmdArgs)
	case "status":
		return c.cmdStatus(cmdArgs)
	case "urls":
		return c.cmdUrls(cmdArgs)
	case "help", "-h", "--help":
		fmt.Fprintln(c.out, usageText)
		return nil
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
}

const usageText = `termctl - control a running termd.

Commands:
  termctl list [prefix]
  termctl new NAME [-d DIR] -- CMD ARGS
  termctl attach NAME
  termctl capture NAME [-n LINES]
  termctl send NAME TEXT
  termctl keys NAME KEY...
  termctl kill NAME
  termctl status [NAME]
  termctl urls NAME

Global flags:
  -socket  termd unix socket path (default: $TERMD_SOCKET, else the installed
           /opt/unified-webapp/data/termsvc/termd.sock, else /tmp/termd.sock)`

// sessionState renders a dead flag as a short word.
func sessionState(dead bool) string {
	if dead {
		return "dead"
	}
	return "alive"
}

// terminalFile returns c.in as an *os.File when it is a terminal, else nil.
func (c *termctl) terminalFile() *os.File {
	f, ok := c.in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return nil
	}
	return f
}

func (c *termctl) cmdList(args []string) error {
	prefix := ""
	if len(args) > 0 {
		prefix = args[0]
	}
	cl, err := client.Dial(c.socket)
	if err != nil {
		return err
	}
	defer cl.Close()
	names, err := cl.List(context.Background(), prefix)
	if err != nil {
		return err
	}
	for _, n := range names {
		dead, err := cl.Dead(context.Background(), n)
		if err != nil {
			return err
		}
		fmt.Fprintf(c.out, "%s\t%s\n", n, sessionState(dead))
	}
	return nil
}

func (c *termctl) cmdNew(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: termctl new NAME [-d DIR] -- CMD ARGS")
	}
	// Split off the command at "--".
	left := args
	var cmdArgs []string
	for i, a := range args {
		if a == "--" {
			left = args[:i]
			cmdArgs = args[i+1:]
			break
		}
	}
	// Parse NAME and -d from left, tolerating flags before or after NAME.
	name := ""
	dir := ""
	i := 0
	for i < len(left) {
		switch left[i] {
		case "-d":
			if i+1 >= len(left) {
				return fmt.Errorf("missing value for %s", left[i])
			}
			dir = left[i+1]
			i += 2
		default:
			if name == "" {
				name = left[i]
				i++
			} else {
				return fmt.Errorf("unexpected argument %q", left[i])
			}
		}
	}
	if name == "" {
		return fmt.Errorf("NAME is required")
	}
	if len(cmdArgs) == 0 {
		return fmt.Errorf("CMD is required after --")
	}
	cl, err := client.Dial(c.socket)
	if err != nil {
		return err
	}
	defer cl.Close()
	// Inherit the caller's environment so the session behaves like the caller's shell.
	spec := client.Spec{Name: name, Dir: dir, Argv: cmdArgs, Env: os.Environ()}
	if err := cl.Create(context.Background(), spec); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "created %s\n", name)
	return nil
}

func (c *termctl) cmdCapture(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: termctl capture NAME [-n LINES]")
	}
	name := args[0]
	rest := args[1:]
	fs := flag.NewFlagSet("capture", flag.ContinueOnError)
	fs.SetOutput(c.err)
	n := fs.Int("n", 0, "scrollback lines")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if len(fs.Args()) > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Args()[0])
	}
	cl, err := client.Dial(c.socket)
	if err != nil {
		return err
	}
	defer cl.Close()
	screen, err := cl.Capture(context.Background(), name, *n)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(c.out, screen); err != nil {
		return err
	}
	return nil
}

func (c *termctl) cmdSend(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: termctl send NAME TEXT")
	}
	name := args[0]
	text := strings.Join(args[1:], " ")
	cl, err := client.Dial(c.socket)
	if err != nil {
		return err
	}
	defer cl.Close()
	return cl.SendText(context.Background(), name, text)
}

func (c *termctl) cmdKeys(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: termctl keys NAME KEY...")
	}
	name := args[0]
	keys := args[1:]
	cl, err := client.Dial(c.socket)
	if err != nil {
		return err
	}
	defer cl.Close()
	return cl.SendKeys(context.Background(), name, keys)
}

func (c *termctl) cmdKill(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: termctl kill NAME")
	}
	name := args[0]
	cl, err := client.Dial(c.socket)
	if err != nil {
		return err
	}
	defer cl.Close()
	if err := cl.Kill(context.Background(), name); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "killed %s\n", name)
	return nil
}

func (c *termctl) cmdStatus(args []string) error {
	cl, err := client.Dial(c.socket)
	if err != nil {
		return err
	}
	defer cl.Close()
	if len(args) > 0 {
		name := args[0]
		dead, err := cl.Dead(context.Background(), name)
		if err != nil {
			return err
		}
		fmt.Fprintf(c.out, "%s: %s\n", name, sessionState(dead))
		return nil
	}
	names, err := cl.List(context.Background(), "")
	if err != nil {
		return err
	}
	for _, n := range names {
		dead, err := cl.Dead(context.Background(), n)
		if err != nil {
			return err
		}
		fmt.Fprintf(c.out, "%s\t%s\n", n, sessionState(dead))
	}
	return nil
}

func (c *termctl) cmdUrls(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: termctl urls NAME")
	}
	name := args[0]
	cl, err := client.Dial(c.socket)
	if err != nil {
		return err
	}
	defer cl.Close()
	urls, err := cl.URLs(context.Background(), name)
	if err != nil {
		return err
	}
	for _, u := range urls {
		fmt.Fprintln(c.out, u.URL)
	}
	return nil
}

// forwardStdin copies single bytes from in to conn, detaching on Ctrl-].
func forwardStdin(in io.Reader, conn net.Conn, done chan<- error) {
	buf := make([]byte, 1)
	for {
		n, err := in.Read(buf)
		if n > 0 {
			if buf[0] == 0x1D { // Ctrl-]
				conn.Close()
				done <- nil
				return
			}
			if _, werr := conn.Write(buf[:n]); werr != nil {
				conn.Close()
				done <- werr
				return
			}
		}
		if err != nil {
			conn.Close()
			if err == io.EOF {
				done <- nil
			} else {
				done <- err
			}
			return
		}
	}
}

// copyOutput copies session output to out until conn closes, then signals done.
func copyOutput(out io.Writer, conn io.Reader, done chan<- struct{}) {
	io.Copy(out, conn)
	close(done)
}

func (c *termctl) cmdAttach(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: termctl attach NAME")
	}
	name := args[0]

	cl, err := client.Dial(c.socket)
	if err != nil {
		return err
	}
	// Detach leaves the session running; the control client can close.
	defer cl.Close()

	termFile := c.terminalFile()
	cols, rows := 80, 24
	// Raw mode and size are only relevant for a real terminal.
	var restore func()
	if termFile != nil {
		if w, h, err := term.GetSize(int(termFile.Fd())); err == nil {
			cols, rows = w, h
		}
		fd := int(termFile.Fd())
		if oldState, err := term.MakeRaw(fd); err == nil {
			restore = func() { term.Restore(fd, oldState) }
		}
	}

	conn, err := cl.Attach(context.Background(), name, cols, rows, 0)
	if err != nil {
		return err
	}
	defer conn.Close()

	if restore != nil {
		defer restore()
	}

	// Copy session output to stdout.
	outputDone := make(chan struct{})
	go copyOutput(c.out, conn, outputDone)

	// Forward stdin to session, detaching on Ctrl-].
	stdinDone := make(chan error, 1)
	go forwardStdin(c.in, conn, stdinDone)

	select {
	case err := <-stdinDone:
		<-outputDone
		if err != nil {
			return err
		}
		return nil
	case <-outputDone:
		conn.Close()
		return nil
	}
}

// installedSockets are where the service installs termd's socket; resolveSocket tries them in order.
var installedSockets = []string{"/opt/unified-webapp/data/termsvc/termd.sock"}

// resolveSocket is the socket termctl uses when no -socket flag is given.
func resolveSocket(env string, exists func(string) bool) string {
	if v := strings.TrimSpace(env); v != "" {
		return v
	}
	for _, p := range installedSockets {
		if exists(p) {
			return p
		}
	}
	return defaultSocket
}
