package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	opencrank "github.com/NickSpaghetti/open-crank-mcp"
	"github.com/NickSpaghetti/open-crank-mcp/internal/block"
	"github.com/NickSpaghetti/open-crank-mcp/internal/daemon"
	"github.com/NickSpaghetti/open-crank-mcp/internal/sdk"
	"github.com/NickSpaghetti/open-crank-mcp/internal/stage"
)

type cliCommand struct {
	name    string
	usage   string
	summary string
	run     func(args []string) error
}

var (
	topCommands   []cliCommand
	apiCommands   []cliCommand
	cacheCommands []cliCommand
)

func init() {
	apiCommands = []cliCommand{
		{
			name:    "list",
			usage:   "list",
			summary: "List all server methods, block methods, and events",
			run:     runAPIList,
		},
		{
			name:    "describe",
			usage:   "describe <method-or-event>",
			summary: "Print JSON Schema for a method or event",
			run:     runAPIDescribe,
		},
		{
			name:    "call",
			usage:   "call <method> [json-params]",
			summary: "Invoke a method on the daemon",
			run:     runAPICall,
		},
	}

	cacheCommands = []cliCommand{
		{
			name:    "list",
			usage:   "list",
			summary: "List staged build cache entries",
			run:     runCacheList,
		},
		{
			name:    "clean",
			usage:   "clean [--all]",
			summary: "Prune staged cache entries older than 7 days (or all with --all)",
			run:     runCacheClean,
		},
	}

	topCommands = []cliCommand{
		{
			name:    "api",
			usage:   "api <list|describe|call> ...",
			summary: "Discover and invoke daemon methods",
			run:     func(args []string) error { return dispatchSubcommands("open-crank-mcp api", apiCommands, args) },
		},
		{
			name:    "events",
			usage:   "events [--json] [-b id]",
			summary: "Stream live seq-ordered server and block events",
			run:     runEventsCLI,
		},
		{
			name:    "cache",
			usage:   "cache <list|clean [--all]>",
			summary: "Inspect or prune staged build cache",
			run:     func(args []string) error { return dispatchSubcommands("open-crank-mcp cache", cacheCommands, args) },
		},
	}
}

func runDaemon(idleTimeout time.Duration, eventMode string) error {
	paths, sdkErr := sdk.Resolve(sdk.OSEnv())
	if sdkErr != nil {
		fmt.Fprintf(os.Stderr, "open-crank-mcp daemon: %v\n", sdkErr)
	}

	mode := block.EventMode(eventMode)
	if mode == "" {
		mode = block.EventModeAck
	}
	mgr := block.NewManager(block.ManagerOptions{
		SDK:       paths,
		SDKErr:    sdkErr,
		HarnessFS: opencrank.HarnessFS,
		EventMode: mode,
	})

	srv, err := daemon.NewServer(daemon.ServerOptions{
		Manager:     mgr,
		Version:     version,
		IdleTimeout: idleTimeout,
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Fprintf(os.Stderr, "open-crank-mcp daemon listening on %s\n", srv.SocketPath())
	return srv.Serve(ctx)
}

func runCLI(args []string) error {
	return dispatchSubcommands("open-crank-mcp", topCommands, args)
}

func isHelpArg(s string) bool {
	return s == "-h" || s == "--help" || s == "help"
}

func printSubcommandUsage(w io.Writer, prefix string, cmds []cliCommand) {
	fmt.Fprintf(w, "Usage:\n")
	for _, c := range cmds {
		fmt.Fprintf(w, "  %s %-26s %s\n", prefix, c.usage, c.summary)
	}
}

func dispatchSubcommands(prefix string, cmds []cliCommand, args []string) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		printSubcommandUsage(os.Stdout, prefix, cmds)
		return nil
	}
	for _, c := range cmds {
		if c.name == args[0] {
			return c.run(args[1:])
		}
	}
	names := make([]string, len(cmds))
	for i, c := range cmds {
		names[i] = c.name
	}
	return fmt.Errorf("unknown subcommand %q (want: %s)", args[0], strings.Join(names, ", "))
}

