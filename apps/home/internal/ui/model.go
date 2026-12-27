package ui

import (
	"crypto/sha256"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"techo5.dev/home/internal/home"
	"techo5.dev/home/internal/storage"
)

type Pending struct {
	Operation    home.Operation
	Revision     uint64
	Deadline     time.Time
	Acknowledged bool
}
type Model struct {
	Shift         bool
	Sequence      uint64
	State         home.Snapshot
	Metadata      storage.Data
	Page          string
	Selected      home.ID
	Favorites     bool
	DashboardRoom string
	Offset        int
	Text          string // Sharing codes live only here until dispatched, never in persisted metadata.
	CursorHidden  bool
	CursorNext    time.Time
	Notice        string
	Pending       *Pending
	UpdatedUntil  time.Time
	Width, Height int
}
type Effect struct {
	Operation *home.Operation
	Save      bool
	Close     bool
}

func New(width, height int, data storage.Data) *Model {
	return &Model{Width: width, Height: height, Metadata: data}
}
func (m *Model) label(e home.Endpoint) string {
	if name := m.Metadata[e.ID.Key()].Name; name != "" {
		return name
	}
	return fmt.Sprintf("Device %d · endpoint %d", e.ID.Node, e.ID.Endpoint)
}
func (m *Model) endpoint() (home.Endpoint, bool) { return m.State.Find(m.Selected) }
func (m *Model) Back() Effect {
	m.Text = ""
	if m.Page == "" {
		return Effect{Close: true}
	}
	if m.Page == "dashboard" || m.Page == "detail" || m.Page == "add" {
		m.Page = ""
	} else {
		m.Page = "detail"
	}
	return Effect{}
}
func (m *Model) Update(s home.Snapshot) { m.State = s; m.confirm() }
func (m *Model) confirm() {
	p := m.Pending
	if p == nil || !p.Acknowledged || !m.State.Online || m.State.Revision <= p.Revision {
		return
	}
	e, ok := m.State.Find(p.Operation.ID)
	o := p.Operation
	equal := func(p *float64, v, tolerance float64) bool { return p != nil && math.Abs(*p-v) <= tolerance }
	confirmed := false
	switch o.Kind {
	case "remove":
		confirmed = !ok
	case "commission": // Success is reported separately; nodes arrive via snapshots/events.
		confirmed = true
	case "on":
		confirmed = ok && e.On != nil && *e.On == o.On
	case "level":
		confirmed = ok && equal(e.Level, math.Round(o.A), 0)
	case "ct":
		confirmed = ok && equal(e.Mireds, math.Round(o.A), 0) && (e.ColorMode == nil || *e.ColorMode == 2)
	case "hs":
		confirmed = ok && equal(e.Hue, o.A, 360.0/254) && equal(e.Saturation, o.B, 100.0/254) && (e.ColorMode == nil || *e.ColorMode == 0)
	case "xy":
		confirmed = ok && equal(e.X, o.A, 1.0/65536) && equal(e.Y, o.B, 1.0/65536) && (e.ColorMode == nil || *e.ColorMode == 1)
	}
	if confirmed {
		m.Pending = nil
		m.Notice = "Updated"
		m.UpdatedUntil = time.Now().Add(2 * time.Second)
		if o.Kind == "remove" {
			m.Page = ""
			m.Notice = "Removed from TECHO5. Apple Home remains separate; an offline accessory may retain TECHO5 credentials."
		}
	}
}
func (m *Model) Complete(err error) {
	if m.Pending == nil {
		return
	}
	kind := m.Pending.Operation.Kind
	if err != nil {
		m.Notice = err.Error()
		m.Pending = nil
		return
	}
	m.Pending.Acknowledged = true
	if kind == "commission" {
		m.Pending = nil
		m.Page = ""
		m.Notice = "Commissioning completed. Apple rooms, names and scenes are not imported."
		return
	}
	m.Notice = "Accepted; waiting for an attribute report…"
	m.confirm()
}
func (m *Model) Tick(now time.Time) bool {
	if m.Pending != nil && !now.Before(m.Pending.Deadline) {
		m.Pending = nil
		m.UpdatedUntil = time.Time{}
		m.Notice = "No confirmation before timeout; outcome unknown. Check state before trying again."
		return true
	}
	if !m.UpdatedUntil.IsZero() && !now.Before(m.UpdatedUntil) {
		m.UpdatedUntil = time.Time{}
		m.Notice = ""
		return true
	}
	if m.Page == "rename" || m.Page == "room" {
		if m.CursorNext.IsZero() {
			m.CursorNext = now.Add(800 * time.Millisecond)
		} else if !now.Before(m.CursorNext) {
			m.CursorHidden = !m.CursorHidden
			m.CursorNext = now.Add(800 * time.Millisecond)
			return true
		}
	}
	return false
}
func (m *Model) resetEditorCursor(now time.Time) {
	m.CursorHidden = false
	m.CursorNext = now.Add(800 * time.Millisecond)
}
func (m *Model) begin(o home.Operation, now time.Time) Effect {
	if m.Pending != nil {
		m.Notice = "Wait for the current operation"
		return Effect{}
	}
	if !m.State.Online {
		m.Notice = "Backend unavailable; displayed state is stale"
		return Effect{}
	}
	timeout := 15 * time.Second
	if o.Kind == "commission" {
		timeout = 120 * time.Second
	}
	if o.Kind == "remove" {
		timeout = 45 * time.Second
	}
	// The setup code is passed to the worker, not retained in the pending UI model.
	m.Sequence++
	m.UpdatedUntil = time.Time{}
	o.Token = m.Sequence
	pendingOp := o
	pendingOp.Code = ""
	m.Pending = &Pending{Operation: pendingOp, Revision: m.State.Revision, Deadline: now.Add(timeout)}
	m.Notice = "Working…"
	return Effect{Operation: &o}
}
func (m *Model) Touch(id string, now time.Time) Effect {
	if m.Page == "rename" || m.Page == "room" {
		m.resetEditorCursor(now)
	}
	if strings.HasPrefix(id, "device_") {
		items := m.items()
		if m.Page == "dashboard" {
			items = m.dashboardItems()
		}
		for _, e := range items {
			if deviceID(e.ID) == id {
				if m.Page == "dashboard" && e.OnOff && e.Available && m.State.Online && e.On != nil {
					return m.begin(home.Operation{Kind: "on", ID: e.ID, On: !*e.On}, now)
				}
				m.Selected = e.ID
				m.Page = "detail"
				m.Notice = ""
				break
			}
		}
		return Effect{}
	}

	switch id {
	case "back":
		return m.Back()
	case "dashboard":
		m.Page = "dashboard"
		m.DashboardRoom = ""
	case "devices":
		m.Page = ""
	case "dash_all":
		m.Favorites = false
		m.DashboardRoom = ""
	case "dash_favorites":
		m.Favorites = true
		m.DashboardRoom = ""
	case "all":
		m.Favorites = false
		m.Offset = 0
		m.Page = ""
	case "favorites":
		m.Favorites = true
		m.Offset = 0
		m.Page = ""
	case "next":
		m.Offset += m.pageSize()
	case "previous":
		m.Offset -= m.pageSize()
		if m.Offset < 0 {
			m.Offset = 0
		}
	case "add":
		m.Page = "add"
		m.Text = ""
		m.Notice = ""
	case "case":
		m.Shift = !m.Shift
	case "delete":
		if m.Text != "" {
			r := []rune(m.Text)
			m.Text = string(r[:len(r)-1])
		}
	case "clear":
		m.Text = ""
	case "commission":
		if len(m.Text) != 11 && len(m.Text) != 21 {
			m.Notice = "Enter 11 or 21 digits from a current Apple Home sharing code"
			break
		}
		code := m.Text
		m.Text = ""
		return m.begin(home.Operation{Kind: "commission", Code: code}, now)
	case "favorite":
		if _, ok := m.endpoint(); ok {
			key := m.Selected.Key()
			v := m.Metadata[key]
			v.Favorite = !v.Favorite
			m.Metadata[key] = v
			return Effect{Save: true}
		}
	case "rename":
		m.Page = "rename"
		m.resetEditorCursor(now)
		m.Shift = false
		m.Notice = ""
		m.Text = m.Metadata[m.Selected.Key()].Name
	case "room":
		m.Page = "room"
		m.resetEditorCursor(now)
		m.Shift = false
		m.Notice = ""
		m.Text = m.Metadata[m.Selected.Key()].Room
	case "save":
		if m.Page == "rename" || m.Page == "room" {
			if !storage.ValidText(m.Text) {
				m.Notice = "Use up to 30 printable characters"
				break
			}
			key := m.Selected.Key()
			v := m.Metadata[key]
			if m.Page == "rename" {
				v.Name = storage.Clean(m.Text)
			} else {
				v.Room = storage.Clean(m.Text)
			}
			m.Metadata[key] = v
			m.Text = ""
			m.Page = "detail"
			return Effect{Save: true}
		}
	case "remove":
		m.Page = "remove"
		m.Text = ""
	case "confirm_remove":
		if m.Page == "remove" {
			return m.begin(home.Operation{Kind: "remove", ID: m.Selected}, now)
		}
	case "toggle":
		if e, ok := m.endpoint(); m.Page == "detail" && ok && e.Available && e.OnOff && e.On != nil {
			return m.begin(home.Operation{Kind: "on", ID: m.Selected, On: !*e.On}, now)
		}
	case "on", "off":
		if e, ok := m.endpoint(); m.Page == "detail" && ok && e.Available && e.OnOff {
			return m.begin(home.Operation{Kind: "on", ID: m.Selected, On: id == "on"}, now)
		}
	}
	if strings.HasPrefix(id, "dash_room_") && m.Page == "dashboard" {
		for _, room := range m.dashboardRooms() {
			if dashboardRoomID(room) == id {
				m.DashboardRoom = room
				m.Favorites = false
				break
			}
		}
	}
	if strings.HasPrefix(id, "key_") && (m.Page == "add" || m.Page == "rename" || m.Page == "room") {
		codepoint, err := strconv.Atoi(strings.TrimPrefix(id, "key_"))
		if err != nil || codepoint < 32 || codepoint > 126 {
			return Effect{}
		}
		key := string(rune(codepoint))
		if utf8.RuneCountInString(key) == 1 {
			if m.Page == "add" {
				if key[0] >= '0' && key[0] <= '9' && len(m.Text) < 21 {
					m.Text += key
				}
			} else if utf8.RuneCountInString(m.Text) < 30 {
				m.Text += key
			}
		}
	}
	return Effect{}
}
func (m *Model) Change(id string, v float64, now time.Time) Effect {

	e, ok := m.endpoint()
	if !ok || !e.Available || m.Page != "detail" {
		return Effect{}
	}
	o := home.Operation{ID: m.Selected, A: v}
	switch id {
	case "level":
		if !e.Dimming {
			return Effect{}
		}
		min, max := brightnessBounds(e)
		if math.IsNaN(v) || math.IsInf(v, 0) || v < min || v > max || e.LevelRange.Max <= 0 {
			return Effect{}
		}
		o.Kind = "level"
		o.A = math.Max(e.LevelRange.Min, math.Min(e.LevelRange.Max, math.Round(v*e.LevelRange.Max/100)))
	case "ct":
		if !e.ColorTemperature {
			return Effect{}
		}
		min, max := kelvinBounds(e)
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v < min || v > max {
			return Effect{}
		}
		o.Kind = "ct"
		o.A = math.Max(e.MiredRange.Min, math.Min(e.MiredRange.Max, math.Round(1e6/v)))
	case "hue":
		if !e.HS || e.Saturation == nil {
			return Effect{}
		}
		o.Kind = "hs"
		o.B = *e.Saturation
	case "saturation":
		if !e.HS || e.Hue == nil {
			return Effect{}
		}
		o.Kind = "hs"
		o.A = *e.Hue
		o.B = v
	case "x":
		if !e.XY || e.Y == nil {
			return Effect{}
		}
		o.Kind = "xy"
		o.B = *e.Y
	case "y":
		if !e.XY || e.X == nil {
			return Effect{}
		}
		o.Kind = "xy"
		o.A = *e.X
		o.B = v
	default:
		return Effect{}
	}
	return m.begin(o, now)
}
func (m *Model) items() []home.Endpoint {
	var items []home.Endpoint
	for _, n := range m.State.Nodes {
		for _, e := range n.Endpoints {
			if !m.Favorites || m.Metadata[e.ID.Key()].Favorite {
				items = append(items, e)
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := m.Metadata[items[i].ID.Key()].Room, m.Metadata[items[j].ID.Key()].Room
		if a != b {
			return a < b
		}
		return m.label(items[i]) < m.label(items[j])
	})
	return items
}

func (m *Model) dashboardItems() []home.Endpoint {
	items := m.items()
	filtered := items[:0]
	for _, e := range items {
		if e.Supported() && (m.DashboardRoom == "" || m.Metadata[e.ID.Key()].Room == m.DashboardRoom) {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

func (m *Model) dashboardRooms() []string {
	seen := make(map[string]bool)
	var rooms []string
	for _, n := range m.State.Nodes {
		for _, e := range n.Endpoints {
			if !e.Supported() {
				continue
			}
			room := m.Metadata[e.ID.Key()].Room
			if room != "" && !seen[room] {
				seen[room] = true
				rooms = append(rooms, room)
			}
		}
	}
	sort.Strings(rooms)
	return rooms
}
func (m *Model) pageSize() int {
	if m.Height < 480 || m.Width < 800 {
		return 10
	}
	return 30
}

func deviceID(id home.ID) string {
	digest := sha256.Sum256([]byte(id.Key()))
	return fmt.Sprintf("device_%x", digest[:12])
}

// Reports and operation progress update the same native scene. Navigation gets
// a different identity so only deliberate page changes reset native scrolling.
func (m *Model) viewID() string {
	selection := ""
	if m.Page != "" && m.Page != "add" {
		selection = m.Selected.Key()
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%t/%s/%d", m.Page, selection, m.Favorites, m.DashboardRoom, m.Offset)))
	return fmt.Sprintf("view_%x", digest[:12])
}

func dashboardRoomID(room string) string {
	digest := sha256.Sum256([]byte(room))
	return fmt.Sprintf("dash_room_%x", digest[:8])
}
