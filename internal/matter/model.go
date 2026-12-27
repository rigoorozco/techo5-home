package matter

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"techo5.dev/home/internal/home"
)

// IDs are decoded directly into integers, never through an interface/float64.
type rawNode struct {
	IsBridge     bool `json:"is_bridge"`
	unresponsive bool
	probeHealthy bool
	observed     uint64
	ID           uint64                     `json:"node_id"`
	Available    bool                       `json:"available"`
	Attributes   map[string]json.RawMessage `json:"attributes"`
	Parents      map[string]uint16          `json:"endpoint_parents"`
}

func (n rawNode) attr(ep uint16, cluster, attr uint32) json.RawMessage {
	return n.Attributes[fmt.Sprintf("%d/%d/%d", ep, cluster, attr)]
}
func number(raw json.RawMessage) *float64 {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var n float64
	if json.Unmarshal(raw, &n) != nil {
		return nil
	}
	return &n
}
func bounded(raw json.RawMessage, min, max float64) *float64 {
	n := number(raw)
	if n == nil || *n < min || *n > max {
		return nil
	}
	return n
}
func integer(raw json.RawMessage) uint32 { var n uint32; _ = json.Unmarshal(raw, &n); return n }
func boolean(raw json.RawMessage) *bool {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var b bool
	if json.Unmarshal(raw, &b) != nil {
		return nil
	}
	return &b
}
func contains(values []uint32, n uint32) bool {
	for _, v := range values {
		if v == n {
			return true
		}
	}
	return false
}
func (n rawNode) reachable(ep uint16) bool {
	seen := map[uint16]bool{}
	for ep != 0 {
		if seen[ep] {
			return false
		}
		seen[ep] = true
		if r := boolean(n.attr(ep, 57, 17)); r != nil && !*r {
			return false
		}
		parent, ok := n.Parents[strconv.Itoa(int(ep))]
		if !ok {
			break
		}
		ep = parent
	}
	return (n.Available || n.probeHealthy) && !n.unresponsive
}
func (n rawNode) endpoints(fabric string) []home.Endpoint {
	ids := map[uint16]bool{}
	for path := range n.Attributes {
		parts := strings.Split(path, "/")
		if len(parts) != 3 {
			continue
		}
		id, err := strconv.ParseUint(parts[0], 10, 16)
		if err == nil && id > 0 {
			ids[uint16(id)] = true
		}
	}
	// Schema 15 supplies direct parents. Older snapshots can derive composed parents
	// from PartsList: the closest non-root containing endpoint wins.
	if n.Parents == nil {
		n.Parents = map[string]uint16{}
		for ep := range ids {
			var parts []uint16
			_ = json.Unmarshal(n.attr(ep, 29, 3), &parts)
			for _, child := range parts {
				if child != ep && child != 0 {
					key := strconv.Itoa(int(child))
					previous, ok := n.Parents[key]
					if !ok || ancestor(n, ep, previous) {
						n.Parents[key] = ep
					}
				}
			}
		}
	}
	out := make([]home.Endpoint, 0, len(ids))
	for ep := range ids {
		e := home.Endpoint{ID: home.ID{Fabric: fabric, Node: n.ID, Endpoint: ep}, Available: n.reachable(ep), Unresponsive: n.unresponsive, LevelRange: home.Range{Min: 1, Max: 254}}
		var types []struct {
			Type uint32 `json:"0"`
		}
		_ = json.Unmarshal(n.attr(ep, 29, 0), &types)
		for _, t := range types {
			e.Types = append(e.Types, t.Type)
		}
		var servers []uint32
		_ = json.Unmarshal(n.attr(ep, 29, 1), &servers)
		has := func(c uint32) bool { return contains(servers, c) }
		output := false
		for _, t := range e.Types {
			switch t {
			case 0x100, 0x101, 0x10a, 0x10b, 0x10c, 0x10d:
				output = true
			}
		}
		e.OnOff = output && has(6)
		e.On = boolean(n.attr(ep, 6, 0))
		e.Dimming = output && has(8)
		e.LevelOnOff = integer(n.attr(ep, 8, 65532))&1 != 0 && e.OnOff
		if v := bounded(n.attr(ep, 8, 2), 0, 254); v != nil {
			e.LevelRange.Min = *v
		}
		if v := bounded(n.attr(ep, 8, 3), 0, 254); v != nil {
			e.LevelRange.Max = *v
		}
		if e.LevelRange.Min > e.LevelRange.Max {
			e.Dimming = false
		}
		e.Level = bounded(n.attr(ep, 8, 0), e.LevelRange.Min, e.LevelRange.Max)
		feature := integer(n.attr(ep, 768, 65532))
		caps := integer(n.attr(ep, 768, 16394))
		e.HS = output && has(768) && feature&1 != 0 && caps&1 != 0
		e.XY = output && has(768) && feature&8 != 0 && caps&8 != 0
		e.Mireds = bounded(n.attr(ep, 768, 7), 1, 65279)
		min, max := bounded(n.attr(ep, 768, 16395), 1, 65279), bounded(n.attr(ep, 768, 16396), 1, 65279)
		if min != nil && max != nil && *min <= *max {
			e.MiredRange = home.Range{Min: *min, Max: *max}
			e.ColorTemperature = output && has(768) && feature&16 != 0 && caps&16 != 0
		}
		e.Hue = bounded(n.attr(ep, 768, 0), 0, 254)
		e.Saturation = bounded(n.attr(ep, 768, 1), 0, 254)
		if e.Hue != nil {
			v := *e.Hue * 360 / 254
			e.Hue = &v
		}
		if e.Saturation != nil {
			v := *e.Saturation * 100 / 254
			e.Saturation = &v
		}
		e.X = bounded(n.attr(ep, 768, 3), 0, 65279)
		e.Y = bounded(n.attr(ep, 768, 4), 0, 65279)
		if e.X != nil {
			v := *e.X / 65536
			e.X = &v
		}
		if e.Y != nil {
			v := *e.Y / 65536
			e.Y = &v
		}
		e.ColorMode = bounded(n.attr(ep, 768, 8), 0, 2)
		e.TemperatureSensor = has(1026)
		e.HumiditySensor = has(1029)
		// Matter Contact Sensor device type, backed by the Boolean State cluster.
		e.ContactSensor = hasDeviceType(e.Types, 0x0015) && has(69)
		e.Contact = boolean(n.attr(ep, 69, 0))
		e.Sensor = e.TemperatureSensor || e.HumiditySensor || e.ContactSensor
		if has(1026) {
			e.Temperature = bounded(n.attr(ep, 1026, 0), -27315, 32767)
			if e.Temperature != nil {
				v := *e.Temperature / 100
				e.Temperature = &v
			}
		}
		if has(1029) {
			e.Humidity = bounded(n.attr(ep, 1029, 0), 0, 10000)
			if e.Humidity != nil {
				v := *e.Humidity / 100
				e.Humidity = &v
			}
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID.Endpoint < out[j].ID.Endpoint })
	return out
}

func hasDeviceType(types []uint32, want uint32) bool {
	for _, typ := range types {
		if typ == want {
			return true
		}
	}
	return false
}
func ancestor(n rawNode, child, parent uint16) bool {
	var parts []uint16
	_ = json.Unmarshal(n.attr(parent, 29, 3), &parts)
	for _, p := range parts {
		if p == child {
			return true
		}
	}
	return false
}
func decodeNodes(raw json.RawMessage) (map[uint64]rawNode, error) {
	var list []rawNode
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &list) != nil {
		return nil, errors.New("invalid node snapshot")
	}
	out := map[uint64]rawNode{}
	for _, n := range list {
		if n.ID == 0 || n.Attributes == nil {
			return nil, errors.New("invalid node")
		}
		if _, ok := out[n.ID]; ok {
			return nil, errors.New("duplicate node")
		}
		out[n.ID] = n
	}
	return out, nil
}
