package ui

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
	"techo5.dev/home/internal/home"
)

type block = addonapi.Block

func text(s string) block           { return block{Type: "text", Text: s, Size: "body"} }
func button(id, label string) block { return block{Type: "button", ID: id, Label: label} }
func chip(id, label string) block   { return block{Type: "chip", ID: id, Label: label} }
func row(children ...block) block   { return block{Type: "row", Spacing: "small", Children: children} }

// Weighted keys keep their bounds when Shift changes the label's natural width.
// Symmetric padding centers the shorter letter rows within the keyboard.
func keyboardRow(keys ...block) block {
	for i := range keys {
		keys[i].Weight = 1
	}
	if len(keys) < 10 {
		padding := float64(10-len(keys)) / 2
		keys = append([]block{{Type: "spacer", Weight: padding}}, keys...)
		keys = append(keys, block{Type: "spacer", Weight: padding})
	}
	return row(keys...)
}

// Sharing codes use 4-3-4 groups, with two extra five-digit groups for long codes.
// This formats only the scene; Model.Text remains digits for commissioning.
func sharingCodeDisplay(code string) string {
	var groups []string
	for _, size := range []int{4, 3, 4, 5, 5} {
		if len(code) == 0 {
			break
		}
		if size > len(code) {
			size = len(code)
		}
		groups = append(groups, code[:size])
		code = code[size:]
	}
	return strings.Join(groups, "-")
}

