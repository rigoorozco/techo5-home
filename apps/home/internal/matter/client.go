// Package matter adapts the pinned matter-server 1.6.1 schema 15 API.
package matter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"techo5.dev/home/internal/home"
)

var ErrUnavailable = errors.New("Matter backend unavailable; state is stale")
var ErrOutcome = errors.New("Operation interrupted or timed out; outcome unknown. It was not retried")
var errProtocol = errors.New("Malformed Matter API message or incompatible schema")

type CommandError struct {
	Code   int
	Reason string
	Status *int
}

func (e CommandError) Error() string {
	reasons := map[string]string{"not-discovered": "Device not discovered; open a fresh Apple Home sharing window", "passcode-mismatch": "Sharing code rejected; generate a fresh Apple Home code", "invalid-payload": "Invalid Matter sharing code", "attestation-rejected": "Device certificate rejected", "timeout": "Timed out; check pairing mode and IPv6/Thread routes", "other": "Commissioning failed"}
	if v, ok := reasons[e.Reason]; ok {
		return v
	}
	if e.Status != nil {
		return fmt.Sprintf("Device rejected the control (status %d)", *e.Status)
	}
	return fmt.Sprintf("Matter request failed (code %d)", e.Code)
}

type frame struct {
	ID     string          `json:"message_id"`
	Result json.RawMessage `json:"result"`
	Error  *int            `json:"error_code"`
	Status *int            `json:"status"`
	Reason string          `json:"reason"`
	Event  string          `json:"event"`
	Data   json.RawMessage `json:"data"`
}
type response struct {
	value json.RawMessage
	err   error
}
type session struct {
	conn    *websocket.Conn
	write   sync.Mutex
	mu      sync.Mutex
	pending map[string]chan response
	events  chan frame
	done    chan struct{}
	once    sync.Once
	seq     atomic.Uint64
}

func (s *session) close() { s.once.Do(func() { close(s.done); s.conn.Close() }) }
func (s *session) read() {
	defer s.close()
	for {
		kind, raw, err := s.conn.ReadMessage()
		if err != nil || kind != websocket.TextMessage {
			return
		}
		var f frame
		if json.Unmarshal(raw, &f) != nil {
			return
		}
		if f.ID != "" {
			if (f.Error == nil) == (len(f.Result) == 0) {
				return
			}
			s.mu.Lock()
			ch := s.pending[f.ID]
			delete(s.pending, f.ID)
			s.mu.Unlock()
			if ch != nil {
				r := response{value: f.Result}
				if f.Error != nil {
					reason := ""
					switch f.Reason {
					case "not-discovered", "passcode-mismatch", "invalid-payload", "attestation-rejected", "timeout", "other":
						reason = f.Reason
					}
					r.err = CommandError{Code: *f.Error, Reason: reason, Status: f.Status}
				}
				ch <- r
			}
		} else if f.Event != "" && len(f.Data) > 0 {
			select {
			case s.events <- f:
			default:
				return
			} // Drop the session, never silently drop reports.
		} else {
			return
		}
	}
}
func (s *session) request(ctx context.Context, command string, args any) (json.RawMessage, error) {
	id := strconv.FormatUint(s.seq.Add(1), 10)
	ch := make(chan response, 1)
	s.mu.Lock()
	if len(s.pending) >= 64 {
		s.mu.Unlock()
		return nil, ErrUnavailable
	}
	s.pending[id] = ch
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pending, id); s.mu.Unlock() }()
	raw, err := json.Marshal(struct {
		ID      string `json:"message_id"`
		Command string `json:"command"`
		Args    any    `json:"args"`
	}{id, command, args})
	if err != nil {
		return nil, errProtocol
	}
	s.write.Lock()
	select {
	case <-ctx.Done():
		s.write.Unlock()
		return nil, ErrOutcome
	case <-s.done:
		s.write.Unlock()
		return nil, ErrUnavailable
	default:
	}
	deadline := time.Now().Add(2 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	s.conn.SetWriteDeadline(deadline)
	err = s.conn.WriteMessage(websocket.TextMessage, raw)
	s.write.Unlock()
	if err != nil {
		s.close()
		return nil, ErrOutcome
	}
	select {
	case r := <-ch:
		return r.value, r.err
	case <-ctx.Done():
		return nil, ErrOutcome
	case <-s.done:
		return nil, ErrOutcome
	}
}

