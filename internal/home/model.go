// Package home contains the UI's backend-independent device model.
package home

import (
	"context"
	"fmt"
)

type ID struct {
	Fabric   string
	Node     uint64
	Endpoint uint16
}

func (id ID) Key() string { return fmt.Sprintf("%s/%d/%d", id.Fabric, id.Node, id.Endpoint) }

type Range struct{ Min, Max float64 }
type Endpoint struct {
	TemperatureSensor, HumiditySensor, ContactSensor            bool
	ID                                                          ID
	Types                                                       []uint32
	Available                                                   bool
	Unresponsive                                                bool
	LevelOnOff                                                  bool
	OnOff, Dimming, HS, XY, ColorTemperature, Sensor            bool
	On, Contact                                                 *bool
	Level, Hue, Saturation, X, Y, Mireds, Temperature, Humidity *float64
	LevelRange, MiredRange                                      Range
	ColorMode                                                   *float64
}

func (e Endpoint) Supported() bool {
	return e.OnOff || e.Dimming || e.HS || e.XY || e.ColorTemperature || e.Temperature != nil || e.Humidity != nil || e.ContactSensor || e.Sensor
}

type Node struct {
	ID        uint64
	Endpoints []Endpoint
}
type Snapshot struct {
	Fabric   string
	Online   bool
	Status   string
	Nodes    []Node
	Revision uint64
}

func (s Snapshot) Find(id ID) (Endpoint, bool) {
	for _, n := range s.Nodes {
		for _, e := range n.Endpoints {
			if e.ID == id {
				return e, true
			}
		}
	}
	return Endpoint{}, false
}

type Operation struct {
	Token uint64
	ID    ID
	Kind  string
	A, B  float64
	On    bool
	Code  string
}
type Backend interface {
	Run(context.Context)
	Updates() <-chan Snapshot
	Execute(context.Context, Operation) error
}
