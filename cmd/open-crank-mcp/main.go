package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	opencrank "github.com/NickSpaghetti/open-crank-mcp"
	"github.com/NickSpaghetti/open-crank-mcp/internal/block"
	"github.com/NickSpaghetti/open-crank-mcp/internal/clientconfig"
	"github.com/NickSpaghetti/open-crank-mcp/internal/daemon"
	"github.com/NickSpaghetti/open-crank-mcp/internal/doctor"
	"github.com/NickSpaghetti/open-crank-mcp/internal/httpserver"
	"github.com/NickSpaghetti/open-crank-mcp/internal/sdk"
	"github.com/NickSpaghetti/open-crank-mcp/internal/stage"
	"github.com/NickSpaghetti/open-crank-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")

	runDoctor := flag.Bool("doctor", false,
		"check the environment and print a report, then exit")
	// OpenCode's v1 plugin API has no config or MCP hook, so users paste this block.
	printConfig := flag.String("print-config", "",
		"print the MCP config block for a client ("+strings.Join(clientconfig.Clients(), ", ")+
			") and exit")
	doctorLaunch := flag.Bool("doctor-launch", false,
		"with -doctor, also start the Simulator to see whether it stays up. "+
			"Off by default because it puts a window on your desktop.")

	httpAddr := flag.String("http", "", "serve over Streamable HTTP on this loopback address "+
		"(e.g. 127.0.0.1:8237) instead of stdio. For contract testing; MCP clients use stdio.")
	cacheClean := flag.Bool("cache-clean", false,
		"prune staged build cache entries older than 7 days (from meta.json) and exit")
	cacheCleanAll := flag.Bool("cache-clean-all", false,
		"remove all staged build cache entries and exit")
	daemonMode := flag.Bool("daemon", false,
		"run as the persistent open-crank block daemon listening on the local IPC socket")
	daemonIdle := flag.Duration("daemon-idle", 0,
		"with -daemon, exit after this duration with zero clients and zero blocks (0 disables)")
	eventMode := flag.String("event-mode", "ack",
		"with -daemon, inbound block.event delivery mode: ack or queued")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage:\n")
		fmt.Fprintf(os.Stderr, "  open-crank-mcp [flags]                    Run as MCP server (stdio by default, auto-starts daemon)\n")
		fmt.Fprintf(os.Stderr, "  open-crank-mcp api list                   List all server methods, block methods, and events\n")
		fmt.Fprintf(os.Stderr, "  open-crank-mcp api describe <name>        Print JSON Schema for a method or event\n")
		fmt.Fprintf(os.Stderr, "  open-crank-mcp api call <method> [json]   Invoke a method on the daemon\n")
		fmt.Fprintf(os.Stderr, "  open-crank-mcp events [--json] [-b id]    Stream live seq-ordered server and block events\n")
		fmt.Fprintf(os.Stderr, "  open-crank-mcp cache <list|clean [--all]> Inspect or prune staged build cache\n\n")
		fmt.Fprintf(os.Stderr, "Flags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	if *daemonMode {
		if err := runDaemon(*daemonIdle, *eventMode); err != nil {
			fmt.Fprintf(os.Stderr, "open-crank-mcp daemon: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if flag.NArg() > 0 {
		if err := runCLI(flag.Args()); err != nil {
			fmt.Fprintf(os.Stderr, "open-crank-mcp: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *cacheClean || *cacheCleanAll {
		maxAge := stage.DefaultTTL
		if *cacheCleanAll {
			maxAge = 0
		}
		res, err := stage.Clean("", maxAge, time.Time{})
		if err != nil {
			fmt.Fprintf(os.Stderr, "open-crank-mcp: cache clean: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("removed %d cache entries (kept %d)\n", len(res.Removed), len(res.Kept))
		return
	}

	if *doctorLaunch && !*runDoctor {
		fmt.Fprintln(os.Stderr, "open-crank-mcp: -doctor-launch does nothing without -doctor")
		os.Exit(1)
	}

	if *printConfig != "" {
		if err := emitClientConfig(*printConfig); err != nil {
			fmt.Fprintf(os.Stderr, "open-crank-mcp: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *runDoctor {
		// Exits 0 even on problems: no SDK is the normal state right after install.
		fmt.Print(doctor.Gather(
			sdk.OSEnv(), runtime.GOOS, version,
			doctor.Options{Launch: *doctorLaunch},
		))
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	server := mcp.NewServer(&mcp.Implementation{Name: "open-crank-mcp", Version: version}, &mcp.ServerOptions{
		HasResources: true,
	})

	var backend tools.Backend
	if client, err := daemon.EnsureRunning(""); err == nil {
		defer client.Close()
		backend = client
		tools.BridgeDaemonEvents(ctx, server, client)
	} else {
		fmt.Fprintf(os.Stderr, "open-crank-mcp: daemon unavailable (%v), falling back to in-process block manager\n", err)
		paths, sdkErr := sdk.Resolve(sdk.OSEnv())
		if sdkErr != nil {
			fmt.Fprintf(os.Stderr, "open-crank-mcp: %v\n", sdkErr)
		}
		mgr := block.NewManager(block.ManagerOptions{
			SDK:       paths,
			SDKErr:    sdkErr,
			HarnessFS: opencrank.HarnessFS,
		})
		defer mgr.CloseAll()
		backend = &tools.LocalBackend{Mgr: mgr}
	}

	tools.RegisterBlockMCP(server, tools.NewBlockAdapter(backend))

	if *httpAddr != "" {
		if err := httpserver.CheckLoopback(*httpAddr); err != nil {
			fmt.Fprintf(os.Stderr, "open-crank-mcp: -http %v\n", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "open-crank-mcp: serving MCP over Streamable HTTP on http://%s\n", *httpAddr)
		if err := httpserver.Serve(ctx, server, *httpAddr); err != nil {
			log.Printf("http server failed: %v", err)
			os.Exit(1)
		}
		return
	}

	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil {
		log.Printf("server failed: %v", err)
		os.Exit(1)
	}
}

// emitClientConfig writes one client's MCP config block to stdout, naming this
// binary by its symlink-resolved absolute path so it needn't be on PATH.
func emitClientConfig(client string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locating this binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}

	out, err := clientconfig.Render(client, []string{exe})
	if err != nil {
		return err
	}
	fmt.Print(out)
	return nil
}
