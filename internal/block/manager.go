package block

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/NickSpaghetti/open-crank-mcp/internal/build"
	"github.com/NickSpaghetti/open-crank-mcp/internal/harness"
	"github.com/NickSpaghetti/open-crank-mcp/internal/screenshot"
	"github.com/NickSpaghetti/open-crank-mcp/internal/sdk"
	"github.com/NickSpaghetti/open-crank-mcp/internal/setup"
	"github.com/NickSpaghetti/open-crank-mcp/internal/simulator"
	"github.com/NickSpaghetti/open-crank-mcp/internal/stage"
)

const (
	responseTimeout     = 5 * time.Second
	startupGrace        = 750 * time.Millisecond
	dataDirGrace        = 3 * time.Second
	defaultPressMs      = 100
	luaScreenshotRelDir = "mcp"
	inputQueueSize      = 64
	exitOutputTailBytes = 2048
)

var (
	ErrBlockNotFound  = errors.New("block not found")
	ErrNoBlocks       = errors.New("no simulator blocks running - create a block first")
	ErrAmbiguousBlock = errors.New("multiple simulator blocks running - specify block_id")
	ErrNotRunning     = errors.New("simulator not running")
	ErrHarness        = errors.New("harness reported an error")
	ErrBadRequest     = errors.New("bad request")
	ErrMethodNotFound = errors.New("method not found")
	ErrNoSDK          = errors.New("no Playdate SDK available")
)

// ManagerOptions configures a block Manager.
type ManagerOptions struct {
	SDK       sdk.Paths
	SDKErr    error
	HarnessFS fs.FS
	CacheRoot string
	EventMode EventMode // defaults to EventModeAck
}

// Manager owns all active blocks and the shared EventBus.
type Manager struct {
	sdk       sdk.Paths
	sdkErr    error
	harnessFS fs.FS
	cacheRoot string
	bus       *EventBus

	mu        sync.Mutex
	eventMode EventMode
	nextSeq   uint64
	blocks    map[string]*SimulatorBlock
}

// NewManager creates a Manager with a fresh EventBus.
func NewManager(opts ManagerOptions) *Manager {
	mode := opts.EventMode
	if mode == "" {
		mode = EventModeAck
	}
	return &Manager{
		sdk:       opts.SDK,
		sdkErr:    opts.SDKErr,
		harnessFS: opts.HarnessFS,
		cacheRoot: opts.CacheRoot,
		bus:       NewEventBus(),
		eventMode: mode,
		blocks:    make(map[string]*SimulatorBlock),
	}
}

// Bus returns the Manager's EventBus for subscribing to seq-ordered events.
func (m *Manager) Bus() *EventBus {
	return m.bus
}

// EventMode returns the current inbound block.event delivery mode.
func (m *Manager) EventMode() EventMode {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.eventMode
}

// SetEventMode switches inbound block.event delivery between EventModeAck and
// EventModeQueued.
func (m *Manager) SetEventMode(mode EventMode) error {
	if mode != EventModeAck && mode != EventModeQueued {
		return fmt.Errorf("%w: unknown event mode %q", ErrBadRequest, mode)
	}
	m.mu.Lock()
	m.eventMode = mode
	m.mu.Unlock()
	return nil
}

// requireSDK returns the resolved SDK paths or an error explaining why none is available.
func (m *Manager) requireSDK() (sdk.Paths, error) {
	if m.sdkErr == nil {
		return m.sdk, nil
	}
	return sdk.Paths{}, fmt.Errorf("%w: %v (set %s and restart)", ErrNoSDK, m.sdkErr, sdk.EnvVarSDKPath)
}

// ListBlocks returns a sorted snapshot of all active blocks.
func (m *Manager) ListBlocks() []BlockSummary {
	m.mu.Lock()
	list := make([]*SimulatorBlock, 0, len(m.blocks))
	for _, b := range m.blocks {
		list = append(list, b)
	}
	m.mu.Unlock()

	out := make([]BlockSummary, 0, len(list))
	for _, b := range list {
		out = append(out, b.Summary())
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].BlockID < out[j].BlockID
	})
	return out
}

// SubscribeWithSnapshot registers a subscriber before reading ListBlocks so
// callers can apply the snapshot and then only events with ev.Seq > seq.
func (m *Manager) SubscribeWithSnapshot(bufSize int) (*Subscription, uint64, []BlockSummary) {
	sub, seq := m.bus.Subscribe(bufSize)
	snap := m.ListBlocks()
	return sub, seq, snap
}

