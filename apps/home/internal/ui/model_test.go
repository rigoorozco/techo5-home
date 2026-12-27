package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
	"techo5.dev/home/internal/home"
	"techo5.dev/home/internal/storage"
)

func sample() *Model {
	level, hue, sat, x, y, ct, mode, temp := 203.0, 180.0, 50.0, .3, .3, 400.0, 2.0, 21.5
	on := true
	e := home.Endpoint{ID: home.ID{Fabric: "1", Node: 9007199254740993, Endpoint: 1}, Types: []uint32{0x010D}, Available: true, OnOff: true, Dimming: true, HS: true, XY: true, ColorTemperature: true, Sensor: true, On: &on, Level: &level, Hue: &hue, Saturation: &sat, X: &x, Y: &y, Mireds: &ct, ColorMode: &mode, Temperature: &temp, LevelRange: home.Range{Min: 1, Max: 254}, MiredRange: home.Range{Min: 153, Max: 500}}
	m := New(960, 480, storage.Data{})
	m.State = home.Snapshot{Fabric: "1", Online: true, Status: "Connected", Revision: 1, Nodes: []home.Node{{ID: e.ID.Node, Endpoints: []home.Endpoint{e}}}}
	m.Selected = e.ID
	return m
}
func valid(t *testing.T, m *Model) {
	t.Helper()
	if err := addonapi.ValidScene(addonapi.OnPage, m.Scene(), nil); err != nil {
		t.Fatalf("page %q: %v", m.Page, err)
	}
}
func TestAllScenesAndLimits(t *testing.T) {
	m := sample()
	for _, page := range []string{"", "dashboard", "detail", "add", "rename", "room", "remove"} {
		m.Page = page
		m.Text = strings.Repeat("A", 30)
		valid(t, m)
	}
	m.Pending = &Pending{Deadline: time.Now().Add(time.Minute)}
	m.Page = "detail"
	valid(t, m)
	m.State.Online = false
	valid(t, m)
	m = sample()
	m.Metadata[m.Selected.Key()] = storage.Metadata{Name: strings.Repeat("X", 30), Room: strings.Repeat("Y", 30)}
	m.Page = "remove"
	valid(t, m)
	m.Page = ""
	for i := 2; i < 300; i++ {
		e := m.State.Nodes[0].Endpoints[0]
		e.ID.Endpoint = uint16(i)
		m.State.Nodes[0].Endpoints = append(m.State.Nodes[0].Endpoints, e)
		m.Metadata[e.ID.Key()] = storage.Metadata{Room: fmt.Sprint(i)}
	}
	valid(t, m)
	m.Offset = 290
	valid(t, m)
	m.Width = 480
	m.Height = 320
	valid(t, m)
}

