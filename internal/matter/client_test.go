package matter

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"techo5.dev/home/internal/home"
)

func mock(t *testing.T, hello string, handler func(*websocket.Conn)) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "api.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	upgrader := websocket.Upgrader{}
	server := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" {
			http.NotFound(w, r)
			return
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		ws.SetReadDeadline(time.Now().Add(8 * time.Second))
		if hello != "" && ws.WriteMessage(websocket.TextMessage, []byte(hello)) != nil {
			return
		}
		handler(ws)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return socket
}

const greeting = `{"schema_version":15,"min_supported_schema_version":11,"fabric_id":18446744073709551615}`

func requestFrame(ws *websocket.Conn) (frame, string, error) {
	var r struct {
		ID      string          `json:"message_id"`
		Command string          `json:"command"`
		Args    json.RawMessage `json:"args"`
	}
	_, raw, err := ws.ReadMessage()
	if err == nil {
		err = json.Unmarshal(raw, &r)
	}
	return frame{ID: r.ID, Data: r.Args}, r.Command, err
}
func reply(ws *websocket.Conn, id string, raw json.RawMessage) {
	ws.WriteJSON(map[string]any{"message_id": id, "result": raw})
}
func nextState(t *testing.T, c *Client, predicate func(home.Snapshot) bool) home.Snapshot {
	t.Helper()
	timer := time.NewTimer(6 * time.Second)
	defer timer.Stop()
	for {
		select {
		case s := <-c.Updates():
			if predicate(s) {
				return s
			}
		case <-timer.C:
			t.Fatal("state deadline")
			return home.Snapshot{}
		}
	}
}
func TestSchemaCheck(t *testing.T) {
	for _, hello := range []string{`{}`, `null`, `{"schema_version":16,"min_supported_schema_version":11,"fabric_id":1}`, `{"schema_version":15,"min_supported_schema_version":16,"fabric_id":1}`} {
		socket := mock(t, hello, func(ws *websocket.Conn) {})
		c, _ := New(socket)
		s, _, err := c.connect(context.Background())
		if s != nil {
			s.close()
		}
		if err == nil {
			t.Fatal(hello)
		}
	}
}
func TestCorrelatedOutOfOrderAndRedactedErrors(t *testing.T) {
	firstRead := make(chan struct{})
	socket := mock(t, greeting, func(ws *websocket.Conn) {
		first, _, err := requestFrame(ws)
		if err != nil {
			return
		}
		close(firstRead)
		second, _, err := requestFrame(ws)
		if err != nil {
			return
		}
		reply(ws, second.ID, json.RawMessage(`2`))
		reply(ws, first.ID, json.RawMessage(`1`))
		third, _, err := requestFrame(ws)
		if err != nil {
			return
		}
		ws.WriteJSON(map[string]any{"message_id": third.ID, "error_code": 1, "details": "private setup code 12345678901", "reason": "timeout"})
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	})
	c, _ := New(socket)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s, _, err := c.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	first := make(chan response, 1)
	go func() { v, e := s.request(ctx, "first", nil); first <- response{v, e} }()
	// Wait until request registration, ensuring the first ID is already allocated.
	<-firstRead
	second, e := s.request(ctx, "second", nil)
	one := <-first
	if e != nil || one.err != nil || string(second) != "2" || string(one.value) != "1" {
		t.Fatal(string(second), one, e)
	}
	_, e = s.request(ctx, "commission_with_code", nil)
	if e == nil || strings.Contains(e.Error(), "12345678901") || !strings.Contains(e.Error(), "Thread") {
		t.Fatal(e)
	}
}
func TestTimeoutDoesNotCompleteLaterRequest(t *testing.T) {
	socket := mock(t, greeting, func(ws *websocket.Conn) {
		first, _, err := requestFrame(ws)
		if err != nil {
			return
		}
		second, _, err := requestFrame(ws)
		if err != nil {
			return
		}
		reply(ws, first.ID, json.RawMessage(`"late"`))
		reply(ws, second.ID, json.RawMessage(`"current"`))
		for {
			if _, _, e := ws.ReadMessage(); e != nil {
				return
			}
		}
	})
	c, _ := New(socket)
	s, _, err := c.connect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	_, err = s.request(ctx, "slow", nil)
	cancel()
	if err != ErrOutcome {
		t.Fatal(err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	raw, err := s.request(ctx, "next", nil)
	if err != nil || string(raw) != `"current"` {
		t.Fatal(string(raw), err)
	}
}
func TestReconnectResynchronizesAndNeverReplays(t *testing.T) {
	raw := fixture(t)
	var connections, commands atomic.Int32
	socket := mock(t, greeting, func(ws *websocket.Conn) {
		connection := connections.Add(1)
		r, command, err := requestFrame(ws)
		if err != nil || command != "start_listening" {
			return
		}
		if connection == 1 {
			reply(ws, r.ID, raw)
		} else {
			reply(ws, r.ID, json.RawMessage(`[]`))
		}
		for {
			r, command, err = requestFrame(ws)
			if err != nil {
				return
			}
			if command == "device_command" {
				commands.Add(1)
				return
			}
			reply(ws, r.ID, json.RawMessage(`{}`))
		}
	})
	c, _ := New(socket)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	state := nextState(t, c, func(s home.Snapshot) bool { return s.Online })
	id := state.Nodes[0].Endpoints[0].ID
	opctx, stop := context.WithTimeout(ctx, time.Second)
	err := c.Execute(opctx, home.Operation{Kind: "on", ID: id, On: false})
	stop()
	if err == nil {
		t.Fatal("lost response treated as success")
	}
	state = nextState(t, c, func(s home.Snapshot) bool { return s.Online && len(s.Nodes) == 0 })
	if state.Fabric != "18446744073709551615" {
		t.Fatal(state)
	}
	if commands.Load() != 1 || connections.Load() < 2 {
		t.Fatal(commands.Load(), connections.Load())
	}
	if err = c.Execute(ctx, home.Operation{Kind: "on", ID: id, On: true}); err == nil {
		t.Fatal("stale endpoint survived resync")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdown blocked")
	}
}
func TestReportsAndMalformedReconnect(t *testing.T) {
	raw := fixture(t)
	var connections atomic.Int32
	send := make(chan struct{})
	socket := mock(t, greeting, func(ws *websocket.Conn) {
		n := connections.Add(1)
		r, _, err := requestFrame(ws)
		if err != nil {
			return
		}
		reply(ws, r.ID, raw)
		if n == 1 {
			<-send
			ws.WriteMessage(websocket.TextMessage, []byte(`{"event":"attribute_updated","data":[9007199254740993,"1/8/0",200]}`))
			r, _, err = requestFrame(ws)
			if err != nil {
				return
			}
			reply(ws, r.ID, json.RawMessage(`{}`))
			ws.WriteMessage(websocket.TextMessage, []byte(`{"event":"attribute_updated","data":[]}`))
		}
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	})
	c, _ := New(socket)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	nextState(t, c, func(s home.Snapshot) bool { return s.Online })
	close(send)
	s := nextState(t, c, func(s home.Snapshot) bool { return s.Online && s.Nodes[0].Endpoints[0].Level != nil })
	if *s.Nodes[0].Endpoints[0].Level != 200 {
		t.Fatal(s)
	}
	// Send a harmless read so the mock can inject a malformed event after the report.
	c.mu.Lock()
	session := c.current
	c.mu.Unlock()
	req, stop := context.WithTimeout(ctx, time.Second)
	session.request(req, "server_info", nil)
	stop()
	nextState(t, c, func(s home.Snapshot) bool { return !s.Online })
	nextState(t, c, func(s home.Snapshot) bool { return s.Online && s.Nodes[0].Endpoints[0].Level == nil })
}
func TestCommissionAndRemoveWireContract(t *testing.T) {
	raw := fixture(t)
	seen := make(chan string, 2)
	socket := mock(t, greeting, func(ws *websocket.Conn) {
		r, _, err := requestFrame(ws)
		if err != nil {
			return
		}
		reply(ws, r.ID, raw)
		for {
			r, command, err := requestFrame(ws)
			if err != nil {
				return
			}
			seen <- command + ":" + string(r.Data)
			reply(ws, r.ID, json.RawMessage(`null`))
		}
	})
	c, _ := New(socket)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	go c.Run(ctx)
	s := nextState(t, c, func(s home.Snapshot) bool { return s.Online })
	if err := c.Execute(ctx, home.Operation{Kind: "commission", Code: "12345678901"}); err != nil {
		t.Fatal(err)
	}
	wire := <-seen
	if !strings.Contains(wire, `"network_only":true`) || !strings.HasPrefix(wire, "commission_with_code:") {
		t.Fatal(wire)
	}
	if err := c.Execute(ctx, home.Operation{Kind: "remove", ID: s.Nodes[0].Endpoints[0].ID}); err != nil {
		t.Fatal(err)
	}
	wire = <-seen
	if wire != `remove_node:{"node_id":9007199254740993}` {
		t.Fatal(wire)
	}
}

func TestCancellationDuringHello(t *testing.T) {
	connected := make(chan struct{})
	socket := mock(t, "", func(ws *websocket.Conn) {
		close(connected)
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	})
	c, _ := New(socket)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	<-connected
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdown blocked during initial hello")
	}
}