// ResolveBlock looks up blockID, or returns the sole running block if blockID is empty.
func (m *Manager) ResolveBlock(blockID string) (*SimulatorBlock, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if blockID != "" {
		b, ok := m.blocks[blockID]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrBlockNotFound, blockID)
		}
		return b, nil
	}

	switch len(m.blocks) {
	case 0:
		return nil, ErrNoBlocks
	case 1:
		for _, b := range m.blocks {
			return b, nil
		}
	default:
		ids := make([]string, 0, len(m.blocks))
		for id := range m.blocks {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		return nil, fmt.Errorf("%w: active blocks are %s", ErrAmbiguousBlock, strings.Join(ids, ", "))
	}
	return nil, ErrNoBlocks
}

// DescribeBlock returns the block's summary and creator API schema.
func (m *Manager) DescribeBlock(blockID string) (map[string]any, error) {
	b, err := m.ResolveBlock(blockID)
	if err != nil {
		return nil, err
	}
	help := HelpAll()
	var api BlockTypeDoc
	for _, bt := range help.BlockTypes {
		if bt.Creator == CreatorSimulator {
			api = bt
			break
		}
	}
	return map[string]any{
		"block": b.Summary(),
		"api":   api,
	}, nil
}

// BuildProject stages (unless already wired) and builds sourceDir into a .pdx.
func (m *Manager) BuildProject(in BuildProjectInput) (BuildProjectOutput, error) {
	paths, err := m.requireSDK()
	if err != nil {
		return BuildProjectOutput{}, err
	}
	if strings.TrimSpace(in.SourceDir) == "" {
		return BuildProjectOutput{}, fmt.Errorf("%w: source_dir is required", ErrBadRequest)
	}
	if m.harnessFS != nil {
		res, err := stage.Build(in.SourceDir, paths, stage.Options{
			CacheRoot: m.cacheRoot,
			HarnessFS: m.harnessFS,
		})
		out := BuildProjectOutput{
			ProjectType: res.ProjectType.String(),
			PdxPath:     res.PdxPath,
			Output:      res.Output,
			Staged:      res.Stage.Injected,
			ManualSteps: res.Stage.ManualSteps,
		}
		return out, err
	}
	res, err := build.Build(in.SourceDir, paths)
	return BuildProjectOutput{
		ProjectType: res.ProjectType.String(),
		PdxPath:     res.PdxPath,
		Output:      res.Output,
		Staged:      false,
	}, err
}