func TestDashboardShowsOnlyReportedDeviceCapabilities(t *testing.T) {
	m := sample()
	m.Page = "dashboard"
	doorOpen := false // Boolean State is FALSE=open for the Matter Contact Sensor type.
	door := home.Endpoint{ID: home.ID{Fabric: "1", Node: 9007199254740993, Endpoint: 2}, Types: []uint32{0x0015}, Available: true, Sensor: true, ContactSensor: true, Contact: &doorOpen}
	plugOff := false
	plug := home.Endpoint{ID: home.ID{Fabric: "1", Node: 9007199254740993, Endpoint: 3}, Types: []uint32{0x010A}, Available: true, OnOff: true, On: &plugOff}
	plugOn := true
	secondPlug := home.Endpoint{ID: home.ID{Fabric: "1", Node: 9007199254740993, Endpoint: 5}, Types: []uint32{0x010A}, Available: true, OnOff: true, On: &plugOn}
	unsupported := home.Endpoint{ID: home.ID{Fabric: "1", Node: 9007199254740993, Endpoint: 4}, Available: true}
	m.State.Nodes[0].Endpoints = append(m.State.Nodes[0].Endpoints, door, plug, unsupported, secondPlug)
	scene := m.Scene()
	valid(t, m)
	raw, _ := json.Marshal(scene)
	for _, text := range []string{"Light", "On · 80%", "Door sensor", "Open", "Smart plug", "Off"} {
		if !strings.Contains(string(raw), text) {
			t.Fatalf("dashboard missing %q: %s", text, raw)
		}
	}
	if strings.Contains(string(raw), "My Home") {
		t.Fatal("dashboard still shows the My Home heading")
	}
	if strings.Contains(string(raw), "Temperature sensor") || strings.Contains(string(raw), "Humidity sensor") {
		t.Fatal("dashboard invented devices that are not in the snapshot")
	}
	if strings.Contains(string(raw), "Matter device") {
		t.Fatal("dashboard included an unsupported endpoint")
	}
	if len(scene.Children) != 2 || scene.Children[0].Type != "row" || scene.Children[1].Type != "column" || scene.Children[1].Spacing != "small" || len(scene.Children[1].Children) != 2 || scene.Children[1].Children[0].Type != "row" || scene.Children[1].Children[1].Type != "row" || len(scene.Children[1].Children[1].Children) != 1 {
		t.Fatal("dashboard tile rows should use the same small gap as tile columns", scene.Children)
	}
	if scene.Children[1].Children[0].Children[0].Spacing != "small" {
		t.Fatal("tile contents should retain their compact internal layout", scene.Children[1].Children[0].Children[0])
	}
	m.Pending = &Pending{Deadline: time.Now().Add(time.Minute)}
	if b, _ := json.Marshal(m.Scene()); strings.Contains(string(b), "Working…") {
		t.Fatal("dashboard still shows the working message")
	}
	m.Pending = nil
	m.UpdatedUntil = time.Now().Add(time.Second)
	if b, _ := json.Marshal(m.Scene()); strings.Contains(string(b), "Updated") {
		t.Fatal("dashboard still shows the updated message")
	}
	m.UpdatedUntil = time.Time{}
	lightAction := findControl(t, scene, deviceID(m.Selected))
	if lightAction.Type != "button" || lightAction.Label != "" || lightAction.Icon != "mdi:power" || !scene.TapTarget(deviceID(m.Selected)) {
		t.Fatal("on light does not have an icon-only power action button", lightAction)
	}
	if _, ok := scene.Find(deviceID(door.ID)); ok || scene.TapTarget(deviceID(door.ID)) {
		t.Fatal("read-only sensor unexpectedly has an action button")
	}
	now := time.Now()
	effect := m.Touch(deviceID(m.Selected), now)
	if effect.Operation == nil || effect.Operation.Kind != "on" || effect.Operation.On || m.Page != "dashboard" {
		t.Fatal("tapping an on light did not request off", effect, m.Page)
	}
	m.Complete(nil)
	updated := m.State
	updated.Revision++
	updated.Nodes[0].Endpoints[0].On = new(bool)
	m.Update(updated)
	if m.Pending != nil || m.dashboardValue(updated.Nodes[0].Endpoints[0]) != "Off" {
		t.Fatal("dashboard did not wait for and show the reported off state")
	}
	effect = m.Touch(deviceID(plug.ID), now)
	if effect.Operation == nil || effect.Operation.Kind != "on" || !effect.Operation.On {
		t.Fatal("tapping an off plug did not request on", effect)
	}
	if action := findControl(t, m.Scene(), deviceID(plug.ID)); action.Label != "" || action.Icon != "mdi:power" {
		t.Fatal("off plug action button does not show the native power icon", action)
	}
	m.Complete(errors.New("synthetic command failure"))
	doorClosed := true
	door.Contact = &doorClosed
	m.State.Nodes[0].Endpoints[1] = door
	raw, _ = json.Marshal(m.Scene())
	if !strings.Contains(string(raw), "Closed") {
		t.Fatal("true Boolean State was not rendered as a closed contact sensor")
	}
	m.Page = ""
	if effect := m.Touch(deviceID(door.ID), time.Now()); effect.Operation != nil || m.Page != "detail" || m.Selected != door.ID {
		t.Fatal("door entry did not open its detail view", effect, m.Page, m.Selected)
	}
}

