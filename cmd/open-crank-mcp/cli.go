package main

import (
	"context"
	"encoding/json"
	"fmt"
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
	switch args[0] {
	case "api":
		return runAPICLI(args[1:])
	case "events":
		return runEventsCLI(args[1:])
	case "cache":
		return runCacheCLI(args[1:])
	default:
		return fmt.Errorf("unknown subcommand %q (want: api, events, cache)", args[0])
	}
}

func isHelpArg(s string) bool {
	return s == "-h" || s == "--help" || s == "help"
}

func runAPICLI(args []string) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Println("usage: open-crank-mcp api <list|describe <name>|call <method> [json-params]>")
		return nil
	}

	switch args[0] {
	case "describe":
		if len(args) < 2 || isHelpArg(args[1]) {
			fmt.Println("usage: open-crank-mcp api describe <method-or-event>")
			return nil
		}
	case "call":
		if len(args) < 2 || isHelpArg(args[1]) {
			fmt.Println("usage: open-crank-mcp api call <method> [json-params]")
			return nil
		}
	case "list":
		// handled below
	default:
		return fmt.Errorf("unknown api subcommand %q (want: list, describe, call)", args[0])
	}

	client, err := daemon.EnsureRunning("")
	if err != nil {
		return err
	}
	defer client.Close()

	ctx := context.Background()
	switch args[0] {
	case "list":
		var doc block.HelpDoc
		if err := client.Call(ctx, "help.all", nil, &doc); err != nil {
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

	case "describe":
		if len(args) < 2 {
			return fmt.Errorf("usage: open-crank-mcp api describe <method-or-event>")
		}
		target := args[1]
		var doc block.HelpDoc
		if err := client.Call(ctx, "help.all", nil, &doc); err != nil {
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

	case "call":
		if len(args) < 2 {
			return fmt.Errorf("usage: open-crank-mcp api call <method> [json-params]")
		}
		method := args[1]
		var params json.RawMessage
		if len(args) >= 3 {
			params = json.RawMessage(args[2])
			if !json.Valid(params) {
				return fmt.Errorf("invalid JSON params: %s", args[2])
			}
		}
		raw, err := client.CallRaw(ctx, method, params)
		if err != nil {
			return err
		}
		var v any
		if len(raw) > 0 && json.Unmarshal(raw, &v) == nil {
			return printPrettyJSON(v)
		}
		fmt.Println("{}")
		return nil

	default:
		return fmt.Errorf("unknown api subcommand %q (want: list, describe, call)", args[0])
	}
}

func runEventsCLI(args []string) error {
	asJSON := false
	blockID := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help":
			fmt.Println("usage: open-crank-mcp events [--json] [-b <block_id>]")
			return nil
		case "--json":
			asJSON = true
		case "-b", "--block":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires a block_id", args[i])
			}
			i++
			blockID = args[i]
		default:
			return fmt.Errorf("unknown events flag %q", args[i])
		}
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

	if asJSON {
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
			if asJSON {
				b, _ := json.Marshal(ev)
				fmt.Println(string(b))
			} else {
				payload, _ := json.Marshal(ev.Payload)
				fmt.Printf("[seq=%d] %s %s.%s %s\n", ev.Seq, ev.BlockID, ev.Creator, ev.Name, string(payload))
			}
		}
	}
}

func runCacheCLI(args []string) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Println("usage: open-crank-mcp cache <list|clean [--all]>")
		return nil
	}
	switch args[0] {
	case "list":
		entries, err := stage.List("")
		if err != nil {
			return err
		}
		return printPrettyJSON(entries)
	case "clean":
		maxAge := stage.DefaultTTL
		for _, a := range args[1:] {
			if a == "--all" {
				maxAge = 0
			}
		}
		res, err := stage.Clean("", maxAge, time.Time{})
		if err != nil {
			return err
		}
		fmt.Printf("removed %d cache entries (kept %d)\n", len(res.Removed), len(res.Kept))
		return nil
	default:
		return fmt.Errorf("unknown cache subcommand %q (want: list, clean)", args[0])
	}
}

func printPrettyJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}