// SetupProject explicitly wires the harness into sourceDir (fallback for non-standard C).
func (m *Manager) SetupProject(in SetupProjectInput) (SetupProjectOutput, error) {
	lang, err := resolveLanguage(in.SourceDir, in.Language)
	if err != nil {
		return SetupProjectOutput{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	res, err := setup.Setup(in.SourceDir, lang, m.harnessFS)
	return SetupProjectOutput{
		Language:     string(res.Language),
		FilesCopied:  res.FilesCopied,
		FilesPatched: res.FilesPatched,
		ManualSteps:  res.ManualSteps,
	}, err
}

// TeardownProject reverses SetupProject.
func (m *Manager) TeardownProject(in SetupProjectInput) (TeardownProjectOutput, error) {
	lang, err := resolveLanguage(in.SourceDir, in.Language)
	if err != nil {
		return TeardownProjectOutput{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	res, err := setup.Teardown(in.SourceDir, lang)
	return TeardownProjectOutput{
		FilesRemoved: res.FilesRemoved,
		FilesPatched: res.FilesPatched,
	}, err
}

func resolveLanguage(sourceDir, override string) (setup.Language, error) {
	if override != "" {
		if !setup.ValidLanguage(setup.Language(override)) {
			return "", fmt.Errorf("unknown language %q, want one of %s",
				override, strings.Join(setup.LanguageNames(), ", "))
		}
		return setup.Language(override), nil
	}
	return setup.DetectLanguage(sourceDir)
}

// CreateBlock builds (if source_dir is given) and launches a Playdate Simulator block.
func (m *Manager) CreateBlock(ctx context.Context, in CreateBlockInput) (CreateBlockOutput, error) {
	paths, err := m.requireSDK()
	if err != nil {
		return CreateBlockOutput{}, err
	}
	if (in.PdxPath == "" && in.SourceDir == "") || (in.PdxPath != "" && in.SourceDir != "") {
		return CreateBlockOutput{}, fmt.Errorf("%w: provide exactly one of pdx_path or source_dir", ErrBadRequest)
	}

	pdxPath := in.PdxPath
	var (
		buildOutput string
		manualSteps []string
	)
	if in.SourceDir != "" {
		built, buildErr := m.BuildProject(BuildProjectInput{SourceDir: in.SourceDir})
		buildOutput = built.Output
		manualSteps = built.ManualSteps
		if buildErr != nil {
			return CreateBlockOutput{
				BuildOutput: buildOutput,
				ManualSteps: manualSteps,
			}, fmt.Errorf("building %s: %w", in.SourceDir, buildErr)
		}
		pdxPath = built.PdxPath
	}

	bundleID, err := build.ReadBundleID(pdxPath)
	if err != nil {
		return CreateBlockOutput{}, fmt.Errorf("reading bundle ID: %w", err)
	}

	scratch, err := newScratchDir(bundleID)
	if err != nil {
		return CreateBlockOutput{}, err
	}

	sim, err := simulator.Launch(paths.SimulatorBin, filepath.ToSlash(pdxPath), filepath.ToSlash(scratch))
	if err != nil {
		_ = os.RemoveAll(scratch)
		return CreateBlockOutput{}, fmt.Errorf("launching simulator: %w", err)
	}

	time.Sleep(startupGrace)
	if sim.Exited() {
		_ = sim.Wait()
		_ = os.RemoveAll(scratch)
		return CreateBlockOutput{}, fmt.Errorf("the simulator quit during startup:\n%s", strings.TrimSpace(sim.Output()))
	}

	env := sdk.OSEnv()
	var (
		dataDir string
		found   bool
		tried   []string
	)
	for deadline := time.Now().Add(dataDirGrace); ; {
		dataDir, found, tried = paths.FindDataDir(env, bundleID)
		if found || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	source := "observed"
	diagnostic := ""
	if !found {
		source = "assumed"
		diagnostic = sdk.DataDirDiagnostic(bundleID, tried)
	}

	m.mu.Lock()
	m.nextSeq++
	blockID := fmt.Sprintf("blk_%02d", m.nextSeq)
	b := newSimulatorBlock(m, blockID, sim, pdxPath, dataDir, source, bundleID, scratch)
	m.blocks[blockID] = b
	m.mu.Unlock()

	b.startWatchers(sim, dataDir)

	m.bus.Publish(Event{
		Type:    EventTypeServer,
		Name:    ServerEventBlockCreated,
		BlockID: blockID,
		Payload: map[string]any{"block_id": blockID, "creator": CreatorSimulator},
	})
	m.bus.Publish(Event{
		Type:    EventTypeBlock,
		BlockID: blockID,
		Creator: CreatorSimulator,
		Name:    OutboundStarted,
		Payload: b.Summary(),
	})

	return CreateBlockOutput{
		BlockID:       blockID,
		Creator:       CreatorSimulator,
		BundleID:      bundleID,
		PdxPath:       pdxPath,
		DataDir:       dataDir,
		DataDirSource: source,
		BuildOutput:   buildOutput,
		Diagnostic:    diagnostic,
		ManualSteps:   manualSteps,
	}, nil
}

// CloseBlock stops a block (if running) and removes it from the Manager.
func (m *Manager) CloseBlock(blockID string) error {
	b, err := m.ResolveBlock(blockID)
	if err != nil {
		return err
	}
	b.shutdown()

	m.mu.Lock()
	delete(m.blocks, b.id)
	m.mu.Unlock()

	m.bus.Publish(Event{
		Type:    EventTypeServer,
		Name:    ServerEventBlockClosed,
		BlockID: b.id,
		Payload: map[string]any{"block_id": b.id},
	})
	return nil
}

// CloseAll stops and removes all active blocks (used on daemon shutdown).
func (m *Manager) CloseAll() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.blocks))
	for id := range m.blocks {
		ids = append(ids, id)
	}
	m.mu.Unlock()

	for _, id := range ids {
		_ = m.CloseBlock(id)
	}
}

// CallMethod dispatches a named block.method call with raw JSON args.
func (m *Manager) CallMethod(ctx context.Context, blockID, method string, rawArgs json.RawMessage) (any, error) {
	b, err := m.ResolveBlock(blockID)
	if err != nil {
		return nil, err
	}
	return b.CallMethod(ctx, method, rawArgs)
}

// SendEvent delivers an ordered inbound block.event to blockID.
func (m *Manager) SendEvent(ctx context.Context, blockID string, ev InboundEvent) error {
	b, err := m.ResolveBlock(blockID)
	if err != nil {
		return err
	}
	return b.SendEvent(ctx, ev)
}

// queuedInput is one validated harness command (or drain barrier) waiting on a
// block's FIFO worker.
type queuedInput struct {
	cmd     harness.Command
	barrier bool
	done    chan error // nil in EventModeQueued when caller doesn't wait
}

// SimulatorBlock owns one PlaydateSimulator process, its harness IPC, its
// ordered inbound input queue, and its outbound event watchers.
type SimulatorBlock struct {
	mgr *Manager
	id  string

	harnessMu sync.Mutex
	mu        sync.Mutex

	sim           *simulator.Simulator
	pdxPath       string
	dataDir       string
	dataDirSource string
	bundleID      string
	scratchDir    string
	nextID        int
	stopping      bool

	harnessVersion      string
	harnessVersionSeen  bool
	harnessConnected    bool
	harnessDriftEmitted bool

	watchCancel context.CancelFunc
	inputMu     sync.Mutex
	inputClosed bool
	inputCh     chan queuedInput
	inputDone   chan struct{}
}

func newSimulatorBlock(mgr *Manager, id string, sim *simulator.Simulator, pdxPath, dataDir, dataDirSource, bundleID, scratchDir string) *SimulatorBlock {
	b := &SimulatorBlock{
		mgr:           mgr,
		id:            id,
		sim:           sim,
		pdxPath:       pdxPath,
		dataDir:       dataDir,
		dataDirSource: dataDirSource,
		bundleID:      bundleID,
		scratchDir:    scratchDir,
		inputCh:       make(chan queuedInput, inputQueueSize),
		inputDone:     make(chan struct{}),
	}
	go b.runInputWorker()
	return b
}

func (b *SimulatorBlock) runInputWorker() {
	defer close(b.inputDone)
	for item := range b.inputCh {
		if item.barrier {
			if item.done != nil {
				item.done <- nil
			}
			continue
		}
		_, err := b.roundTrip(item.cmd)
		if item.done != nil {
			item.done <- err
		}
	}
}

// drainInput waits until every previously queued inbound input event has been
// delivered to the harness. Must be called without holding harnessMu.
func (b *SimulatorBlock) drainInput() {
	b.inputMu.Lock()
	if b.inputClosed {
		b.inputMu.Unlock()
		return
	}
	done := make(chan error, 1)
	b.inputCh <- queuedInput{barrier: true, done: done}
	b.inputMu.Unlock()
	<-done
}

func (b *SimulatorBlock) startWatchers(sim *simulator.Simulator, dataDir string) {
	ctx, cancel := context.WithCancel(context.Background())

	b.mu.Lock()
	if b.watchCancel != nil {
		b.watchCancel()
	}
	b.watchCancel = cancel
	b.mu.Unlock()

	sim.SetLineHandler(func(line string) {
		b.mgr.bus.Publish(Event{
			Type:    EventTypeBlock,
			BlockID: b.id,
			Creator: CreatorSimulator,
			Name:    OutboundSimOutput,
			Payload: SimOutputPayload{Line: line},
		})
	})

	if dataDir != "" {
		go TailGameLogs(ctx, dataDir, func(entry GameLogEntry) {
			b.mgr.bus.Publish(Event{
				Type:    EventTypeBlock,
				BlockID: b.id,
				Creator: CreatorSimulator,
				Name:    OutboundGameLog,
				Payload: entry,
			})
		})
	}

	// Background process-exit monitor: detects crashes without polling.
	go func() {
		_ = sim.Wait()
		cancel()

		b.mu.Lock()
		wasThisSim := b.sim == sim
		intentional := b.stopping
		if wasThisSim {
			b.sim = nil
			b.clearScratchLocked()
		}
		b.mu.Unlock()

		if wasThisSim && !intentional {
			tail := strings.TrimSpace(sim.Output())
			if len(tail) > exitOutputTailBytes {
				tail = tail[len(tail)-exitOutputTailBytes:]
			}
			b.mgr.bus.Publish(Event{
				Type:    EventTypeBlock,
				BlockID: b.id,
				Creator: CreatorSimulator,
				Name:    OutboundExited,
				Payload: ExitedPayload{
					ExitCode:   sim.ExitCode(),
					OutputTail: tail,
				},
			})
		}
	}()
}

// ID returns this block's unique identifier.
func (b *SimulatorBlock) ID() string {
	return b.id
}

// Summary returns a point-in-time summary of this block.
func (b *SimulatorBlock) Summary() BlockSummary {
	b.mu.Lock()
	defer b.mu.Unlock()
	return BlockSummary{
		BlockID:       b.id,
		Creator:       CreatorSimulator,
		Running:       b.sim != nil,
		BundleID:      b.bundleID,
		PdxPath:       b.pdxPath,
		DataDir:       b.dataDir,
		DataDirSource: b.dataDirSource,
	}
}

func (b *SimulatorBlock) clearScratchLocked() {
	if b.scratchDir == "" {
		return
	}
	_ = os.RemoveAll(b.scratchDir)
	b.scratchDir = ""
}

func (b *SimulatorBlock) shutdown() {
	_ = b.Stop()
	b.inputMu.Lock()
	if !b.inputClosed {
		b.inputClosed = true
		close(b.inputCh)
	}
	b.inputMu.Unlock()
	<-b.inputDone
}

// Stop stops the Simulator process, cancels watchers, and cleans up scratchDir.
func (b *SimulatorBlock) Stop() error {
	b.mu.Lock()
	sim := b.sim
	cancel := b.watchCancel
	b.stopping = true
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if sim == nil {
		return ErrNotRunning
	}

	_ = sim.Stop()
	_ = sim.Wait()

	b.mu.Lock()
	if b.sim == sim {
		b.sim = nil
		b.clearScratchLocked()
	}
	b.stopping = false
	b.mu.Unlock()

	b.mgr.bus.Publish(Event{
		Type:    EventTypeBlock,
		BlockID: b.id,
		Creator: CreatorSimulator,
		Name:    OutboundStopped,
		Payload: struct{}{},
	})
	return nil
}

// Restart stops and relaunches the Simulator with the same .pdx.
func (b *SimulatorBlock) Restart() (RestartOutput, error) {
	paths, err := b.mgr.requireSDK()
	if err != nil {
		return RestartOutput{}, err
	}

	b.mu.Lock()
	sim := b.sim
	if sim == nil {
		b.mu.Unlock()
		return RestartOutput{}, ErrNotRunning
	}
	b.stopping = true
	cancel := b.watchCancel
	pdxPath := b.pdxPath
	bundleID := b.bundleID
	dataDir := b.dataDir
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	_ = sim.Stop()
	_ = sim.Wait()

	b.mu.Lock()
	b.sim = nil
	b.clearScratchLocked()
	b.stopping = false

	scratch, err := newScratchDir(bundleID)
	if err != nil {
		b.mu.Unlock()
		return RestartOutput{}, err
	}
	newSim, err := simulator.Launch(paths.SimulatorBin, filepath.ToSlash(pdxPath), filepath.ToSlash(scratch))
	if err != nil {
		_ = os.RemoveAll(scratch)
		b.mu.Unlock()
		return RestartOutput{}, fmt.Errorf("relaunching simulator: %w", err)
	}
	b.sim = newSim
	b.scratchDir = scratch
	b.mu.Unlock()

	b.startWatchers(newSim, dataDir)
	b.mgr.bus.Publish(Event{
		Type:    EventTypeBlock,
		BlockID: b.id,
		Creator: CreatorSimulator,
		Name:    OutboundStarted,
		Payload: b.Summary(),
	})

	return RestartOutput{BlockID: b.id, BundleID: bundleID, DataDir: dataDir}, nil
}

// Status reports running state, bundle ID, and harness reachability/drift.
func (b *SimulatorBlock) Status() StatusOutput {
	b.mu.Lock()
	out := StatusOutput{
		BlockID:  b.id,
		Running:  b.sim != nil,
		BundleID: b.bundleID,
	}
	dataDir := b.dataDir
	version, versionSeen := b.harnessVersion, b.harnessVersionSeen
	b.mu.Unlock()

	if dataDir != "" {
		if info, err := os.Stat(filepath.Join(dataDir, "mcp")); err == nil && info.IsDir() {
			out.HarnessReachable = true
		}
	}
	if versionSeen {
		out.HarnessWarning = b.harnessDriftWarning(version)
	}
	return out
}

func (b *SimulatorBlock) harnessDriftWarning(reported string) string {
	current, err := harness.IsCurrentFingerprint(b.mgr.harnessFS, reported)
	if err != nil {
		return fmt.Sprintf("could not fingerprint this server's own embedded harness: %v", err)
	}
	if current {
		return ""
	}
	if reported == "" {
		return "this game's mcp_harness copy predates harness version reporting, so it is older than this server."
	}
	if reported == harness.VersionPlaceholder {
		return "this game's mcp_harness copy carries an unsubstituted version placeholder."
	}
	return fmt.Sprintf("this game's mcp_harness copy (%s) differs from the harness this server ships.", reported)
}

func (b *SimulatorBlock) roundTrip(cmd harness.Command) (harness.Response, error) {
	b.harnessMu.Lock()
	defer b.harnessMu.Unlock()
	return b.roundTripLocked(cmd)
}

func (b *SimulatorBlock) roundTripLocked(cmd harness.Command) (harness.Response, error) {
	b.mu.Lock()
	if b.sim == nil {
		b.mu.Unlock()
		return harness.Response{}, ErrNotRunning
	}
	dataDir := b.dataDir
	b.nextID++
	cmd.ID = strconv.Itoa(b.nextID)
	b.mu.Unlock()

	if err := harness.SendCommand(dataDir, cmd); err != nil {
		return harness.Response{}, fmt.Errorf("sending command: %w", err)
	}
	resp, err := harness.WaitForResponse(dataDir, cmd.ID, responseTimeout)
	if err != nil {
		return harness.Response{}, err
	}

	var (
		emitConnected bool
		emitDrift     bool
		driftWarning  string
	)
	b.mu.Lock()
	b.harnessVersion = resp.HarnessVersion
	b.harnessVersionSeen = true
	if !b.harnessConnected {
		b.harnessConnected = true
		emitConnected = true
	}
	if !b.harnessDriftEmitted && b.mgr.harnessFS != nil {
		if w := b.harnessDriftWarning(resp.HarnessVersion); w != "" {
			b.harnessDriftEmitted = true
			emitDrift = true
			driftWarning = w
		}
	}
	b.mu.Unlock()

	if emitConnected {
		b.mgr.bus.Publish(Event{
			Type:    EventTypeBlock,
			BlockID: b.id,
			Creator: CreatorSimulator,
			Name:    OutboundHarnessConnected,
			Payload: HarnessConnectedPayload{Version: resp.HarnessVersion},
		})
	}
	if emitDrift {
		b.mgr.bus.Publish(Event{
			Type:    EventTypeBlock,
			BlockID: b.id,
			Creator: CreatorSimulator,
			Name:    OutboundHarnessVersionDrift,
			Payload: HarnessDriftPayload{Reported: resp.HarnessVersion, Warning: driftWarning},
		})
	}

	if resp.Failed() {
		return resp, fmt.Errorf("%w: %s", ErrHarness, resp.ErrorMessage())
	}
	return resp, nil
}

// SendEvent validates and delivers an ordered inbound input event to this block.
func (b *SimulatorBlock) SendEvent(ctx context.Context, ev InboundEvent) error {
	cmd, err := translateInboundEvent(ev)
	if err != nil {
		return err
	}

	b.mu.Lock()
	running := b.sim != nil
	b.mu.Unlock()
	if !running {
		return ErrNotRunning
	}

	mode := b.mgr.EventMode()
	b.inputMu.Lock()
	if b.inputClosed {
		b.inputMu.Unlock()
		return ErrNotRunning
	}
	if mode == EventModeQueued {
		select {
		case b.inputCh <- queuedInput{cmd: cmd}:
			b.inputMu.Unlock()
			return nil
		case <-ctx.Done():
			b.inputMu.Unlock()
			return ctx.Err()
		}
	}

	// EventModeAck: still routes through inputCh so ack-mode and queued-mode
	// strictly preserve FIFO ordering against any earlier queued inputs.
	done := make(chan error, 1)
	select {
	case b.inputCh <- queuedInput{cmd: cmd, done: done}:
		b.inputMu.Unlock()
	case <-ctx.Done():
		b.inputMu.Unlock()
		return ctx.Err()
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func translateInboundEvent(ev InboundEvent) (harness.Command, error) {
	switch ev.Type {
	case InboundButton:
		var p ButtonEventPayload
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			return harness.Command{}, fmt.Errorf("%w: invalid button payload: %v", ErrBadRequest, err)
		}
		if !harness.ValidButton(p.Button) {
			return harness.Command{}, fmt.Errorf("%w: unknown button %q, want one of %s",
				ErrBadRequest, p.Button, strings.Join(harness.ButtonNames, ", "))
		}
		switch p.Action {
		case "press":
			dur := p.DurationMs
			if dur <= 0 {
				dur = defaultPressMs
			}
			return harness.Command{Type: harness.CmdPress, Button: p.Button, DurationMs: dur}, nil
		case "hold":
			return harness.Command{Type: harness.CmdPress, Button: p.Button, DurationMs: 0}, nil
		case "release":
			dur := p.DurationMs
			if dur <= 0 {
				dur = defaultPressMs
			}
			return harness.Command{Type: harness.CmdRelease, Button: p.Button, DurationMs: dur}, nil
		default:
			return harness.Command{}, fmt.Errorf("%w: unknown button action %q, want one of %s",
				ErrBadRequest, p.Action, strings.Join(ButtonActions, ", "))
		}

	case InboundCrank:
		var p CrankEventPayload
		if len(ev.Payload) > 0 {
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				return harness.Command{}, fmt.Errorf("%w: invalid crank payload: %v", ErrBadRequest, err)
			}
		}
		if !harness.ValidDockMode(p.Dock) {
			return harness.Command{}, fmt.Errorf("%w: unknown crank dock %q, want one of %s",
				ErrBadRequest, p.Dock, strings.Join(harness.DockModes, ", "))
		}
		dock := p.Dock
		if dock == "" {
			dock = harness.DockUnchanged
		}
		return harness.Command{
			Type:       harness.CmdCrank,
			CrankAngle: p.Angle,
			CrankDelta: p.Delta,
			CrankDock:  dock,
			DurationMs: p.DurationMs,
		}, nil

	case InboundInputReset:
		return harness.Command{Type: harness.CmdReset}, nil

	default:
		return harness.Command{}, fmt.Errorf("%w: unknown inbound event type %q", ErrBadRequest, ev.Type)
	}
}

// Screenshot captures the current screen as PNG, draining any queued inputs first.
func (b *SimulatorBlock) Screenshot() (ScreenshotOutput, error) {
	b.drainInput()

	b.harnessMu.Lock()
	defer b.harnessMu.Unlock()

	resp, err := b.roundTripLocked(harness.Command{Type: harness.CmdScreenshot})
	if err != nil {
		return ScreenshotOutput{}, err
	}

	b.mu.Lock()
	if b.sim == nil {
		b.mu.Unlock()
		return ScreenshotOutput{}, ErrNotRunning
	}
	base := b.dataDir
	if resp.Format == harness.FormatPNG {
		base = b.scratchDir
	}
	b.mu.Unlock()

	fullPath := filepath.Join(base, resp.Path)
	var pngBytes []byte
	switch resp.Format {
	case harness.FormatRaw:
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			return ScreenshotOutput{}, fmt.Errorf("reading raw screenshot: %w", err)
		}
		pngBytes, err = screenshot.DecodeRawToPNG(raw)
		if err != nil {
			return ScreenshotOutput{}, fmt.Errorf("decoding screenshot: %w", err)
		}
	case harness.FormatPNG:
		pngBytes, err = os.ReadFile(fullPath)
		if err != nil {
			return ScreenshotOutput{}, fmt.Errorf("reading png screenshot: %w", err)
		}
	default:
		return ScreenshotOutput{}, fmt.Errorf("%w: screenshot format %q", ErrHarness, resp.Format)
	}

	return ScreenshotOutput{
		MIMEType:   "image/png",
		DataBase64: base64.StdEncoding.EncodeToString(pngBytes),
		PNGBytes:   pngBytes,
	}, nil
}

// GameState returns the game's registered state inspector JSON, draining any
// queued inputs first so reads never observe a stale pre-input frame.
func (b *SimulatorBlock) GameState() (json.RawMessage, error) {
	b.drainInput()

	resp, err := b.roundTrip(harness.Command{Type: harness.CmdState})
	if err != nil {
		return nil, err
	}
	if len(resp.State) == 0 {
		return nil, nil
	}
	return json.RawMessage(resp.State), nil
}

// ListEntities returns sprites in the display list, draining any queued inputs first.
func (b *SimulatorBlock) ListEntities() (ListEntitiesOutput, error) {
	b.drainInput()

	resp, err := b.roundTrip(harness.Command{Type: harness.CmdEntities})
	if err != nil {
		return ListEntitiesOutput{}, err
	}
	entities := resp.Entities
	if entities == nil {
		entities = []harness.Entity{}
	}
	return ListEntitiesOutput{Entities: entities, Complete: resp.EntitiesComplete}, nil
}

// Logs returns the Simulator's stdout/stderr lines.
func (b *SimulatorBlock) Logs(in LogsInput) (LogsOutput, error) {
	b.mu.Lock()
	sim := b.sim
	b.mu.Unlock()
	if sim == nil {
		return LogsOutput{}, ErrNotRunning
	}
	output := sim.Output()
	lines := []string{}
	if output != "" {
		lines = strings.Split(strings.TrimRight(output, "\n"), "\n")
	}
	if in.TailN > 0 && in.TailN < len(lines) {
		lines = lines[len(lines)-in.TailN:]
	}
	return LogsOutput{Lines: lines}, nil
}

// GameLogs reads Lua print() and traceback entries from mcp/game_logs.jsonl.
func (b *SimulatorBlock) GameLogs(in GameLogsInput) (GameLogsOutput, error) {
	b.mu.Lock()
	if b.sim == nil {
		b.mu.Unlock()
		return GameLogsOutput{}, ErrNotRunning
	}
	dataDir := b.dataDir
	b.mu.Unlock()

	mcpDir := filepath.Join(dataDir, "mcp")
	var entries []GameLogEntry
	if prev, err := os.ReadFile(filepath.Join(mcpDir, gameLogsPrevFile)); err == nil {
		parsed, parseErr := ParseGameLogs(prev)
		if parseErr != nil {
			return GameLogsOutput{}, fmt.Errorf("parsing %s: %w", gameLogsPrevFile, parseErr)
		}
		entries = parsed
	} else if !os.IsNotExist(err) {
		return GameLogsOutput{}, fmt.Errorf("reading %s: %w", gameLogsPrevFile, err)
	}

	path := filepath.Join(mcpDir, gameLogsFile)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if len(entries) > 0 {
			return GameLogsOutput{Entries: tailGameLogEntries(entries, in.TailN)}, nil
		}
		legacy := filepath.Join(mcpDir, legacyGameLogsFile)
		if _, statErr := os.Stat(legacy); statErr == nil {
			return GameLogsOutput{}, fmt.Errorf("%w: found legacy %s but no %s", ErrHarness, legacy, gameLogsFile)
		}
		return GameLogsOutput{Entries: []GameLogEntry{}}, nil
	}
	if err != nil {
		return GameLogsOutput{}, fmt.Errorf("reading %s: %w", path, err)
	}

	current, err := ParseGameLogs(raw)
	if err != nil {
		return GameLogsOutput{}, fmt.Errorf("parsing %s: %w", path, err)
	}
	entries = append(entries, current...)
	if entries == nil {
		entries = []GameLogEntry{}
	}
	return GameLogsOutput{Entries: tailGameLogEntries(entries, in.TailN)}, nil
}