func section(heading string, items ...block) addonapi.Section {
	return addonapi.Section{Heading: heading, Items: items}
}
func list(sections ...addonapi.Section) block {
	return block{Type: "list", Spacing: "small", Sections: sections}
}
func short(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max-1]) + "…"
}
func value(label string, v *float64, unit string) block {
	if v == nil {
		return text(label + ": unknown")
	}
	return text(fmt.Sprintf("%s: %.1f%s", label, *v, unit))
}
func stepper(id, label string, v *float64, min, max, step float64, unit string) block {
	if v == nil {
		return text(label + ": unknown; waiting for report")
	}
	if *v < min || *v > max {
		return text(label + ": outside declared limits")
	}
	rounded := math.Round(*v*100) / 100
	if rounded < min {
		rounded = min
	}
	if rounded > max {
		rounded = max
	}
	return block{Type: "stepper", ID: id, Label: label, Value: &rounded, Min: &min, Max: &max, Step: &step, Unit: unit}
}
func (m *Model) Scene() block {
	scene := m.scene()
	scene.ID = m.viewID()
	switch m.Page {
	case "dashboard":
		scene.Bar = []block{{Type: "chip", ID: "devices", Label: "Devices", Icon: "mdi:format-list-bulleted"}}
	case "":
		scene.Bar = []block{{Type: "chip", ID: "dashboard", Label: "Dashboard", Icon: "mdi:view-dashboard"}}
	default:
		scene.Bar = []block{{Type: "chip", ID: "back", Label: "Back", Icon: "mdi:arrow-left"}}
		if m.Page == "rename" || m.Page == "room" {
			scene.Bar = append(scene.Bar, chip("clear", "Clear"), chip("save", "Save"))
		}
	}
	return scene
}
func (m *Model) scene() block {
	status := m.State.Status
	if m.State.Online {
		status = "Matter service connected"
	}
	if !m.State.Online {
		status += " · stale/offline"
	}
	if m.Pending != nil {
		status += " · operation pending"
	}
	notice := m.Notice
	if len(notice) > 900 {
		notice = "Operation failed"
	}
	header := []block{text(status)}
	if m.Page == "detail" || m.Page == "rename" || m.Page == "room" {
		header[0].Size = "small"
		header[0].MaxLines = 1
		if notice == "" {
			notice = "Ready"
		}
		header = append(header, block{Type: "text", Text: short(notice, 80), Size: "small", MaxLines: 1})
	} else if notice != "" {
		header = append(header, text(notice))
	}
	switch m.Page {
	case "dashboard":
		return m.dashboard()
	case "add", "rename", "room":
		title := "Apple Home sharing code"
		if m.Page == "rename" {
			title = "Local device name"
		}
		if m.Page == "room" {
			title = "Local room"
		}
		shown := m.Text
		if m.Page == "add" {
			shown = sharingCodeDisplay(m.Text)
			if shown == "" {
				shown = "—"
			}
		} else if !m.CursorHidden {
			shown += "|"
		}
		if m.Page == "add" {
			header = []block{
				{Type: "text", Text: title + ": " + shown, Size: "body", MaxLines: 1},
				{Type: "text", Text: "Open sharing in Apple Home for an already-networked accessory. Names, rooms and scenes stay separate.", Size: "small", MaxLines: 2},
			}
			if notice != "" {
				header = append(header, block{Type: "text", Text: short(notice, 80), Size: "small", MaxLines: 1})
			}
			actions := []block{{Type: "spacer", Weight: 1}}
			for _, action := range []block{chip("delete", "Delete"), chip("clear", "Clear"), chip("commission", "Add device")} {
				action.Weight = 1
				actions = append(actions, action)
			}
			header = append(header, row(append(actions, block{Type: "spacer", Weight: 1})...))
			for _, digits := range []string{"123", "456", "789", " 0 "} {
				keys := []block{{Type: "spacer", Weight: 1}}
				for _, digit := range digits {
					key := block{Type: "spacer", Weight: 1}
					if digit != ' ' {
						key = chip(fmt.Sprintf("key_%d", digit), fmt.Sprintf("«%c»", digit))
						key.Weight = 1
					}
					keys = append(keys, key)
				}
				header = append(header, row(append(keys, block{Type: "spacer", Weight: 1})...))
			}
			return block{Type: "column", Spacing: "small", Children: header}
		} else {
			// Compact native chips and a plain column keep the entire editor visible.
			header = []block{{Type: "text", Text: title + ": " + shown, Size: "body", MaxLines: 1}}
			if notice != "" {
				header = append(header, block{Type: "text", Text: short(notice, 80), Size: "small", MaxLines: 1})
			}
			var numbers []block
			for i, digit := range "1234567890" {
				key := digit
				if m.Shift {
					key = rune("!@#$%^&*()"[i])
				}
				numbers = append(numbers, chip(fmt.Sprintf("key_%d", key), fmt.Sprintf("%c %c", digit, "!@#$%^&*()"[i])))
			}
			numbers = append([]block{{Type: "spacer", Weight: 1}}, numbers...)
			numbers = append(numbers, block{Type: "spacer", Weight: 1})
			header = append(header, row(numbers...))
			for _, keys := range []string{"qwertyuiop", "asdfghjkl"} {
				if m.Shift {
					keys = strings.ToUpper(keys)
				}
				var buttons []block
				for _, k := range keys {
					buttons = append(buttons, chip(fmt.Sprintf("key_%d", k), string(k)))
				}
				header = append(header, keyboardRow(buttons...))
			}
			letters := "zxcvbnm"
			if m.Shift {
				letters = strings.ToUpper(letters)
			}
			bottom := []block{{Type: "chip", ID: "case", Icon: "mdi:apple-keyboard-shift", Selected: m.Shift}}
			for _, k := range letters {
				bottom = append(bottom, chip(fmt.Sprintf("key_%d", k), string(k)))
			}
			bottom = append(bottom, block{Type: "chip", ID: "delete", Icon: "mdi:backspace-outline"})
			header = append(header, keyboardRow(bottom...))
			header = append(header, row(
				block{Type: "spacer", Weight: 2.5},
				block{Type: "chip", ID: "key_32", Label: "Space", Weight: 5},
				block{Type: "spacer", Weight: 2.5}))
			return block{Type: "column", Spacing: "small", Children: header}
		}
	case "remove":
		e, ok := m.endpoint()
		if !ok {
			return list(section("Device no longer present", header...))
		}
		return list(section("Remove "+short(m.label(e), 40), append(header, text("Remove the entire node and all its endpoints from TECHO5's fabric. Apple Home is independent. No factory reset is sent. If offline, the accessory may retain TECHO5 credentials."), button("confirm_remove", "Remove from TECHO5"))...))
	case "detail":
		return m.detail(header)
	default:
		header = append(header, row(
			block{Type: "chip", ID: "all", Label: "Rooms / all", Selected: !m.Favorites},
			block{Type: "chip", ID: "favorites", Label: "Favorites", Selected: m.Favorites},
			chip("add", "Add device")))
		sections := []addonapi.Section{section("TECHO5 Home", header...)}
		items := m.items()
		offset := m.Offset
		if offset >= len(items) {
			offset = 0
			m.Offset = 0
		}
		end := offset + m.pageSize()
		if end > len(items) {
			end = len(items)
		}
		room := ""
		var group []block
		flush := func() {
			if len(group) > 0 {
				heading := block{Type: "text", Text: short(strings.ToUpper(room), 40), Size: "small", Bold: true}
				sections = append(sections, section("", append([]block{heading}, group...)...))
				group = nil
			}
		}
		for i := offset; i < end; i++ {
			e := items[i]
			r := m.Metadata[e.ID.Key()].Room
			if r == "" {
				r = "Unassigned"
			}
			if room != r {
				flush()
				room = r
			}
			label := m.label(e)
			name := block{Type: "text", Text: short(label, 70), Size: "body", Bold: true, MaxLines: 1}
			state := "Online"
			if !e.Supported() {
				state = "Unsupported device"
			}
			if !e.Available {
				state = "Offline"
			}
			if e.Unresponsive {
				state = "Not responding"
			}
			if !m.State.Online {
				state = "Stale"
			}
			if e.On != nil && e.OnOff {
				if *e.On {
					if e.Available && m.State.Online {
						state += " · on"
					} else {
						state += " · last on"
					}
				} else {
					if e.Available && m.State.Online {
						state += " · off"
					} else {
						state += " · last off"
					}
				}
			}
			content := block{Type: "column", Spacing: "small", Weight: 1, Children: []block{
				name, {Type: "text", Text: state, Size: "small", MaxLines: 1},
			}}
			cardRow := []block{content}
			if m.Metadata[e.ID.Key()].Favorite {
				cardRow = append(cardRow, block{Type: "text", Text: "❤️", Size: "body", MaxLines: 1})
			}
			group = append(group, block{Type: "card", ID: deviceID(e.ID), Spacing: "small", Children: []block{row(cardRow...)}})
		}
		flush()
		if len(items) == 0 {
			message := "No devices yet. Use a current Apple Home sharing code to add an already-networked device."
			if !m.State.Online {
				message = "Matter connection is offline. Devices will appear when it reconnects."
			} else if m.Favorites {
				message = "No favorites yet. Open a device and mark it as a favorite."
			}
			sections = append(sections, section("Devices", text(message)))
		}
		if len(items) > m.pageSize() {
			sections = append(sections, section("Pages", row(button("previous", "Previous"), button("next", "Next"))))
		}
		return list(sections...)
	}
}

