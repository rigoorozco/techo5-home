package matter

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"

	"techo5.dev/home/internal/home"
)

func fixture(t *testing.T) json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("testdata/nodes.json")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func TestProjection(t *testing.T) {
	nodes, err := decodeNodes(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	bulb := nodes[9007199254740993].endpoints("18446744073709551615")
	if len(bulb) != 2 || bulb[0].ID.Node != 9007199254740993 || bulb[0].ID.Key() != "18446744073709551615/9007199254740993/1" {
		t.Fatal(bulb)
	}
	b := bulb[0]
	if !b.OnOff || !b.Dimming || !b.LevelOnOff || !b.HS || !b.XY || !b.ColorTemperature || b.Level != nil || *b.Hue != 180 || *b.Saturation != 50 || *b.X != 0.5 {
		t.Fatal(b)
	}
	if bulb[1].Dimming || bulb[1].HS || !bulb[1].OnOff {
		t.Fatal(bulb[1])
	}
	bridge := nodes[18446744073709551614].endpoints("1")
	if bridge[1].Available || *bridge[2].Temperature != 21.56 || bridge[3].Humidity != nil || !bridge[3].Sensor || bridge[4].OnOff || bridge[5].OnOff {
		t.Fatal(bridge)
	}
	n := nodes[18446744073709551614]
	n.Parents = nil
	if n.endpoints("1")[1].Available {
		t.Fatal("PartsList ancestor reachability lost")
	}
	n.Parents = map[string]uint16{"1": 2, "2": 1}
	if n.endpoints("1")[1].Available {
		t.Fatal("cyclic topology must fail closed")
	}
}
func TestCapabilitiesAndInvalidValues(t *testing.T) {
	nodes, _ := decodeNodes(fixture(t))
	n := nodes[9007199254740993]
	n.Attributes["1/768/16394"] = json.RawMessage("16")
	n.Attributes["1/768/8"] = json.RawMessage("null")
	n.Attributes["1/8/0"] = json.RawMessage("255")
	e := n.endpoints("1")[0]
	if e.HS || e.XY || !e.ColorTemperature || e.Level != nil || e.ColorMode != nil {
		t.Fatal(e)
	}
	n.Attributes["1/768/16395"] = json.RawMessage("null")
	if n.endpoints("1")[0].ColorTemperature {
		t.Fatal("missing bounds enabled temperature control")
	}
	for _, raw := range []string{`null`, `{}`, `[{"node_id":1}]`, `[{"node_id":1.2,"attributes":{}}]`, `[{"node_id":18446744073709551616,"attributes":{}}]`} {
		if _, err := decodeNodes(json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func TestContactSensorProjection(t *testing.T) {
	n := rawNode{ID: 77, Available: true, Attributes: map[string]json.RawMessage{
		"1/29/0": json.RawMessage(`[{"0":21}]`),
		"1/29/1": json.RawMessage(`[69]`),
		"1/69/0": json.RawMessage(`true`),
	}}
	e := n.endpoints("1")[0]
	if !e.ContactSensor || e.Contact == nil || !*e.Contact || !e.Supported() {
		t.Fatal(e)
	}
	n.Attributes["1/69/0"] = json.RawMessage(`false`)
	e = n.endpoints("1")[0]
	if e.Contact == nil || *e.Contact {
		t.Fatal("closed report not projected", e)
	}
}
func TestDeviceCommands(t *testing.T) {
	nodes, _ := decodeNodes(fixture(t))
	e := nodes[9007199254740993].endpoints("1")[0]
	cases := []struct {
		o       home.Operation
		cluster uint32
		name    string
		key     string
		value   int
	}{
		{home.Operation{Kind: "level", A: 203}, 8, "moveToLevelWithOnOff", "level", 203},
		{home.Operation{Kind: "ct", A: 400}, 768, "moveToColorTemperature", "colorTemperatureMireds", 400},
		{home.Operation{Kind: "hs", A: 180, B: 50}, 768, "moveToHueAndSaturation", "hue", 127},
		{home.Operation{Kind: "xy", A: .5, B: .5}, 768, "moveToColor", "colorX", 32768},
	}
	for _, tc := range cases {
		cluster, name, payload, err := deviceCommand(e, tc.o)
		if err != nil || cluster != tc.cluster || name != tc.name || payload[tc.key] != tc.value {
			t.Fatal(cluster, name, payload, err)
		}
	}
	for _, o := range []home.Operation{{Kind: "level", A: 255}, {Kind: "level", A: math.NaN()}, {Kind: "ct", A: 100}, {Kind: "hs", A: 361, B: 1}, {Kind: "xy", A: 1, B: .1}} {
		if _, _, _, err := deviceCommand(e, o); err == nil {
			t.Fatal(o)
		}
	}
	e.LevelOnOff = false
	_, name, _, _ := deviceCommand(e, home.Operation{Kind: "level", A: 2})
	if name != "moveToLevel" {
		t.Fatal(name)
	}
}
func TestTopologyAndAttributes(t *testing.T) {
	nodes, _ := decodeNodes(fixture(t))
	if err := apply(nodes, frame{Event: "attribute_updated", Data: json.RawMessage(`[9007199254740993,"1/8/0",203]`)}); err != nil {
		t.Fatal(err)
	}
	if *nodes[9007199254740993].endpoints("1")[0].Level != 203 {
		t.Fatal("report lost")
	}
	if err := apply(nodes, frame{Event: "endpoint_removed", Data: json.RawMessage(`{"node_id":9007199254740993,"endpoint_id":2}`)}); err != nil || len(nodes[9007199254740993].endpoints("1")) != 1 {
		t.Fatal(err)
	}
	for _, raw := range []string{`[]`, `[1,"bad",0]`, `[9007199254740993,"1/a/0",0]`} {
		if apply(nodes, frame{Event: "attribute_updated", Data: json.RawMessage(raw)}) == nil {
			t.Fatal(raw)
		}
	}
	if err := apply(nodes, frame{Event: "node_removed", Data: json.RawMessage(`9007199254740993`)}); err != nil || len(nodes) != 1 {
		t.Fatal(err)
	}
	err := CommandError{Code: 1, Reason: "timeout"}
	if !strings.Contains(err.Error(), "IPv6/Thread") {
		t.Fatal(err)
	}
}
