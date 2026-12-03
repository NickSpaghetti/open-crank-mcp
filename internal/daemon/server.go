package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NickSpaghetti/open-crank-mcp/internal/block"
	"github.com/NickSpaghetti/open-crank-mcp/internal/doctor"
	"github.com/NickSpaghetti/open-crank-mcp/internal/sdk"
	"github.com/NickSpaghetti/open-crank-mcp/internal/stage"
)

// Server serves a block.Manager over a Unix domain socket using NDJSON.
type Server struct {
	mgr         *block.Manager
	version     string
	socketPath  string
	idleTimeout time.Duration

	activeConns atomic.Int64
	idleCancel  context.CancelFunc
}

// ServerOptions configures a daemon Server.
type ServerOptions struct {
	Manager     *block.Manager
	Version     string
	SocketPath  string
	IdleTimeout time.Duration // 0 disables auto-exit on idle
}

// NewServer constructs a daemon Server.
func NewServer(opts ServerOptions) (*Server, error) {
	if opts.Manager == nil {
		return nil, errors.New("daemon.NewServer: Manager is required")
	}
	sock := opts.SocketPath
	if sock == "" {
		var err error
		sock, err = DefaultSocketPath()
		if err != nil {
			return nil, err
		}
	}
	return &Server{
		mgr:         opts.Manager,
		version:     opts.Version,
		socketPath:  sock,
		idleTimeout: opts.IdleTimeout,
	}, nil
}

// SocketPath returns the path this server listens on.
func (s *Server) SocketPath() string {
	return s.socketPath
}

// Serve binds the socket and accepts client connections until ctx is cancelled
// or IdleTimeout elapses with zero clients and zero blocks.
func (s *Server) Serve(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(s.socketPath), 0o700); err != nil {
		return fmt.Errorf("creating socket dir: %w", err)
	}

	// If another daemon is already listening on this socket, refuse to clobber it.
	if conn, err := net.DialTimeout("unix", s.socketPath, 200*time.Millisecond); err == nil {
		_ = conn.Close()
		return fmt.Errorf("daemon already listening on %s", s.socketPath)
	}
	_ = os.Remove(s.socketPath)

	listener, err := net.Listen("unix", s.socketPath)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", s.socketPath, err)
	}
	defer func() {
		_ = listener.Close()
		_ = os.Remove(s.socketPath)
	}()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.idleCancel = cancel

	go func() {
		<-runCtx.Done()
		_ = listener.Close()
	}()

	if s.idleTimeout > 0 {
		go s.watchIdle(runCtx, cancel)
	}

	var wg sync.WaitGroup
	for {
		conn, err := listener.Accept()
		if err != nil {
			if runCtx.Err() != nil {
				break
			}
			continue
		}
		s.activeConns.Add(1)
		wg.Add(1)
		go func(c net.Conn) {
			defer wg.Done()
			defer s.activeConns.Add(-1)
			s.serveConn(runCtx, c)
		}(conn)
	}

	wg.Wait()
	s.mgr.CloseAll()
	return nil
}

func (s *Server) watchIdle(ctx context.Context, cancel context.CancelFunc) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	var idleSince time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.activeConns.Load() == 0 && len(s.mgr.ListBlocks()) == 0 {
				if idleSince.IsZero() {
					idleSince = time.Now()
				} else if time.Since(idleSince) >= s.idleTimeout {
					cancel()
					return
				}
			} else {
				idleSince = time.Time{}
			}
		}
	}
}

type connWriter struct {
	mu   sync.Mutex
	conn net.Conn
}

func (w *connWriter) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err = w.conn.Write(b)
	return err
}

func (s *Server) serveConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()

	connDone := make(chan struct{})
	defer close(connDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-connDone:
		}
	}()

	writer := &connWriter{conn: conn}
	var (
		subMu sync.Mutex
		sub   *block.Subscription
	)
	defer func() {
		subMu.Lock()
		if sub != nil {
			sub.Close()
		}
		subMu.Unlock()
	}()

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req Request
		if err := json.Unmarshal(line, &req); err != nil {
			_ = writer.send(Response{Error: &RPCError{Code: "bad_request", Message: err.Error()}})
			continue
		}

		if req.Method == "events.subscribe" {
			var params struct {
				BlockID string `json:"block_id,omitempty"`
			}
			if len(req.Params) > 0 {
				if err := json.Unmarshal(req.Params, &params); err != nil {
					_ = writer.send(Response{ID: req.ID, Error: &RPCError{Code: "bad_request", Message: err.Error()}})
					continue
				}
			}

			subMu.Lock()
			if sub != nil {
				sub.Close()
			}
			newSub, seq, snap := s.mgr.SubscribeWithSnapshot(block.DefaultSubBuffer)
			sub = newSub
			subMu.Unlock()

			rawRes, _ := json.Marshal(SubscribeResult{Seq: seq, Blocks: snap})
			_ = writer.send(Response{ID: req.ID, Result: rawRes})

			filterBlock := params.BlockID
			go func(subscription *block.Subscription) {
				for {
					select {
					case <-ctx.Done():
						return
					case ev, ok := <-subscription.Events():
						if !ok {
							return
						}
						if filterBlock != "" && ev.BlockID != filterBlock {
							continue
						}
						if err := writer.send(WireMessage{Event: &ev}); err != nil {
							return
						}
					}
				}
			}(newSub)
			continue
		}

		res, err := s.dispatch(ctx, req.Method, req.Params)
		if err != nil {
			_ = writer.send(Response{ID: req.ID, Error: mapError(err)})
			continue
		}
		rawRes, marshalErr := json.Marshal(res)
		if marshalErr != nil {
			_ = writer.send(Response{ID: req.ID, Error: &RPCError{Code: "internal_error", Message: marshalErr.Error()}})
			continue
		}
		_ = writer.send(Response{ID: req.ID, Result: rawRes})
	}
}