func tailGameLogEntries(entries []GameLogEntry, n int) []GameLogEntry {
	if n > 0 && n < len(entries) {
		return entries[len(entries)-n:]
	}
	return entries
}

// ReadSaveData lists or reads JSON save files in dataDir.
func (b *SimulatorBlock) ReadSaveData(in ReadSaveDataInput) (ReadSaveDataOutput, error) {
	b.mu.Lock()
	if b.sim == nil {
		b.mu.Unlock()
		return ReadSaveDataOutput{}, ErrNotRunning
	}
	dataDir := b.dataDir
	b.mu.Unlock()

	if in.Filename == "" {
		entries, err := os.ReadDir(dataDir)
		if err != nil {
			return ReadSaveDataOutput{}, fmt.Errorf("listing %s: %w", dataDir, err)
		}
		var files []string
		for _, e := range entries {
			if e.Name() == "mcp" {
				continue
			}
			files = append(files, e.Name())
		}
		return ReadSaveDataOutput{Files: files}, nil
	}

	raw, err := os.ReadFile(filepath.Join(dataDir, in.Filename))
	if err != nil {
		return ReadSaveDataOutput{}, fmt.Errorf("reading %s: %w", in.Filename, err)
	}
	var data any
	if err := json.Unmarshal(raw, &data); err != nil {
		return ReadSaveDataOutput{}, fmt.Errorf("parsing %s as JSON: %w", in.Filename, err)
	}
	return ReadSaveDataOutput{Data: data}, nil
}