func TestDashboardNavigationAndRoomFilter(t *testing.T) {
	m := sample()
	second := m.State.Nodes[0].Endpoints[0]
	second.ID.Endpoint = 2
	second.On = nil
	second.Dimming = false
	m.State.Nodes[0].Endpoints = append(m.State.Nodes[0].Endpoints, second)
	m.Metadata[second.ID.Key()] = storage.Metadata{Room: "Study"}
	if m.Touch("dashboard", time.Now()).Operation != nil || m.Page != "dashboard" {
		t.Fatal("dashboard navigation failed")
	}
	roomID := dashboardRoomID("Study")
	m.Touch(roomID, time.Now())
	if m.DashboardRoom != "Study" || len(m.dashboardItems()) != 1 {
		t.Fatal("room filter did not select its devices")
	}
	m.Touch("devices", time.Now())
	if m.Page != "" {
		t.Fatal("device list navigation failed")
	}
}
func TestVisibleCodeAndNoPersistence(t *testing.T) {
	m := sample()
	now := time.Now()
	m.Touch("add", now)
	for _, r := range "12345678901" {
		m.Touch(fmt.Sprintf("key_%d", r), now)
	}
	raw, _ := json.Marshal(m.Scene())
	if !strings.Contains(string(raw), "1234-567-8901") {
		t.Fatal("sharing code not visible in scene")
	}
	valid(t, m)
	effect := m.Touch("commission", now)
	if effect.Operation == nil || effect.Operation.Code != "12345678901" || effect.Operation.Kind != "commission" {
		t.Fatal(effect)
	}
	if m.Text != "" || m.Pending.Operation.Code != "" || len(m.Metadata) != 0 {
		t.Fatal("setup code retained")
	}
	m.Complete(errors.New("Sharing code rejected"))
	if m.Pending != nil {
		t.Fatal("failure stuck")
	}
	m.Text = "12345678901"
	m.Back()
	if m.Text != "" {
		t.Fatal("back retained code")
	}
}
func TestReportAuthoritativePending(t *testing.T) {
	m := sample()
	m.Page = "detail"
	now := time.Now()
	effect := m.Touch("off", now)
	if effect.Operation == nil {
		t.Fatal("no operation")
	}
	e, _ := m.endpoint()
	if e.On == nil || !*e.On {
		t.Fatal("optimistic state changed")
	}
	m.Complete(nil)
	if m.Pending == nil {
		t.Fatal("reply confirmed operation without report")
	}
	next := m.State
	next.Revision++
	off := false
	next.Nodes = []home.Node{{ID: e.ID.Node, Endpoints: []home.Endpoint{e}}}
	next.Nodes[0].Endpoints[0].On = &off
	m.Update(next)
	if m.Pending != nil {
		t.Fatal("report did not confirm")
	}
	effect = m.Change("level", 100, now)
	if effect.Operation == nil {
		t.Fatal("no level operation")
	}
	m.Complete(nil)
	if !m.Tick(now.Add(16*time.Second)) || m.Pending != nil || !strings.Contains(m.Notice, "unknown") {
		t.Fatal("confirmation timeout missing")
	}
	m.State.Online = false
	if effect = m.Touch("on", now); effect.Operation != nil {
		t.Fatal("offline command allowed")
	}
}
func TestReportsBeforeReplyAndColorMode(t *testing.T) {
	m := sample()
	m.Page = "detail"
	now := time.Now()
	m.Change("ct", 1e6/300, now)
	s := m.State
	s.Revision++
	e, _ := m.endpoint()
	ct, mode := 300.0, 0.0
	e.Mireds = &ct
	e.ColorMode = &mode
	s.Nodes = []home.Node{{ID: e.ID.Node, Endpoints: []home.Endpoint{e}}}
	m.Update(s)
	m.Complete(nil)
	if m.Pending == nil {
		t.Fatal("inactive color mode confirmed command")
	}
	mode = 2
	s.Revision++
	m.Update(s)
	if m.Pending != nil {
		t.Fatal("mode report ignored")
	}
	m.Touch("off", now)
	off := false
	e.On = &off
	s.Nodes[0].Endpoints[0] = e
	s.Revision++
	m.Update(s)
	if m.Pending == nil {
		t.Fatal("report alone cleared command before result")
	}
	m.Complete(nil)
	if m.Pending != nil {
		t.Fatal("early report not reconciled")
	}
}
func TestOrganizationAndRemovalConfirmation(t *testing.T) {
	m := sample()
	now := time.Now()
	m.Touch(deviceID(m.Selected), now)
	if m.Page != "detail" {
		t.Fatal(m.Page)
	}
	m.Touch("rename", now)
	m.Text = "Desk lamp"
	if !m.Touch("save", now).Save {
		t.Fatal("rename not persisted")
	}
	m.Touch("room", now)
	m.Text = "Study"
	m.Touch("save", now)
	m.Touch("favorite", now)
	v := m.Metadata[m.Selected.Key()]
	if v.Name != "Desk lamp" || v.Room != "Study" || !v.Favorite {
		t.Fatal(v)
	}
	if m.Touch("confirm_remove", now).Operation != nil {
		t.Fatal("removal bypassed confirmation")
	}
	if m.Touch("remove", now).Operation != nil || m.Page != "remove" {
		t.Fatal("first tap removed node")
	}
	valid(t, m)
	effect := m.Touch("confirm_remove", now)
	if effect.Operation == nil || effect.Operation.Kind != "remove" {
		t.Fatal(effect)
	}
	m.Complete(nil)
	if m.Pending == nil {
		t.Fatal("removal confirmed without node event")
	}
	s := m.State
	s.Revision++
	s.Nodes = nil
	m.Update(s)
	if m.Pending != nil || m.Page != "" {
		t.Fatal("removal not confirmed")
	}
}