type Client struct {
	path           string
	mu             sync.Mutex
	current        *session
	state          home.Snapshot
	updates        chan home.Snapshot
	running        atomic.Bool
	trouble        chan healthSignal
	healthInterval time.Duration
	healthTimeout  time.Duration
}

func New(socket string) (*Client, error) {
	if !filepath.IsAbs(socket) || strings.ContainsAny(socket, "\x00\r\n") {
		return nil, errors.New("absolute private Unix socket required")
	}
	return &Client{path: socket, updates: make(chan home.Snapshot, 1), trouble: make(chan healthSignal, 8), healthInterval: 30 * time.Second, healthTimeout: 8 * time.Second}, nil
}
func (c *Client) Updates() <-chan home.Snapshot { return c.updates }
func (c *Client) publish(fabric string, nodes map[uint64]rawNode, online bool, status string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := home.Snapshot{Fabric: fabric, Online: online, Status: status, Revision: c.state.Revision + 1}
	for _, n := range nodes {
		next.Nodes = append(next.Nodes, home.Node{ID: n.ID, Endpoints: n.endpoints(fabric)})
	}
	sort.Slice(next.Nodes, func(i, j int) bool { return next.Nodes[i].ID < next.Nodes[j].ID })
	c.state = next
	select {
	case <-c.updates:
	default:
	}
	c.updates <- next
}
func (c *Client) connect(ctx context.Context) (*session, string, error) {
	d := websocket.Dialer{HandshakeTimeout: 5 * time.Second, NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", c.path)
	}}
	conn, res, err := d.DialContext(ctx, "ws://localhost/ws", nil)
	if res != nil && res.Body != nil {
		res.Body.Close()
	}
	if err != nil {
		return nil, "", ErrUnavailable
	}
	stopHandshake := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopHandshake()
	conn.SetReadLimit(4 << 20)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		conn.Close()
		return nil, "", ErrUnavailable
	}
	var hello struct {
		Schema int    `json:"schema_version"`
		Min    int    `json:"min_supported_schema_version"`
		Fabric uint64 `json:"fabric_id"`
	}
	if json.Unmarshal(raw, &hello) != nil || hello.Schema != 15 || hello.Min < 1 || hello.Min > 15 || hello.Fabric == 0 {
		conn.Close()
		return nil, "", errProtocol
	}
	conn.SetReadDeadline(time.Time{})
	s := &session{conn: conn, pending: map[string]chan response{}, events: make(chan frame, 128), done: make(chan struct{})}
	go s.read()
	return s, strconv.FormatUint(hello.Fabric, 10), nil
}