func (m *Model) dashboard() block {
	children := []block{}
	if !m.State.Online {
		children = append(children, block{Type: "text", Text: "Matter service offline · showing last reported values", Size: "small", MaxLines: 1})
	} else if m.Notice != "" && m.Pending == nil && m.Notice != "Updated" {
		children = append(children, block{Type: "text", Text: short(m.Notice, 80), Size: "small", MaxLines: 1})
	}
	filters := []block{
		{Type: "chip", ID: "dash_all", Label: "All", Selected: !m.Favorites && m.DashboardRoom == ""},
		{Type: "chip", ID: "dash_favorites", Label: "Favorites", Selected: m.Favorites},
	}
	for _, room := range m.dashboardRooms() {
		filters = append(filters, block{Type: "chip", ID: dashboardRoomID(room), Label: short(room, 24), Selected: m.DashboardRoom == room})
	}
	children = append(children, row(filters...))

	devices := m.dashboardItems()
	if len(devices) == 0 {
		message := "No supported devices yet. Add a Matter accessory to see it here."
		if !m.State.Online {
			message = "Waiting for the Matter service to reconnect."
		} else if m.Favorites {
			message = "No favorites yet. Mark a device as a favorite from its detail view."
		} else if m.DashboardRoom != "" {
			message = "No devices assigned to this room yet."
		}
		children = append(children, text(message))
	} else {
		grid := []block{}
		for start := 0; start < len(devices); start += 3 {
			end := min(start+3, len(devices))
			cards := make([]block, 0, end-start)
			for _, e := range devices[start:end] {
				name := short(m.label(e), 28)
				category := dashboardCategory(e)
				value := m.dashboardValue(e)
				accent := "dim"
				if e.On != nil && *e.On || e.ContactSensor && e.Contact != nil && !*e.Contact {
					accent = "accent"
				}
				content := []block{
					{Type: "text", Text: name, Size: "body", Bold: true, MaxLines: 1},
				}
				if e.OnOff && e.On != nil && e.Available && m.State.Online {
					status := block{Type: "text", Text: category + " · " + value, Size: "small", MaxLines: 1, Weight: 1}
					power := block{Type: "button", ID: deviceID(e.ID), Icon: "mdi:power"}
					content = append(content, row(status, power))
				} else {
					content = append(content, block{Type: "text", Text: category + " · " + value, Size: "small", MaxLines: 1})
				}
				cards = append(cards, block{Type: "card", Accent: accent, Spacing: "small", Weight: 1, Children: content})
			}
			grid = append(grid, row(cards...))
		}
		children = append(children, block{Type: "column", Spacing: "small", Children: grid})
	}
	return block{Type: "column", Spacing: "normal", Children: children}
}