func TestStableDeviceSelectionAcrossReordering(t *testing.T) {
	m := sample()
	first := m.Selected
	e, _ := m.endpoint()
	second := e
	second.ID.Endpoint = 2
	m.State.Nodes[0].Endpoints = append(m.State.Nodes[0].Endpoints, second)
	m.Metadata[first.Key()] = storage.Metadata{Name: "Z"}
	m.Metadata[second.ID.Key()] = storage.Metadata{Name: "A"}
	m.Touch(deviceID(first), time.Now())
	if m.Selected != first {
		t.Fatal("sorted list selected another endpoint")
	}
}

func TestEmptyOverviewExplainsConnectionAndSelectedView(t *testing.T) {
	m := sample()
	m.State.Nodes = nil
	m.State.Online = false
	scene := m.Scene()
	valid(t, m)
	raw, _ := json.Marshal(scene)
	if !strings.Contains(string(raw), "Matter connection is offline") || strings.Contains(string(raw), "Use a current Apple Home sharing code") {
		t.Fatal("offline view suggests commissioning instead of reconnecting")
	}
	if !scene.Sections[0].Items[len(scene.Sections[0].Items)-1].Children[0].Selected {
		t.Fatal("all view is not marked selected")
	}
	m.State.Online = true
	m.Touch("favorites", time.Now())
	scene = m.Scene()
	valid(t, m)
	raw, _ = json.Marshal(scene)
	if !strings.Contains(string(raw), "No favorites yet") || !scene.Sections[0].Items[len(scene.Sections[0].Items)-1].Children[1].Selected {
		t.Fatal("favorites view has no distinct empty state/selection")
	}
}

