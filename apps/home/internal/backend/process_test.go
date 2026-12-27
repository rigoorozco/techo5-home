package backend

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"techo5.dev/home/internal/matter"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv("TECHO5_BACKEND_TEST_CHILD"); mode != "" {
		if mode == "exit" {
			os.Exit(0)
		}
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, syscall.SIGTERM)
		_ = os.WriteFile(os.Getenv("TECHO5_BACKEND_TEST_READY"), []byte("ready"), 0600)
		if mode == "ignore" {
			for {
				<-signals
			}
		}
		<-signals
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func testConfig(t *testing.T) Config {
	t.Helper()
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	os.Mkdir(state, 0700)
	root := filepath.Join(dir, "bundle")
	node := filepath.Join(root, "runtime/usr/bin/node")
	entry := filepath.Join(root, "backend/node_modules/matter-server/dist/esm/bin.js")
	os.MkdirAll(filepath.Dir(node), 0700)
	os.MkdirAll(filepath.Dir(entry), 0700)
	executable, _ := os.Executable()
	if err := os.Symlink(executable, node); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(entry, []byte("fixture"), 0600)
	return Config{Root: root, State: state, Socket: filepath.Join(state, "matter.sock")}
}
func child(t *testing.T, c Config, mode string) *Process {
	t.Helper()
	cmd, lock, err := c.command()
	if err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(c.State, "ready")
	os.Remove(ready)
	cmd.Env = append(cmd.Env, "TECHO5_BACKEND_TEST_CHILD="+mode, "TECHO5_BACKEND_TEST_READY="+ready)
	p, err := start(cmd, lock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Stop)
	if mode != "exit" {
		end := time.Now().Add(2 * time.Second)
		for {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			if time.Now().After(end) {
				t.Fatal("child not ready")
			}
			time.Sleep(time.Millisecond)
		}
	}
	return p
}
func TestSingleOwnerAndGracefulStop(t *testing.T) {
	c := testConfig(t)
	p := child(t, c, "wait")
	if _, err := Start(c); err == nil {
		t.Fatal("second child acquired same fabric")
	}
	p.Stop()
	select {
	case <-p.done:
	default:
		t.Fatal("child not reaped")
	}
	p2 := child(t, c, "wait")
	p2.Stop()
}
func TestKillFallbackIsBounded(t *testing.T) {
	p := child(t, testConfig(t), "ignore")
	p.grace = 20 * time.Millisecond
	start := time.Now()
	p.Stop()
	if time.Since(start) > time.Second {
		t.Fatal("kill fallback exceeded manager grace")
	}
}
func TestConfigurationRejectsUnsafeStateAndSocket(t *testing.T) {
	c := testConfig(t)
	c.Socket = filepath.Join(c.State, "../other.sock")
	if _, err := Start(c); err == nil {
		t.Fatal("socket outside owned state accepted")
	}
	c = testConfig(t)
	os.Chmod(c.State, 0755)
	if _, err := Start(c); err == nil {
		t.Fatal("public state accepted")
	}
	c = testConfig(t)
	os.Symlink(filepath.Join(t.TempDir(), "target"), filepath.Join(c.State, "backend.lock"))
	if _, err := Start(c); err == nil {
		t.Fatal("lock symlink accepted")
	}
}
func TestCommandHasPrivateEnvironmentAndNoRawOutput(t *testing.T) {
	c := testConfig(t)
	os.Setenv("TECHO5_ADDON_API", "must-not-inherit")
	defer os.Unsetenv("TECHO5_ADDON_API")
	cmd, lock, err := c.command()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if strings.Contains(strings.Join(cmd.Env, "\n"), "TECHO5_ADDON_API") || !strings.Contains(strings.Join(cmd.Args, " "), "umask 077") || cmd.Stdout == os.Stdout || cmd.Stderr == os.Stderr {
		t.Fatal("backend leaks environment/output or unsafe umask")
	}
}
func TestRunReportsUnexpectedChildExit(t *testing.T) {
	// A failing child must cancel native work without a restart loop.
	c := testConfig(t)
	os.Remove(filepath.Join(c.Root, "runtime/usr/bin/node"))
	if err := os.Symlink("/bin/false", filepath.Join(c.Root, "runtime/usr/bin/node")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := Run(ctx, c, func(ctx context.Context) error { <-ctx.Done(); return nil })
	if !errors.Is(err, ErrStopped) {
		t.Fatal(err)
	}
}
func TestManagedHostBackend(t *testing.T) {
	root := os.Getenv("TECHO5_HOME_TEST_BACKEND_ROOT")
	if root == "" {
		t.Skip("pinned host runtime opt-in not configured")
	}
	c := testConfig(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(c.Root, "runtime/usr/bin/node"))
	if err = os.Symlink(node, filepath.Join(c.Root, "runtime/usr/bin/node")); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(c.Root, "backend/node_modules"))
	if err = os.Symlink(filepath.Join(root, "node_modules"), filepath.Join(c.Root, "backend/node_modules")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = Run(ctx, c, func(run context.Context) error {
		client, err := matter.New(c.Socket)
		if err != nil {
			return err
		}
		stopped := make(chan struct{})
		go func() { client.Run(run); close(stopped) }()
		defer func() { cancel(); <-stopped }()
		for {
			select {
			case state := <-client.Updates():
				if state.Online {
					if len(state.Nodes) != 0 {
						return errors.New("expected empty managed fabric")
					}
					info, err := os.Stat(c.Socket)
					if err != nil || info.Mode().Perm()&0077 != 0 {
						return errors.New("public backend socket")
					}
					return nil
				}
			case <-run.Done():
				return run.Err()
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}