func runAPIList(args []string) error {
	if len(args) > 0 && isHelpArg(args[0]) {
		fmt.Println("usage: open-crank-mcp api list")
		return nil
	}
	client, err := daemon.EnsureRunning("")
	if err != nil {
		return err
	}
	defer client.Close()

	var doc block.HelpDoc
	if err := client.Call(context.Background(), "help.all", nil, &doc); err != nil {
		return err
	}
	fmt.Println("SERVER METHODS:")
	for _, m := range doc.Methods {
		fmt.Printf("  %-20s %s\n", m.Name, m.Description)
	}
	for _, bt := range doc.BlockTypes {
		fmt.Printf("\nBLOCK METHODS (%s):\n", bt.Creator)
		for _, m := range bt.Methods {
			fmt.Printf("  %-20s %s\n", m.Name, m.Description)
		}
		fmt.Printf("\nINBOUND EVENTS (%s):\n", bt.Creator)
		for _, e := range bt.InboundEvents {
			fmt.Printf("  %-20s %s\n", e.Name, e.Description)
		}
		fmt.Printf("\nOUTBOUND EVENTS (%s):\n", bt.Creator)
		for _, e := range bt.OutboundEvents {
			fmt.Printf("  %-20s %s\n", e.Name, e.Description)
		}
	}
	return nil
}

func runAPIDescribe(args []string) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Println("usage: open-crank-mcp api describe <method-or-event>")
		return nil
	}
	client, err := daemon.EnsureRunning("")
	if err != nil {
		return err
	}
	defer client.Close()

	target := args[0]
	var doc block.HelpDoc
	if err := client.Call(context.Background(), "help.all", nil, &doc); err != nil {
		return err
	}
	for _, m := range doc.Methods {
		if m.Name == target {
			return printPrettyJSON(m)
		}
	}
	for _, bt := range doc.BlockTypes {
		short := strings.TrimPrefix(target, bt.Creator+".")
		for _, m := range bt.Methods {
			if m.Name == short {
				return printPrettyJSON(m)
			}
		}
		for _, e := range bt.InboundEvents {
			if e.Name == short {
				return printPrettyJSON(e)
			}
		}
		for _, e := range bt.OutboundEvents {
			if e.Name == short {
				return printPrettyJSON(e)
			}
		}
	}
	return fmt.Errorf("no method or event named %q", target)
}

func runAPICall(args []string) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Println("usage: open-crank-mcp api call <method> [json-params]")
		return nil
	}
	client, err := daemon.EnsureRunning("")
	if err != nil {
		return err
	}
	defer client.Close()

	method := args[0]
	var params json.RawMessage
	if len(args) >= 2 {
		params = json.RawMessage(args[1])
		if !json.Valid(params) {
			return fmt.Errorf("invalid JSON params: %s", args[1])
		}
	}
	raw, err := client.CallRaw(context.Background(), method, params)
	if err != nil {
		return err
	}
	var v any
	if len(raw) > 0 && json.Unmarshal(raw, &v) == nil {
		return printPrettyJSON(v)
	}
	fmt.Println("{}")
	return nil
}

func runEventsCLI(args []string) error {
	fs := flag.NewFlagSet("open-crank-mcp events", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output events as newline-delimited JSON")
	var blockID string
	fs.StringVar(&blockID, "b", "", "filter events to a single block_id")
	fs.StringVar(&blockID, "block", "", "filter events to a single block_id")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	client, err := daemon.EnsureRunning("")
	if err != nil {
		return err
	}
	defer client.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	subRes, events, err := client.Subscribe(ctx, blockID)
	if err != nil {
		return err
	}

	if *asJSON {
		b, _ := json.Marshal(map[string]any{"type": "snapshot", "seq": subRes.Seq, "blocks": subRes.Blocks})
		fmt.Println(string(b))
	} else {
		fmt.Printf("subscribed (seq=%d, blocks=%d)\n", subRes.Seq, len(subRes.Blocks))
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-events:
			if !ok {
				return nil
			}
			if ev.Seq <= subRes.Seq {
				continue
			}
			if *asJSON {
				b, _ := json.Marshal(ev)
				fmt.Println(string(b))
			} else {
				payload, _ := json.Marshal(ev.Payload)
				fmt.Printf("[seq=%d] %s %s.%s %s\n", ev.Seq, ev.BlockID, ev.Creator, ev.Name, string(payload))
			}
		}
	}
}

func runCacheList(args []string) error {
	if len(args) > 0 && isHelpArg(args[0]) {
		fmt.Println("usage: open-crank-mcp cache list")
		return nil
	}
	entries, err := stage.List("")
	if err != nil {
		return err
	}
	return printPrettyJSON(entries)
}

func runCacheClean(args []string) error {
	fs := flag.NewFlagSet("open-crank-mcp cache clean", flag.ContinueOnError)
	cleanAll := fs.Bool("all", false, "remove all staged cache entries instead of only entries older than 7 days")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	maxAge := stage.DefaultTTL
	if *cleanAll {
		maxAge = 0
	}
	res, err := stage.Clean("", maxAge, time.Time{})
	if err != nil {
		return err
	}
	fmt.Printf("removed %d cache entries (kept %d)\n", len(res.Removed), len(res.Kept))
	return nil
}

func printPrettyJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}