func findControl(t *testing.T, b addonapi.Block, id string) addonapi.Block {
	t.Helper()
	found, ok := b.Find(id)
	if !ok {
		t.Fatalf("missing control %s", id)
	}
	return *found
}
func TestPerceptibleBrightnessAndKelvinControls(t *testing.T) {
	m := sample()
	m.Page = "detail"
	scene := m.Scene()
	valid(t, m)
	level := findControl(t, scene, "level")
	if *level.Value != 80 || *level.Step != 5 || level.Unit != "%" || *level.Max != 100 {
		t.Fatal(level)
	}
	ct := findControl(t, scene, "ct")
	if *ct.Value != 2500 || *ct.Step != 100 || ct.Unit != "K" || *ct.Min != 2000 || *ct.Max != 6500 {
		t.Fatal(ct)
	}
	raw, _ := json.Marshal(scene)
	if strings.Contains(string(raw), "mired") {
		t.Fatal("internal mired control still visible")
	}
	now := time.Now()
	effect := m.Change("level", 85, now)
	if effect.Operation == nil || effect.Operation.A != 216 || effect.Operation.Kind != "level" {
		t.Fatal(effect)
	}
	m.Complete(errors.New("test cancellation"))
	effect = m.Change("ct", 2600, now)
	if effect.Operation == nil || effect.Operation.A != 385 || effect.Operation.Kind != "ct" {
		t.Fatal(effect)
	}
}
func TestControlConversionsHonorLimitsAndUnknownValues(t *testing.T) {
	for _, value := range []float64{0, -100, 1999, 6536} {
		m := sample()
		m.Page = "detail"
		if m.Change("ct", value, time.Now()).Operation != nil {
			t.Fatal("accepted invalid Kelvin", value)
		}
	}
	m := sample()
	m.Page = "detail"
	e, _ := m.endpoint()
	e.LevelRange = home.Range{Min: 10, Max: 200}
	value := 100.0
	e.Level = &value
	m.State.Nodes[0].Endpoints[0] = e
	control := findControl(t, m.Scene(), "level")
	if *control.Value != 50 || *control.Min != 5 {
		t.Fatal(control)
	}
	effect := m.Change("level", 5, time.Now())
	if effect.Operation == nil || effect.Operation.A != 10 {
		t.Fatal(effect)
	}
	m = sample()
	m.Page = "detail"
	m.State.Nodes[0].Endpoints[0].Level = nil
	valid(t, m)
	unknown := m.Scene()
	if _, ok := unknown.Find("level"); ok {
		t.Fatal("unknown brightness treated as a measured value")
	}
}
func TestPendingControlsKeepSceneIdentityAndLayout(t *testing.T) {
	m := sample()
	m.Page = "detail"
	before := m.Scene()
	m.Change("ct", 2600, time.Now())
	pending := m.Scene()
	valid(t, m)
	if before.ID != pending.ID || len(before.Sections[0].Items) != len(pending.Sections[0].Items) || len(before.Sections[1].Items) != len(pending.Sections[1].Items) {
		t.Fatal("pending replaced controls or changed scene identity")
	}
	for _, id := range []string{"level", "ct", "x", "y"} {
		findControl(t, pending, id)
	}
	m.Complete(nil)
	accepted := m.Scene()
	if accepted.ID != before.ID {
		t.Fatal("reply changed view identity")
	}
	m.Back()
	if m.Scene().ID == before.ID {
		t.Fatal("navigation did not create a new view")
	}
}

func TestRoundedKelvinTargetsDoNotAccumulateOffsets(t *testing.T) {
	for _, kelvin := range []float64{2304, 2404, 2506, 2604} {
		m := sample()
		m.Page = "detail"
		mireds := math.Round(1e6 / kelvin)
		m.State.Nodes[0].Endpoints[0].Mireds = &mireds
		control := findControl(t, m.Scene(), "ct")
		expected := math.Round(kelvin/100) * 100
		if *control.Value != expected {
			t.Fatal(kelvin, *control.Value)
		}
		for i := 0; i < 5; i++ {
			effect := m.Change("ct", *control.Value+100, time.Now())
			if effect.Operation == nil {
				t.Fatal("no temperature operation")
			}
			current := effect.Operation.A
			m.State.Nodes[0].Endpoints[0].Mireds = &current
			m.Pending = nil
			next := findControl(t, m.Scene(), "ct")
			if *next.Value != *control.Value+100 {
				t.Fatal("Kelvin offset accumulated", *control.Value, *next.Value)
			}
			control = next
		}
	}
}
func TestOfflineListSeparatesServiceAndLastReportedState(t *testing.T) {
	m := sample()
	m.State.Nodes[0].Endpoints[0].Available = false
	m.State.Nodes[0].Endpoints[0].Unresponsive = true
	raw, _ := json.Marshal(m.Scene())
	view := string(raw)
	if !strings.Contains(view, "Matter service connected") || !strings.Contains(view, "Not responding") || !strings.Contains(view, "last on") {
		t.Fatal("misleading offline state", view)
	}
}

