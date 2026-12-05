package simulator

import (
	"errors"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// These use a shell as a stand-in for PlaydateSimulator.

func testShell(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-backed process fixtures run only on Unix; Windows is covered by the native contract test")
	}
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("these lifecycle fixtures use sh, which is unavailable on Windows")
	}
	return shell
}

func TestLaunchCapturesOutput(t *testing.T) {
	sim, err := Launch(testShell(t), "-c", "echo hello; echo world")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := sim.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	out := sim.Output()
	if !strings.Contains(out, "hello") || !strings.Contains(out, "world") {
		t.Fatalf("Output() = %q, want it to contain both hello and world", out)
	}
}

func TestLaunchForwardsExtraArgsAsPlaydateArgv(t *testing.T) {
	sim, err := Launch(testShell(t), "-c", `echo "$0:$1"`, "argA", "argB")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := sim.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	out := strings.TrimSpace(sim.Output())
	if out != "argA:argB" {
		t.Fatalf("Output() = %q, want %q", out, "argA:argB")
	}
}

func TestLaunchWithEmptyPdxPathOmitsIt(t *testing.T) {
	sim, err := Launch(testShell(t), "", "-c", `echo "$0:$1"`, "onlyArg")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := sim.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	out := strings.TrimSpace(sim.Output())
	if out != "onlyArg:" {
		t.Fatalf("Output() = %q, want %q", out, "onlyArg:")
	}
}

func TestStopKillsRunningProcess(t *testing.T) {
	sim, err := Launch(testShell(t), "-c", "sleep 5")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}

	if err := sim.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- sim.Wait() }()

	select {
	case <-done:
		// A killed process's Wait() errors; only promptness matters.
	case <-time.After(1 * time.Second):
		t.Fatal("Wait() did not return within 1s of Stop(). Process wasn't actually killed.")
	}
}

func TestOutputIsSafeToReadWhileProcessIsRunning(t *testing.T) {
	sim, err := Launch(testShell(t), "-c", "while true; do echo tick; done")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	defer func() {
		_ = sim.Stop()
		_ = sim.Wait()
	}()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			_ = sim.Output()
		}
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("reading Output() concurrently with a running process did not complete within 5s")
	}
}

func TestStopAfterProcessAlreadyExitedDoesNotError(t *testing.T) {
	sim, err := Launch(testShell(t), "-c", "true")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := sim.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}

	_ = sim.Stop()
}

// stdbuf execs the target, so the pid stays the Simulator's.
func TestLineBufferedCommandWrapsWhenStdbufExists(t *testing.T) {
	original := lookPath
	t.Cleanup(func() { lookPath = original })
	lookPath = func(string) (string, error) { return "/usr/bin/stdbuf", nil }

	name, args := lineBufferedCommand("/opt/sdk/bin/PlaydateSimulator", []string{"game.pdx", "/data"})
	if name != "/usr/bin/stdbuf" {
		t.Fatalf("command = %q, want the stdbuf path", name)
	}
	want := []string{"-oL", "/opt/sdk/bin/PlaydateSimulator", "game.pdx", "/data"}
	if !slices.Equal(args, want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
}

// A stock macOS has no stdbuf.
func TestLineBufferedCommandFallsBackWithoutStdbuf(t *testing.T) {
	original := lookPath
	t.Cleanup(func() { lookPath = original })
	lookPath = func(string) (string, error) { return "", errors.New("not found") }

	name, args := lineBufferedCommand("/opt/sdk/bin/PlaydateSimulator", []string{"game.pdx"})
	if name != "/opt/sdk/bin/PlaydateSimulator" {
		t.Fatalf("command = %q, want the binary itself", name)
	}
	if !slices.Equal(args, []string{"game.pdx"}) {
		t.Fatalf("args = %v, want the arguments unchanged", args)
	}
}

func TestLaunchSucceedsWithoutStdbuf(t *testing.T) {
	original := lookPath
	t.Cleanup(func() { lookPath = original })
	lookPath = func(string) (string, error) { return "", errors.New("not found") }

	sim, err := Launch(testShell(t), "", "-c", "sleep 30")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	t.Cleanup(func() {
		_ = sim.Stop()
		_ = sim.Wait()
	})
	if sim.Exited() {
		t.Fatal("Exited() = true immediately after Launch")
	}
}

func TestSyncBufferLineHandlerAndCRLF(t *testing.T) {
	var got []string
	var buf syncBuffer
	buf.SetLineHandler(func(line string) {
		got = append(got, line)
	})
	_, _ = buf.Write([]byte("first\r\nsec"))
	if !slices.Equal(got, []string{"first"}) {
		t.Fatalf("after first write got %v, want [first]", got)
	}
	_, _ = buf.Write([]byte("ond\nthird\n\n"))
	if !slices.Equal(got, []string{"first", "second", "third", ""}) {
		t.Fatalf("got %v, want [first second third \"\"]", got)
	}
}

func TestWaitDoneAndExitCode(t *testing.T) {
	sim, err := Launch(testShell(t), "-c", "exit 7")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	err1 := sim.Wait()
	err2 := sim.Wait()
	if err1 == nil || err2 == nil {
		t.Fatalf("Wait() = %v, %v; want non-nil exit error", err1, err2)
	}
	select {
	case <-sim.Done():
	default:
		t.Fatal("Done() channel not closed after Wait()")
	}
	if code := sim.ExitCode(); code != 7 {
		t.Fatalf("ExitCode() = %d, want 7", code)
	}
}