// Run owns synchronization and reconnect. It never replays device operations.
func (c *Client) Run(ctx context.Context) {
	if !c.running.CompareAndSwap(false, true) {
		return
	}
	defer c.running.Store(false)
	nodes := map[uint64]rawNode{}
	fabric := ""
	backoff := time.Second
	for ctx.Err() == nil {
		c.publish(fabric, nodes, false, "Connecting to local Matter backend…")
		s, f, err := c.connect(ctx)
		if err == nil {
			request, stop := context.WithTimeout(ctx, 10*time.Second)
			raw, e := s.request(request, "start_listening", map[string]any{})
			stop()
			if e == nil {
				var fresh map[uint64]rawNode
				fresh, e = decodeNodes(raw)
				if e == nil {
					nodes = fresh
					fabric = f
					c.mu.Lock()
					c.current = s
					c.mu.Unlock()
					c.publish(fabric, nodes, true, "Connected")
					backoff = time.Second
					e = c.listen(ctx, s, fabric, nodes)
				}
			}
			err = e
			s.close()
			c.mu.Lock()
			if c.current == s {
				c.current = nil
			}
			c.mu.Unlock()
		}
		status := "Disconnected; showing stale state. Reconnecting…"
		if errors.Is(err, errProtocol) {
			status = "Incompatible or malformed Matter API; controls unavailable"
		}
		c.publish(fabric, nodes, false, status)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}
func (c *Client) listen(ctx context.Context, s *session, fabric string, nodes map[uint64]rawNode) error {
	ctx, cancel := context.WithCancel(ctx)
	tasks := make(chan healthTask, 1)
	checks := make(chan healthResult, 1)
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); c.checkWorker(ctx, s, tasks, checks) }()
	defer func() { cancel(); <-workerDone }()
	healthTick := time.NewTicker(c.healthInterval)
	defer healthTick.Stop()
	checking := false
	lastChecked := uint64(0)
	startCheck := func(id uint64) {
		if checking {
			return
		}
		task, ok := checkTask(nodes, id)
		if !ok {
			return
		}
		checking = true
		lastChecked = id
		tasks <- task
	}
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.done:
			return ErrUnavailable
		case <-healthTick.C:
			if !checking {
				if id, ok := nextCheck(nodes, lastChecked); ok {
					startCheck(id)
				}
			}
		case signal := <-c.trouble:
			if signal.session == s {
				startCheck(signal.node)
			}
		case result := <-checks:
			checking = false
			if updateHealth(nodes, result) {
				c.publish(fabric, nodes, true, "Connected")
			}
		case <-heartbeat.C:
			request, stop := context.WithTimeout(ctx, 5*time.Second)
			_, err := s.request(request, "server_info", map[string]any{})
			stop()
			if err != nil {
				return err
			}
		case f := <-s.events:
			if err := apply(nodes, f); err != nil {
				return err
			}
			c.publish(fabric, nodes, true, "Connected")
		}
	}
}
func apply(nodes map[uint64]rawNode, f frame) error {
	switch f.Event {
	case "node_added", "node_updated":
		var n rawNode
		if json.Unmarshal(f.Data, &n) != nil || n.ID == 0 || n.Attributes == nil {
			return errProtocol
		}
		old, exists := nodes[n.ID]
		if exists && f.Event == "node_updated" {
			n.unresponsive, n.probeHealthy, n.observed = old.unresponsive, old.probeHealthy, old.observed
			if !n.Available {
				n.probeHealthy = false
			}
			if n.Available && !old.Available {
				n.unresponsive = false
				n.observed++
			}
		}
		nodes[n.ID] = n
	case "node_removed":
		var id uint64
		if json.Unmarshal(f.Data, &id) != nil {
			return errProtocol
		}
		delete(nodes, id)
	case "attribute_updated":
		var values []json.RawMessage
		if json.Unmarshal(f.Data, &values) != nil || len(values) != 3 {
			return errProtocol
		}
		var id uint64
		var path string
		if json.Unmarshal(values[0], &id) != nil || json.Unmarshal(values[1], &path) != nil {
			return errProtocol
		}
		n, ok := nodes[id]
		if !ok {
			return errProtocol
		}
		parts := strings.Split(path, "/")
		if len(parts) != 3 {
			return errProtocol
		}
		for _, p := range parts {
			if _, err := strconv.ParseUint(p, 10, 32); err != nil {
				return errProtocol
			}
		}
		n.Attributes[path] = values[2]
		n.unresponsive = false
		n.probeHealthy = true
		n.observed++
		nodes[id] = n
	case "endpoint_removed":
		var v struct {
			Node     uint64 `json:"node_id"`
			Endpoint uint16 `json:"endpoint_id"`
		}
		if json.Unmarshal(f.Data, &v) != nil {
			return errProtocol
		}
		n, ok := nodes[v.Node]
		if !ok {
			return errProtocol
		}
		prefix := fmt.Sprintf("%d/", v.Endpoint)
		for p := range n.Attributes {
			if strings.HasPrefix(p, prefix) {
				delete(n.Attributes, p)
			}
		}
		delete(n.Parents, strconv.Itoa(int(v.Endpoint)))
	case "endpoint_added": // Full node_updated must precede this in schema 15.
		var v struct {
			Node     uint64 `json:"node_id"`
			Endpoint uint16 `json:"endpoint_id"`
		}
		if json.Unmarshal(f.Data, &v) != nil {
			return errProtocol
		}
		n, ok := nodes[v.Node]
		if !ok || len(n.attr(v.Endpoint, 29, 0)) == 0 {
			return errProtocol
		}
		// Other documented events (e.g. node_event/server_info_updated) carry no MVP state.
	}
	return nil
}
func (c *Client) Execute(ctx context.Context, op home.Operation) error {
	c.mu.Lock()
	s, state := c.current, c.state
	c.mu.Unlock()
	if s == nil || !state.Online {
		return ErrUnavailable
	}
	if _, ok := ctx.Deadline(); !ok {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 10*time.Second)
		defer stop()
	}
	var command string
	var args any
	if op.Kind == "commission" {
		if len(op.Code) != 11 && len(op.Code) != 21 {
			return errors.New("Enter an 11 or 21 digit Matter sharing code")
		}
		for _, r := range op.Code {
			if r < '0' || r > '9' {
				return errors.New("Invalid sharing code")
			}
		}
		command = "commission_with_code"
		args = map[string]any{"code": op.Code, "network_only": true}
	} else {
		e, ok := state.Find(op.ID)
		if !ok || op.ID.Fabric != state.Fabric {
			return ErrUnavailable
		}
		if op.Kind == "remove" {
			command = "remove_node"
			args = map[string]any{"node_id": op.ID.Node}
		} else {
			if !e.Available {
				return errors.New("Device is offline")
			}
			cluster, name, payload, err := deviceCommand(e, op)
			if err != nil {
				return err
			}
			command = "device_command"
			args = map[string]any{"node_id": op.ID.Node, "endpoint_id": op.ID.Endpoint, "cluster_id": cluster, "command_name": name, "payload": payload}
		}
	}
	_, err := s.request(ctx, command, args)
	if err != nil && command == "device_command" {
		var failed CommandError
		if errors.Is(err, ErrOutcome) || errors.As(err, &failed) && failed.Code == 0 && failed.Status == nil {
			select {
			case c.trouble <- healthSignal{session: s, node: op.ID.Node}:
			default:
			}
			return errors.New("Command not confirmed. Checking device connection; last values may be stale")
		}
	}
	return err
}
func deviceCommand(e home.Endpoint, o home.Operation) (uint32, string, map[string]any, error) {
	valid := func(v, min, max float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= min && v <= max }
	p := map[string]any{"transitionTime": 0, "optionsMask": 0, "optionsOverride": 0}
	switch o.Kind {
	case "on":
		if e.OnOff {
			if o.On {
				return 6, "on", map[string]any{}, nil
			}
			return 6, "off", map[string]any{}, nil
		}
	case "level":
		if e.Dimming && valid(o.A, e.LevelRange.Min, e.LevelRange.Max) {
			p["level"] = int(math.Round(o.A))
			name := "moveToLevel"
			if e.LevelOnOff {
				name = "moveToLevelWithOnOff"
			}
			return 8, name, p, nil
		}
	case "ct":
		if e.ColorTemperature && valid(o.A, e.MiredRange.Min, e.MiredRange.Max) {
			p["colorTemperatureMireds"] = int(math.Round(o.A))
			return 768, "moveToColorTemperature", p, nil
		}
	case "hs":
		if e.HS && valid(o.A, 0, 360) && valid(o.B, 0, 100) {
			p["hue"] = int(math.Round(o.A * 254 / 360))
			p["saturation"] = int(math.Round(o.B * 254 / 100))
			return 768, "moveToHueAndSaturation", p, nil
		}
	case "xy":
		if e.XY && valid(o.A, 0, 65279.0/65536) && valid(o.B, 0, 65279.0/65536) {
			p["colorX"] = int(math.Round(o.A * 65536))
			p["colorY"] = int(math.Round(o.B * 65536))
			return 768, "moveToColor", p, nil
		}
	}
	return 0, "", nil, errors.New("Unsupported control or value outside device limits")
}