func TestQWERTYEditingAndShift(t *testing.T) {
	for _, page := range []string{"rename", "room"} {
		t.Run(page, func(t *testing.T) {
			m := sample()
			now := time.Now()
			m.Touch(page, now)
			valid(t, m)
			scene := m.Scene()
			if len(scene.Bar) != 3 || scene.Bar[0].ID != "back" || scene.Bar[1].ID != "clear" || scene.Bar[2].ID != "save" {
				t.Fatalf("editor title bar must show Back, Clear, Save: %+v", scene.Bar)
			}
			items := scene.Children
			numbers := -1
			for i, item := range items {
				for _, child := range item.Children {
					if child.ID == "key_49" {
						numbers = i
					}
				}
			}
			if numbers < 0 || numbers+4 >= len(items) {
				t.Fatal("keyboard rows missing")
			}
			bottom := items[numbers+3]
			var bottomIDs []string
			for _, child := range bottom.Children {
				if child.ID != "" {
					bottomIDs = append(bottomIDs, child.ID)
				}
			}
			if got := strings.Join(bottomIDs, ","); got != "case,key_122,key_120,key_99,key_118,key_98,key_110,key_109,delete" {
				t.Fatal("bottom letter row:", got)
			}
			if findControl(t, bottom, "case").Icon != "mdi:apple-keyboard-shift" || findControl(t, bottom, "delete").Icon != "mdi:backspace-outline" {
				t.Fatal("Shift or Delete icon missing")
			}
			spaceRow := items[numbers+4]
			if len(spaceRow.Children) != 3 || spaceRow.Children[0].Weight != 2.5 || spaceRow.Children[1].ID != "key_32" || spaceRow.Children[1].Weight != 5 || spaceRow.Children[2].Weight != 2.5 {
				t.Fatal("Space row must span X through N")
			}
			for _, item := range items {
				for _, child := range item.Children {
					if child.ID == "save" || child.ID == "clear" || child.ID == "key_45" {
						t.Fatal("unexpected control in keyboard", child.ID)
					}
				}
			}
			for r, want := range []string{"qwertyuiop", "asdfghjkl", "zxcvbnm"} {
				var got strings.Builder
				for _, key := range items[numbers+r+1].Children {
					got.WriteString(key.Label)
				}
				if got.String() != want {
					t.Fatalf("letter row: got %q, want %q", got.String(), want)
				}
			}
			for i, digit := range "1234567890" {
				id := fmt.Sprintf("key_%d", digit)
				if got := findControl(t, scene, id).Label; got != fmt.Sprintf("%c %c", digit, "!@#$%^&*()"[i]) {
					t.Fatal(got)
				}
				m.Touch(id, now)
			}
			m.Touch("key_113", now)
			m.Touch("case", now)
			valid(t, m)
			if !findControl(t, m.Scene(), "case").Selected {
				t.Fatal("Shift not selected")
			}
			m.Touch("key_81", now)
			for _, symbol := range "!@#$%^&*()" {
				m.Touch(findControl(t, m.Scene(), fmt.Sprintf("key_%d", symbol)).ID, now)
			}
			if m.Text != "1234567890qQ!@#$%^&*()" {
				t.Fatal(m.Text)
			}
			m.Touch("delete", now)
			if !strings.HasSuffix(m.Text, "(") {
				t.Fatal("Delete did not remove the last character")
			}
			m.Text = strings.Repeat("a", 30)
			m.Touch("key_33", now)
			if len(m.Text) != 30 {
				t.Fatal("keyboard exceeded metadata limit")
			}
			m.Touch("clear", now)
			if m.Text != "" {
				t.Fatal("Clear left text")
			}
			m.Touch("key_81", now)
			if !m.Touch("save", now).Save {
				t.Fatal("metadata not saved")
			}
			metadata := m.Metadata[m.Selected.Key()]
			if page == "rename" && metadata.Name != "Q" || page == "room" && metadata.Room != "Q" {
				t.Fatal(metadata)
			}
			m.Touch(page, now)
			if m.Shift {
				t.Fatal("new editor retained Shift")
			}
		})
	}
}

func TestEditorCursorShowsTrailingSpace(t *testing.T) {
	for _, page := range []string{"rename", "room"} {
		m := sample()
		m.Page = page
		title := "Local device name: "
		if page == "room" {
			title = "Local room: "
		}
		for _, value := range []string{"", "A", "A "} {
			m.Text = value
			valid(t, m)
			if got, want := m.Scene().Children[0].Text, title+value+"|"; got != want {
				t.Fatalf("%s text %q: got %q, want %q", page, value, got, want)
			}
		}
	}
}

