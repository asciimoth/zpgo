package zpgo

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestInvalidTokenEnvironment(t *testing.T) {
	// An event is a real handle, but it cannot be used as a process token.
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(event)
	const marker = "ZPGO_TEST_PARENT_ONLY"
	t.Setenv(marker, "1")
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(event)}
	_, wantErr := windows.Token(event).Environ(false)
	env, err := defaultChildEnv(cmd)
	if !errors.Is(err, wantErr) {
		t.Fatalf("defaultChildEnv returned %v, token environment returned %v", err, wantErr)
	}
	if slices.Contains(env, marker+"=1") {
		t.Fatal("used the parent environment for a token")
	}
	if err := (Node{}).Spawn(cmd); err == nil {
		_ = cmd.Wait()
		t.Fatal("started with an invalid token")
	}
	if cmd.Env != nil || cmd.Process != nil {
		t.Fatal("environment failure changed or started the command")
	}
}
