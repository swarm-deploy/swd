//go:build unix

package commands

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWatchInterruptWithBlockedOutput(t *testing.T) {
	// Isolate process-wide signal handling from the rest of the test suite.
	if os.Getenv("SWD_TEST_BLOCKED_OUTPUT") == "1" {
		a := viewApp(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"services":[]}`)
		})
		// Publish the snapshot to the parent, then block on an unread pipe.
		_, blocked := io.Pipe()
		a.out, a.diagnostics = io.MultiWriter(os.Stdout, blocked), os.Stderr
		t.Fatalf("unexpected return from watch: %d", a.Run(t.Context(), []string{"service", "ls", "-w", "-o", "json"}))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWatchInterruptWithBlockedOutput$")
	cmd.Env = append(os.Environ(), "SWD_TEST_BLOCKED_OUTPUT=1")
	var diag bytes.Buffer
	cmd.Stderr = &diag
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()
	var ready [1]byte
	_, err = io.ReadFull(out, ready[:])
	require.NoError(t, err)
	require.Equal(t, byte('{'), ready[0])
	require.NoError(t, cmd.Process.Signal(os.Interrupt))
	// Allow the first signal to be handled before sending the second.
	time.Sleep(150 * time.Millisecond)
	require.NoError(t, cmd.Process.Signal(os.Interrupt))
	err = cmd.Wait()
	require.NoError(t, ctx.Err(), "watch did not stop on the second interrupt")
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
	require.Equal(t, syscall.SIGINT, exit.Sys().(syscall.WaitStatus).Signal(), diag.String())
}