// WriteSaveData writes a JSON value to a save file in dataDir.
func (b *SimulatorBlock) WriteSaveData(in WriteSaveDataInput) error {
	b.mu.Lock()
	if b.sim == nil {
		b.mu.Unlock()
		return ErrNotRunning
	}
	dataDir := b.dataDir
	b.mu.Unlock()

	raw, err := json.Marshal(in.Data)
	if err != nil {
		return fmt.Errorf("marshaling data: %w", err)
	}
	path := filepath.Join(dataDir, in.Filename)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// CallMethod dispatches a named method with raw JSON args on this block.
func (b *SimulatorBlock) CallMethod(_ context.Context, method string, rawArgs json.RawMessage) (any, error) {
	// Allow either short name ("screenshot") or fully qualified ("playdate.simulator.screenshot").
	method = strings.TrimPrefix(method, CreatorSimulator+".")

	switch method {
	case "status":
		return b.Status(), nil
	case "stop":
		return struct{}{}, b.Stop()
	case "restart":
		return b.Restart()
	case "screenshot":
		return b.Screenshot()
	case "game_state":
		return b.GameState()
	case "list_entities":
		return b.ListEntities()
	case "logs":
		var in LogsInput
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &in); err != nil {
				return nil, fmt.Errorf("%w: %v", ErrBadRequest, err)
			}
		}
		return b.Logs(in)
	case "game_logs":
		var in GameLogsInput
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &in); err != nil {
				return nil, fmt.Errorf("%w: %v", ErrBadRequest, err)
			}
		}
		return b.GameLogs(in)
	case "read_save_data":
		var in ReadSaveDataInput
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &in); err != nil {
				return nil, fmt.Errorf("%w: %v", ErrBadRequest, err)
			}
		}
		return b.ReadSaveData(in)
	case "write_save_data":
		var in WriteSaveDataInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrBadRequest, err)
		}
		return struct{}{}, b.WriteSaveData(in)
	default:
		return nil, fmt.Errorf("%w: %s", ErrMethodNotFound, method)
	}
}

func newScratchDir(bundleID string) (string, error) {
	scratch, err := os.MkdirTemp("", "open-crank-"+bundleID+"-")
	if err != nil {
		return "", fmt.Errorf("creating screenshot scratch directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(scratch, luaScreenshotRelDir), 0o755); err != nil {
		_ = os.RemoveAll(scratch)
		return "", fmt.Errorf("creating %s in scratch directory: %w", luaScreenshotRelDir, err)
	}
	return scratch, nil
}
