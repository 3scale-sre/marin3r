package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestClusterLockDoesNotEscapeToDetachedHelpers(t *testing.T) {
	for _, tool := range []string{"bash", "flock"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}

	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	artifacts := filepath.Join(dir, "artifacts")

	ownership := filepath.Join(artifacts, ".infrastructure-owner")
	if err := os.MkdirAll(ownership, 0700); err != nil {
		t.Fatal(err)
	}

	owner := strings.Repeat("a", 32)
	for name, value := range map[string]string{"owner": owner, "cluster-name": "lock-regression"} {
		if err := os.WriteFile(filepath.Join(ownership, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// A runtime-like helper survives the command that launched it. Its FIFO read
	// is deterministic and holds inherited descriptors until test cleanup.
	fifo := filepath.Join(dir, "release")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Skip(err)
	}

	helper := filepath.Join(dir, "kind")
	script := "#!/bin/bash\nbash -c 'read -r release < \"$1\"' -- \"$PROBE_FIFO\" </dev/null >/dev/null 2>&1 &\necho $! >\"$PROBE_PID\"\nread -r release <\"$PROBE_CONTROLLER\"\n"

	if err := os.WriteFile(helper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	pidFile := filepath.Join(dir, "pid")

	controller := filepath.Join(dir, "controller")
	if err := syscall.Mkfifo(controller, 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	defer func() {
		if data, err := os.ReadFile(pidFile); err == nil {
			_ = exec.Command("kill", strings.TrimSpace(string(data))).Run()
		}
	}()

	command := exec.CommandContext(ctx, "bash", filepath.Join(root, "hack/e2e/cluster.sh"), "delete", "--kind", helper, "--name", "lock-regression", "--registry-name", "registry-regression", "--artifacts", artifacts, "--owner", owner, "--container-tool", "docker")

	command.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+dir, "PROBE_FIFO="+fifo, "PROBE_PID="+pidFile, "PROBE_CONTROLLER="+controller)

	if err := command.Start(); err != nil {
		t.Fatal(err)
	}

	lock := filepath.Join(dir, "marin3r-e2e-locks-"+strconv.Itoa(os.Getuid()), "lock-regression.lock")

	for {
		if _, err := os.Stat(pidFile); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}

	if err := exec.Command("flock", "-n", lock, "true").Run(); err == nil {
		t.Fatal("competing invocation acquired active controller lock")
	}

	writer, err := os.OpenFile(controller, os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = writer.WriteString("release\n")
	_ = writer.Close()

	if err != nil {
		t.Fatal(err)
	}

	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}

	if err := exec.Command("flock", "-n", lock, "true").Run(); err != nil {
		t.Fatalf("detached helper retained completed invocation lock: %v", err)
	}
}
