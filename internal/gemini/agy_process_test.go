package gemini

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type agyTestChild struct {
	conn net.Conn
	pid  int
}

// TestAGYProcessTreeHelper runs only when invoked as a subprocess by the
// process-tree tests below.
func TestAGYProcessTreeHelper(t *testing.T) {
	mode := os.Getenv("QUOSPARR_TEST_AGY_TREE")
	if mode == "" {
		return
	}
	if mode == "child" {
		conn, err := net.Dial("tcp", os.Getenv("QUOSPARR_TEST_AGY_TREE_ADDR"))
		if err != nil {
			os.Exit(21)
		}
		defer conn.Close()
		if _, err := fmt.Fprintf(conn, "%d\n", os.Getpid()); err != nil {
			os.Exit(22)
		}
		_, _ = io.WriteString(os.Stdout, "ready\n")
		_ = os.Stdout.Close()
		_, _ = io.Copy(io.Discard, conn)
		os.Exit(0)
	}
	if os.Getenv("AGY_CLI_DISABLE_AUTO_UPDATE") != "true" {
		os.Exit(23)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestAGYProcessTreeHelper$")
	env := slices.DeleteFunc(slices.Clone(os.Environ()), func(v string) bool {
		k, _, _ := strings.Cut(v, "=")
		return strings.EqualFold(k, "QUOSPARR_TEST_AGY_TREE")
	})
	child.Env = append(env, "QUOSPARR_TEST_AGY_TREE=child")
	readyPipe, err := child.StdoutPipe()
	if err != nil {
		os.Exit(24)
	}
	if err := child.Start(); err != nil {
		os.Exit(25)
	}
	if _, err := bufio.NewReader(readyPipe).ReadString('\n'); err != nil {
		os.Exit(26)
	}
	_ = readyPipe.Close()
	switch mode {
	case "exit":
		_, _ = io.WriteString(os.Stdout, "ok\n")
		os.Exit(0)
	case "hang":
		time.Sleep(time.Minute)
		os.Exit(0)
	default:
		os.Exit(27)
	}
}

func startAGYTreeListener(t *testing.T) (string, <-chan agyTestChild) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	ch := make(chan agyTestChild, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return
		}
		pid, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || pid <= 0 {
			_ = conn.Close()
			return
		}
		ch <- agyTestChild{conn: conn, pid: pid}
	}()
	return ln.Addr().String(), ch
}

func waitAGYTestChild(t *testing.T, ch <-chan agyTestChild) agyTestChild {
	t.Helper()
	select {
	case child := <-ch:
		t.Cleanup(func() { _ = child.conn.Close() })
		return child
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for descendant helper process")
		return agyTestChild{}
	}
}

func TestRunAGYReapsDescendantsOnExit(t *testing.T) {
	addr, children := startAGYTreeListener(t)
	t.Setenv("QUOSPARR_TEST_AGY_TREE", "exit")
	t.Setenv("QUOSPARR_TEST_AGY_TREE_ADDR", addr)
	t.Setenv("agy_cli_disable_auto_update", "false")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := runAGY(ctx, os.Args[0], nil, "-test.run=^TestAGYProcessTreeHelper$")
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("out = %q, err = %v", string(out), err)
	}
	child := waitAGYTestChild(t, children)
	assertAGYTestChildExited(t, child.conn, child.pid)
}

func TestRunAGYReapsDescendantsOnCancel(t *testing.T) {
	addr, children := startAGYTreeListener(t)
	t.Setenv("QUOSPARR_TEST_AGY_TREE", "hang")
	t.Setenv("QUOSPARR_TEST_AGY_TREE_ADDR", addr)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := runAGY(ctx, os.Args[0], nil, "-test.run=^TestAGYProcessTreeHelper$")
		done <- err
	}()

	child := waitAGYTestChild(t, children)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runAGY did not return after cancel")
	}
	assertAGYTestChildExited(t, child.conn, child.pid)
}

func TestStartAGYProcessKillReapsDescendants(t *testing.T) {
	addr, children := startAGYTreeListener(t)
	t.Setenv("QUOSPARR_TEST_AGY_TREE", "hang")
	t.Setenv("QUOSPARR_TEST_AGY_TREE_ADDR", addr)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestAGYProcessTreeHelper$")
	cmd.Env = agyEnv(cmd.Environ(), nil)
	proc, err := startAGYProcess(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	child := waitAGYTestChild(t, children)
	proc.Kill()
	_ = proc.Wait()
	assertAGYTestChildExited(t, child.conn, child.pid)
}
