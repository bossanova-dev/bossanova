// Command mcp serves the bossanova MCP server. With no --http address it runs
// over stdio (the mode an MCP host spawns); with --http it runs as a persistent
// Streamable HTTP daemon (the mode launchd starts).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/recurser/bossalib/contract/daemon/socketauth"
	"github.com/recurser/bossalib/kit/bossmcp"
	"github.com/recurser/bossalib/kit/buildinfo"
	"github.com/recurser/bossanova-mcp/api/serve"
	"github.com/recurser/bossanova-mcp/internal/adapter/socketbackend"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "mcp:", err)
		os.Exit(1)
	}
}

// parseOnly turns a comma-separated --only value into bossmcp.Options.Only.
//
// It returns nil — "register every tool" — when the value names nothing, rather
// than the empty map, which bossmcp reads as "register NO tools". The two are
// one character apart on a command line (`--only ""`, a trailing comma, a shell
// variable that expanded to nothing) and the empty-map reading would strand an
// unattended run with a server advertising zero tools, which looks identical to
// a broken backend. Serving the full surface is the safe misread; serving none
// is not. A caller that genuinely wants no tools omits the server instead.
func parseOnly(v string) map[string]bool {
	var only map[string]bool
	for _, name := range strings.Split(v, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if only == nil {
			only = map[string]bool{}
		}
		only[name] = true
	}
	return only
}

func run(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	httpAddr := fs.String("http", "", "Serve Streamable HTTP on this address (e.g. 127.0.0.1:8765); empty runs over stdio")
	readOnly := fs.Bool("read-only", false, "Register only read-only tools")
	only := fs.String("only", "", "Comma-separated tool names to register (e.g. get_session,list_notes); empty registers every tool")
	socketPath := fs.String("socket", "", "Path to the bossd Unix socket (defaults to the configured socket path)")
	showVersion := fs.Bool("version", false, "Print build info and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}

	// --version prints the on-disk binary's build metadata without starting the
	// server, so `boss mcp status` can compare it against the running service.
	if *showVersion {
		fmt.Println(buildinfo.String())
		return nil
	}

	resolvedSocket := *socketPath
	if resolvedSocket == "" {
		p, err := socketbackend.DefaultSocketPath()
		if err != nil {
			return fmt.Errorf("resolve socket path: %w", err)
		}
		resolvedSocket = p
	}

	backend, err := socketbackend.New(resolvedSocket)
	if err != nil {
		return fmt.Errorf("create backend: %w", err)
	}

	opts := bossmcp.Options{ReadOnly: *readOnly, Only: parseOnly(*only)}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *httpAddr == "" {
		// Only a stdio server belongs to one chat, so only it has a caller.
		opts.CreatorSessionID = os.Getenv("BOSS_SESSION_ID")
		return serve.Stdio(ctx, backend, opts)
	}
	// The HTTP flavor is a persistent listener, so it requires a bearer token
	// that lives next to the daemon socket (`boss mcp token` prints it). Stdio
	// mode has no listener and needs none.
	token, err := socketauth.LoadOrCreateHTTPToken(resolvedSocket)
	if err != nil {
		return fmt.Errorf("load MCP HTTP token: %w", err)
	}
	return serve.HTTP(ctx, *httpAddr, backend, opts, serve.HTTPOptions{Token: token})
}
