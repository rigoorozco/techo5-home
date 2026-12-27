// Package backend owns the local Node child within the enrolled add-on lifecycle.
package backend

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
)

var ErrStopped = errors.New("Local Matter service stopped unexpectedly")

type Config struct {
	Root, State, Socket string
	WaitThreadRouting   bool
}
type Process struct {
	cmd   *exec.Cmd
	done  chan struct{}
	once  sync.Once
	grace time.Duration
}

func (c Config) command() (*exec.Cmd, *os.File, error) {
	if !filepath.IsAbs(c.Root) || !filepath.IsAbs(c.State) || c.Socket != filepath.Join(c.State, "matter.sock") {
		return nil, nil, errors.New("invalid private backend configuration")
	}
	info, err := os.Lstat(c.State)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, nil, errors.New("backend state must be a private directory")
	}
	fabric := filepath.Join(c.State, "fabric")
	if err = os.MkdirAll(fabric, 0700); err != nil {
		return nil, nil, err
	}
	info, err = os.Lstat(fabric)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, nil, errors.New("fabric must be a private directory")
	}
	lock, err := os.OpenFile(filepath.Join(c.State, "backend.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, nil, errors.New("another local Matter service owns this state")
	}
	node := filepath.Join(c.Root, "runtime/usr/bin/node")
	entry := filepath.Join(c.Root, "backend/node_modules/matter-server/dist/esm/bin.js")
	for _, path := range []string{node, entry} {
		info, err = os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			lock.Close()
			return nil, nil, errors.New("bundled backend runtime unavailable")
		}
	}
	args := []string{"-c", "umask 077; exec \"$@\"", "techo5-home-matter", node, entry, "--storage-path", fabric, "--listen-address", c.Socket, "--disable-dashboard", "--disable-ota", "--disable-thread-diagnostics", "--dcl-offline", "--log-level", "error"}
	cmd := exec.Command("/bin/sh", args...)
	cmd.Dir = c.State
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + c.State, "TMPDIR=/tmp", "LD_LIBRARY_PATH=" + filepath.Join(c.Root, "runtime/lib") + ":" + filepath.Join(c.Root, "runtime/usr/lib"), "ICU_DATA=" + filepath.Join(c.Root, "runtime/usr/share/icu/78.1")}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard                    // Node may echo sharing codes; never forward raw backend logs.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // Inherit the manager-owned process group and limits.
	cmd.WaitDelay = 3 * time.Second
	return cmd, lock, nil
}
func Start(config Config) (*Process, error) {
	cmd, lock, err := config.command()
	if err != nil {
		return nil, err
	}
	return start(cmd, lock)
}
func start(cmd *exec.Cmd, lock *os.File) (*Process, error) {
	p := &Process{cmd: cmd, done: make(chan struct{}), grace: 3 * time.Second}
	started := make(chan error, 1)
	go func() {
		// Linux parent-death signals belong to the spawning thread. Keep it alive
		// until Wait completes, as the platform manager itself does.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(p.done)
		defer lock.Close()
		err := cmd.Start()
		started <- err
		if err == nil {
			_ = cmd.Wait()
		}
	}()
	if err := <-started; err != nil {
		<-p.done
		return nil, errors.New("could not start bundled Matter service")
	}
	return p, nil
}
func (p *Process) Stop() {
	p.once.Do(func() {
		select {
		case <-p.done:
			return
		default:
		}
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
		timer := time.NewTimer(p.grace)
		defer timer.Stop()
		select {
		case <-p.done:
			return
		case <-timer.C:
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	})
}

// Run cancels native work if Node exits and reaps Node whenever native work ends.
// Restarts belong to the manager's bounded restart policy, never a second retry loop.
func Run(parent context.Context, config Config, work func(context.Context) error) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	return run(ctx, parent, cancel, config, work, waitThreadRouting)
}

func run(ctx, parent context.Context, cancel context.CancelFunc, config Config, work func(context.Context) error, wait func(context.Context)) error {
	result := make(chan error, 1)
	go func() { result <- work(ctx) }()
	ready := make(chan struct{})
	go func() {
		if config.WaitThreadRouting {
			wait(ctx)
		}
		close(ready)
	}()
	select {
	case err := <-result:
		cancel()
		<-ready
		return err
	case <-parent.Done():
		cancel()
		<-ready
		<-result
		return nil
	case <-ready:
	}
	if parent.Err() != nil {
		cancel()
		<-result
		return nil
	}
	process, err := Start(config)
	if err != nil {
		cancel()
		<-result
		return err
	}
	defer process.Stop()
	select {
	case err = <-result:
		return err
	case <-parent.Done():
		cancel()
		process.Stop()
		<-result
		return nil
	case <-process.done:
		cancel()
		<-result
		if parent.Err() != nil {
			return nil
		}
		return ErrStopped
	}
}
