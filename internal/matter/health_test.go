package matter

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"techo5.dev/home/internal/home"
)

func TestHealthOverlayDoesNotReplaceNewerReports(t *testing.T) {
	nodes, _ := decodeNodes(fixture(t))
	const id = 9007199254740993
	task, ok := checkTask(nodes, id)
	if !ok {
		t.Fatal("light not eligible")
	}
	if !updateHealth(nodes, healthResult{task: task}) {
		t.Fatal("failed check ignored")
	}
	e := nodes[id].endpoints("1")[0]
	if e.Available || !e.Unresponsive || e.On == nil || !*e.On {
		t.Fatal("failed read did not mark cached state stale", e)
	}
	original := nodes[id]
	raw, _ := json.Marshal(original)
	if err := apply(nodes, frame{Event: "node_updated", Data: raw}); err != nil {
		t.Fatal(err)
	}
	if !nodes[id].unresponsive {
		t.Fatal("cached full snapshot cleared read failure")
	}
	if err := apply(nodes, frame{Event: "attribute_updated", Data: json.RawMessage(`[9007199254740993,"1/6/0",false]`)}); err != nil {
		t.Fatal(err)
	}
	if updateHealth(nodes, healthResult{task: task}) {
		t.Fatal("old failure overrode newer report")
	}
	e = nodes[id].endpoints("1")[0]
	if !e.Available || e.Unresponsive || *e.On {
		t.Fatal("fresh report did not recover", e)
	}
}
func TestHealthCheckSkipsSensorsAndSleepyNodes(t *testing.T) {
	nodes, _ := decodeNodes(fixture(t))
	n := nodes[9007199254740993]
	n.Attributes["0/29/1"] = json.RawMessage(`[29,40,70]`)
	nodes[n.ID] = n
	if _, ok := checkTask(nodes, n.ID); ok {
		t.Fatal("ICD node actively polled")
	}
	sensor := rawNode{ID: 99, Available: true, Attributes: map[string]json.RawMessage{"1/29/0": json.RawMessage(`[{"0":770}]`), "1/29/1": json.RawMessage(`[1026]`), "1/1026/0": json.RawMessage(`2300`)}}
	nodes = map[uint64]rawNode{99: sensor}
	if _, ok := nextCheck(nodes, 0); ok {
		t.Fatal("sensor-only node polled")
	}
}
func TestReadChecksDetectUnresponsiveAndRecover(t *testing.T) {
	raw := fixture(t)
	var healthy atomic.Bool
	var commands atomic.Int32
	socket := mock(t, greeting, func(ws *websocket.Conn) {
		for {
			r, cmd, err := requestFrame(ws)
			if err != nil {
				return
			}
			switch cmd {
			case "start_listening":
				reply(ws, r.ID, raw)
			case "read_attribute":
				if healthy.Load() {
					reply(ws, r.ID, json.RawMessage(`{"1/6/0":false}`))
				} else {
					ws.WriteJSON(map[string]any{"message_id": r.ID, "error_code": 0})
				}
			case "device_command":
				commands.Add(1)
				reply(ws, r.ID, json.RawMessage(`null`))
			default:
				reply(ws, r.ID, json.RawMessage(`{}`))
			}
		}
	})
	c, _ := New(socket)
	c.healthInterval = 20 * time.Millisecond
	c.healthTimeout = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	state := nextState(t, c, func(s home.Snapshot) bool {
		return s.Online && len(s.Nodes) > 0 && s.Nodes[0].Endpoints[0].Unresponsive
	})
	if state.Nodes[0].Endpoints[0].Available {
		t.Fatal("unresponsive endpoint reported available")
	}
	healthy.Store(true)
	state = nextState(t, c, func(s home.Snapshot) bool {
		return s.Online && len(s.Nodes) > 0 && s.Nodes[0].Endpoints[0].Available && !s.Nodes[0].Endpoints[0].Unresponsive && s.Nodes[0].Endpoints[0].On != nil && !*s.Nodes[0].Endpoints[0].On
	})
	if commands.Load() != 0 {
		t.Fatal("health checker sent control commands")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("health worker blocked shutdown")
	}
}
func TestCommandFailureTriggersReadCheckWithoutReplay(t *testing.T) {
	raw := fixture(t)
	var commands, reads atomic.Int32
	socket := mock(t, greeting, func(ws *websocket.Conn) {
		for {
			r, cmd, err := requestFrame(ws)
			if err != nil {
				return
			}
			switch cmd {
			case "start_listening":
				reply(ws, r.ID, raw)
			case "device_command":
				commands.Add(1)
				ws.WriteJSON(map[string]any{"message_id": r.ID, "error_code": 0, "details": "private setup data"})
			case "read_attribute":
				reads.Add(1)
				ws.WriteJSON(map[string]any{"message_id": r.ID, "error_code": 0})
			default:
				reply(ws, r.ID, json.RawMessage(`{}`))
			}
		}
	})
	c, _ := New(socket)
	c.healthInterval = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	state := nextState(t, c, func(s home.Snapshot) bool { return s.Online })
	err := c.Execute(ctx, home.Operation{Kind: "on", ID: state.Nodes[0].Endpoints[0].ID, On: false})
	if err == nil || !strings.Contains(err.Error(), "Checking device connection") || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	nextState(t, c, func(s home.Snapshot) bool { return s.Online && s.Nodes[0].Endpoints[0].Unresponsive })
	if commands.Load() != 1 || reads.Load() != 1 {
		t.Fatal("command replay or missing read", commands.Load(), reads.Load())
	}
}
func TestExplicitDeviceRejectionDoesNotImplyOffline(t *testing.T) {
	raw := fixture(t)
	socket := mock(t, greeting, func(ws *websocket.Conn) {
		for {
			r, cmd, err := requestFrame(ws)
			if err != nil {
				return
			}
			if cmd == "start_listening" {
				reply(ws, r.ID, raw)
			} else {
				ws.WriteJSON(map[string]any{"message_id": r.ID, "error_code": 0, "status": 129})
			}
		}
	})
	c, _ := New(socket)
	c.healthInterval = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	state := nextState(t, c, func(s home.Snapshot) bool { return s.Online })
	err := c.Execute(ctx, home.Operation{Kind: "on", ID: state.Nodes[0].Endpoints[0].ID})
	if err == nil || !strings.Contains(err.Error(), "rejected") || len(c.trouble) != 0 {
		t.Fatal("rejection misclassified", err)
	}
}
func TestMissingHealthReplyHasBoundedFailure(t *testing.T) {
	raw := fixture(t)
	socket := mock(t, greeting, func(ws *websocket.Conn) {
		for {
			r, cmd, err := requestFrame(ws)
			if err != nil {
				return
			}
			if cmd == "start_listening" {
				reply(ws, r.ID, raw)
			}
		}
	})
	c, _ := New(socket)
	c.healthInterval = 20 * time.Millisecond
	c.healthTimeout = 40 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	nextState(t, c, func(s home.Snapshot) bool { return s.Online && s.Nodes[0].Endpoints[0].Unresponsive })
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed-out read blocked lifecycle")
	}
}