func TestEditorCursorBlinksAndResetsOnTouch(t *testing.T) {
	m := sample()
	m.Page = "rename"
	m.Text = "A "
	now := time.Now()
	if m.Tick(now) || m.Tick(now.Add(799*time.Millisecond)) {
		t.Fatal("cursor blinked early")
	}
	if !m.Tick(now.Add(800*time.Millisecond)) || !m.CursorHidden || m.Scene().Children[0].Text != "Local device name: A " {
		t.Fatal("cursor did not hide")
	}
	if !m.Tick(now.Add(1600*time.Millisecond)) || m.CursorHidden || m.Scene().Children[0].Text != "Local device name: A |" {
		t.Fatal("cursor did not reappear after trailing space")
	}
	m.Tick(now.Add(2400 * time.Millisecond))
	m.Touch("key_98", now.Add(2500*time.Millisecond))
	if m.CursorHidden || m.Scene().Children[0].Text != "Local device name: A b|" || m.Tick(now.Add(2900*time.Millisecond)) {
		t.Fatal("typing did not restore and hold the cursor")
	}
	m.Page = "detail"
	if m.Tick(now.Add(4 * time.Second)) {
		t.Fatal("cursor blinked outside editor")
	}
}

func TestKeyboardLayoutDoesNotDependOnShiftLabels(t *testing.T) {
	m := sample()
	m.Page = "rename"
	before := m.Scene()
	m.Touch("case", time.Now())
	after := m.Scene()
	valid(t, m)
	for i, unshifted := range before.Children {
		if unshifted.Type != "row" || len(unshifted.Children) < 7 || len(unshifted.Children) == 12 {
			continue
		}
		shifted := after.Children[i]
		if len(unshifted.Children) != len(shifted.Children) {
			t.Fatal("Shift changed keyboard columns")
		}
		for j, key := range unshifted.Children {
			if key.Weight <= 0 || key.Weight != shifted.Children[j].Weight {
				t.Fatal("keyboard cell width depends on its label")
			}
		}
		if len(unshifted.Children) != 10 {
			first, last := unshifted.Children[0], unshifted.Children[len(unshifted.Children)-1]
			if first.Type != "spacer" || last.Type != "spacer" || first.Weight != last.Weight {
				t.Fatal("short keyboard row lacks symmetric padding")
			}
		}
	}
}

func TestSharingPadLabelsAndNumericLimits(t *testing.T) {
	m := sample()
	now := time.Now()
	m.Touch("add", now)
	for _, digit := range "0123456789" {
		key := findControl(t, m.Scene(), fmt.Sprintf("key_%d", digit))
		if key.Label != fmt.Sprintf("«%c»", digit) {
			t.Fatal(key.Label)
		}
	}
	valid(t, m)
	m.Touch("key_65", now)
	if m.Text != "" {
		t.Fatal("sharing pad accepted a letter")
	}
	m.Touch("commission", now)
	if m.Pending != nil {
		t.Fatal("invalid code dispatched")
	}
	for _, digit := range "1234567890123456789019" {
		m.Touch(fmt.Sprintf("key_%d", digit), now)
	}
	if m.Text != "123456789012345678901" {
		t.Fatal("21-digit limit not enforced")
	}
	valid(t, m)
	m.Touch("delete", now)
	if len(m.Text) != 20 {
		t.Fatal("Delete failed")
	}
	m.Touch("clear", now)
	if m.Text != "" {
		t.Fatal("Clear failed")
	}
}

func TestSharingCodeGroupingAndCenteredActions(t *testing.T) {
	for _, tc := range []struct{ raw, shown string }{
		{"", ""}, {"1234", "1234"}, {"12345", "1234-5"},
		{"1234567", "1234-567"}, {"12345678", "1234-567-8"},
		{"12345678901", "1234-567-8901"},
		{"123456789012345678901", "1234-567-8901-23456-78901"},
	} {
		if got := sharingCodeDisplay(tc.raw); got != tc.shown {
			t.Fatalf("got %q, want %q", got, tc.shown)
		}
	}
	m := sample()
	m.Touch("add", time.Now())
	scene := m.Scene()
	var actions, digits block
	for _, child := range scene.Children {
		if _, ok := child.Find("delete"); ok {
			actions = child
		}
		if _, ok := child.Find("key_49"); ok {
			digits = child
		}
	}
	if len(actions.Children) != 5 || len(digits.Children) != 5 {
		t.Fatal("expected centered five-cell rows")
	}
	for i, cell := range actions.Children {
		if cell.Weight != digits.Children[i].Weight || cell.Type != digits.Children[i].Type {
			t.Fatal("actions do not align with the pad")
		}
	}
	m.Text = "12345678"
	m.Touch("delete", time.Now())
	if sharingCodeDisplay(m.Text) != "1234-567" {
		t.Fatal("Delete left a trailing separator")
	}
	valid(t, m)
}