func (s *Server) dispatch(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case "help.all":
		return block.HelpAll(), nil

	case "server.version":
		return map[string]any{
			"version":          s.version,
			"platform":         runtime.GOOS + "_" + runtime.GOARCH,
			"protocol_version": 1,
			"event_mode":       s.mgr.EventMode(),
		}, nil

	case "server.doctor":
		report := doctor.Gather(sdk.OSEnv(), runtime.GOOS, s.version, doctor.Options{})
		return map[string]string{"report": report.String()}, nil

	case "server.event_mode":
		var in struct {
			Mode block.EventMode `json:"mode"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &in); err != nil {
				return nil, fmt.Errorf("%w: %v", block.ErrBadRequest, err)
			}
			if in.Mode != "" {
				if err := s.mgr.SetEventMode(in.Mode); err != nil {
					return nil, err
				}
			}
		}
		return map[string]any{"mode": s.mgr.EventMode()}, nil

	case "block.create":
		var in block.CreateBlockInput
		if len(params) > 0 {
			if err := json.Unmarshal(params, &in); err != nil {
				return nil, fmt.Errorf("%w: %v", block.ErrBadRequest, err)
			}
		}
		return s.mgr.CreateBlock(ctx, in)

	case "block.list":
		return map[string]any{"blocks": s.mgr.ListBlocks()}, nil

	case "block.describe":
		var in struct {
			BlockID string `json:"block_id,omitempty"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &in); err != nil {
				return nil, fmt.Errorf("%w: %v", block.ErrBadRequest, err)
			}
		}
		return s.mgr.DescribeBlock(in.BlockID)

	case "block.close":
		var in struct {
			BlockID string `json:"block_id,omitempty"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &in); err != nil {
				return nil, fmt.Errorf("%w: %v", block.ErrBadRequest, err)
			}
		}
		return struct{}{}, s.mgr.CloseBlock(in.BlockID)

	case "block.method":
		var in struct {
			BlockID string          `json:"block_id,omitempty"`
			Method  string          `json:"method"`
			Args    json.RawMessage `json:"args,omitempty"`
		}
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("%w: %v", block.ErrBadRequest, err)
		}
		if in.Method == "" {
			return nil, fmt.Errorf("%w: method is required", block.ErrBadRequest)
		}
		return s.mgr.CallMethod(ctx, in.BlockID, in.Method, in.Args)

	case "block.event":
		var in struct {
			BlockID string             `json:"block_id,omitempty"`
			Event   block.InboundEvent `json:"event"`
		}
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("%w: %v", block.ErrBadRequest, err)
		}
		return struct{}{}, s.mgr.SendEvent(ctx, in.BlockID, in.Event)

	case "project.build":
		var in block.BuildProjectInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("%w: %v", block.ErrBadRequest, err)
		}
		return s.mgr.BuildProject(in)

	case "project.setup":
		var in block.SetupProjectInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("%w: %v", block.ErrBadRequest, err)
		}
		return s.mgr.SetupProject(in)

	case "project.teardown":
		var in block.SetupProjectInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("%w: %v", block.ErrBadRequest, err)
		}
		return s.mgr.TeardownProject(in)

	case "cache.list":
		entries, err := stage.List("")
		if err != nil {
			return nil, err
		}
		return map[string]any{"entries": entries}, nil

	case "cache.clean":
		var in struct {
			All bool `json:"all,omitempty"`
		}
		if len(params) > 0 {
			_ = json.Unmarshal(params, &in)
		}
		maxAge := stage.DefaultTTL
		if in.All {
			maxAge = 0
		}
		return stage.Clean("", maxAge, time.Time{})

	default:
		return nil, fmt.Errorf("%w: %s", block.ErrMethodNotFound, method)
	}
}
