package matter

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"techo5.dev/home/internal/home"
)

// Opt-in host-only test. Always creates a fresh empty fabric; never accepts a
// storage or target socket path, and never commissions or controls accessories.
func TestLocalEmptyBackendRestart(t *testing.T) {
	root := os.Getenv("TECHO5_HOME_TEST_BACKEND_ROOT")
	if root == "" {
		t.Skip("set TECHO5_HOME_TEST_BACKEND_ROOT to an existing pinned host runtime")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal("invalid backend root")
	}
	packageJSON, err := os.ReadFile(filepath.Join(root, "node_modules/matter-server/package.json"))
	if err != nil {
		t.Fatal("backend not prepared")
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(packageJSON, &pkg) != nil || pkg.Version != "1.6.1" {
		t.Fatal("backend version does not match pin")
	}
	dir := t.TempDir()
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "api.sock")
	var previousFabric string
	for i := 0; i < 2; i++ {
		func() {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			child := exec.Command("node", filepath.Join(root, "node_modules/matter-server/dist/esm/bin.js"), "--storage-path", filepath.Join(dir, "empty-fabric"), "--listen-address", socket, "--disable-dashboard", "--disable-ota", "--disable-thread-diagnostics", "--dcl-offline", "--log-level", "error")
			if err = child.Start(); err != nil {
				t.Fatal("could not start host backend")
			}
			done := make(chan error, 1)
			go func() { done <- child.Wait() }()
			defer func() {
				child.Process.Signal(os.Interrupt)
				select {
				case err := <-done:
					if err != nil {
						t.Error("backend shutdown was not clean")
					}
				case <-time.After(4 * time.Second):
					child.Process.Kill()
					<-done
					t.Error("backend shutdown needed kill")
				}
			}()
			c, err := New(socket)
			if err != nil {
				t.Fatal(err)
			}
			stopped := make(chan struct{})
			go func() { c.Run(ctx); close(stopped) }()
			defer func() { cancel(); <-stopped }()
			var snapshot home.Snapshot
			for !snapshot.Online {
				select {
				case snapshot = <-c.Updates():
				case <-ctx.Done():
					t.Fatal("backend did not reach initial snapshot")
				}
			}
			if len(snapshot.Nodes) != 0 {
				t.Fatal("test fabric was not empty")
			}
			if previousFabric != "" && snapshot.Fabric != previousFabric {
				t.Fatal("empty fabric changed across restart")
			}
			previousFabric = snapshot.Fabric
			if i == 0 {
				// Exercise the real API's test-node import using synthetic attributes.
				// Imported commands are no-ops upstream: this tests the wire contract,
				// never Matter transport or accessory behavior.
				var nodes []json.RawMessage
				if json.Unmarshal(fixture(t), &nodes) != nil {
					t.Fatal("invalid fixture")
				}
				dump, _ := json.Marshal(map[string]any{"data": map[string]any{"node": nodes[0]}})
				c.mu.Lock()
				session := c.current
				c.mu.Unlock()
				if _, err := session.request(ctx, "import_test_node", map[string]any{"dump": string(dump)}); err != nil {
					t.Fatal("synthetic import failed")
				}
				populated := nextState(t, c, func(s home.Snapshot) bool { return s.Online && len(s.Nodes) == 1 })
				e := populated.Nodes[0].Endpoints[0]
				if e.ID.Node < 0xfffffffe00000000 || !e.OnOff || !e.Dimming || !e.HS || !e.XY || !e.ColorTemperature {
					t.Fatal("real API projection failed")
				}
				for _, op := range []home.Operation{{Kind: "on", On: false}, {Kind: "level", A: 100}, {Kind: "ct", A: 300}, {Kind: "hs", A: 180, B: 50}, {Kind: "xy", A: .3, B: .3}, {Kind: "remove"}} {
					op.ID = e.ID
					if err := c.Execute(ctx, op); err != nil {
						t.Fatalf("synthetic %s command failed", op.Kind)
					}
				}
				nextState(t, c, func(s home.Snapshot) bool { return s.Online && len(s.Nodes) == 0 })
			}
		}()
	}
}