func dashboardCategory(e home.Endpoint) string {
	if e.ContactSensor {
		return "Door sensor"
	}
	for _, typ := range e.Types {
		switch typ {
		case 0x010A, 0x010B:
			return "Smart plug"
		case 0x0100, 0x0101, 0x010C, 0x010D:
			return "Light"
		}
	}
	if e.TemperatureSensor {
		return "Temperature sensor"
	}
	if e.HumiditySensor {
		return "Humidity sensor"
	}
	if e.OnOff {
		return "Switch"
	}
	return "Matter device"
}

func (m *Model) dashboardValue(e home.Endpoint) string {
	if !m.State.Online || !e.Available {
		return "Offline · last state"
	}
	if e.Unresponsive {
		return "Not responding"
	}
	if e.ContactSensor {
		if e.Contact == nil {
			return "Door state unknown"
		}
		if !*e.Contact {
			return "Open"
		}
		return "Closed"
	}
	if e.OnOff {
		if e.On == nil {
			return "State unknown"
		}
		if !*e.On {
			return "Off"
		}
		if e.Dimming && e.Level != nil && e.LevelRange.Max > e.LevelRange.Min {
			return fmt.Sprintf("On · %.0f%%", 100*(*e.Level-e.LevelRange.Min)/(e.LevelRange.Max-e.LevelRange.Min))
		}
		return "On"
	}
	if e.TemperatureSensor {
		if e.Temperature == nil {
			return "Waiting for report"
		}
		return fmt.Sprintf("%.1f °C", *e.Temperature)
	}
	if e.HumiditySensor {
		if e.Humidity == nil {
			return "Waiting for report"
		}
		return fmt.Sprintf("%.0f%%", *e.Humidity)
	}
	if e.Supported() {
		return "Available"
	}
	return "Unsupported device"
}
func (m *Model) detail(header []block) block {
	e, ok := m.endpoint()
	if !ok {
		return list(section("Device no longer present", header...))
	}
	favoriteLabel := "Favorite"
	if m.Metadata[e.ID.Key()].Favorite {
		favoriteLabel = "Unfavorite"
	}
	header = append(header, row(button("favorite", favoriteLabel), button("rename", "Rename"), button("room", "Assign room"), button("remove", "Remove")))
	title := text(short(m.label(e), 40))
	title.Bold = true
	header[0].Text += " | " + header[1].Text
	sections := []addonapi.Section{section("", append([]block{row(title, block{Type: "spacer", Weight: 1}, header[0], block{Type: "spacer"})}, append(header[2:], block{Type: "spacer"})...)...)}
	controls := []block{}
	if !e.Available || !m.State.Online {
		message := "Controls unavailable. Values below may be stale."
		if e.Unresponsive {
			message = "Device not responding. Last reported values may be stale."
		}
		controls = append(controls, text(message))
	} else {
		if e.OnOff {
			label := "State: unknown"
			if e.On != nil {
				if *e.On {
					label = "State: on"
				} else {
					label = "State: off"
				}
			}
			controls = append(controls, row(text(label), block{Type: "spacer", Weight: 1}, block{Type: "button", ID: "toggle", Icon: "mdi:power"}))
		}
		if e.Dimming {
			min, max := brightnessBounds(e)
			controls = append(controls, stepper("level", "Brightness", brightnessPercent(e), min, max, 5, "%"))
		}
		if e.ColorTemperature {
			min, max := kelvinBounds(e)
			controls = append(controls, stepper("ct", "Color temperature (approx.)", colorKelvin(e), min, max, 100, "K"))
		}
		if e.HS {
			controls = append(controls, stepper("hue", "Hue", e.Hue, 0, 360, 1, "°"), stepper("saturation", "Saturation", e.Saturation, 0, 100, 1, "%"))
		}
		if e.XY {
			controls = append(controls, stepper("x", "Color x", e.X, 0, 0.99, 0.01, ""), stepper("y", "Color y", e.Y, 0, 0.99, 0.01, ""))
		}
	}
	if e.Sensor {
		if e.ContactSensor {
			controls = append(controls, valueBool("Door", e.Contact, "Closed", "Open"))
		}
		if e.TemperatureSensor {
			controls = append(controls, value("Temperature", e.Temperature, " °C"))
		}
		if e.HumiditySensor {
			controls = append(controls, value("Humidity", e.Humidity, " %"))
		}
	}
	if !e.Supported() {
		controls = append(controls, text("Unsupported endpoint. No output controls are inferred from its name."))
	}
	if len(controls) == 0 {
		controls = append(controls, text("Waiting for device data"))
	}
	sections = append(sections, section("", controls...))
	return list(sections...)
}

func valueBool(label string, v *bool, trueText, falseText string) block {
	if v == nil {
		return text(label + ": unknown")
	}
	if *v {
		return text(label + ": " + trueText)
	}
	return text(label + ": " + falseText)
}
