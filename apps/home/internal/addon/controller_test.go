package addon

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
	"techo5.dev/home/internal/home"
	"techo5.dev/home/internal/storage"
	"techo5.dev/home/internal/ui"
)

type fakeAPI struct {
	events  chan addonapi.Event
	done    chan struct{}
	scenes  chan addonapi.Block
	closed  chan struct{}
	block   bool
	sets    atomic.Int64
	patches atomic.Int64
}

func (f *fakeAPI) SetScene(ctx context.Context, _ string, b addonapi.Block) error {
	f.sets.Add(1)
	return f.sendScene(ctx, b)
}
func (f *fakeAPI) PatchScene(ctx context.Context, _ string, id string, b addonapi.Block) error {
	f.patches.Add(1)
	return f.sendScene(ctx, b)
}
func (f *fakeAPI) sendScene(ctx context.Context, b addonapi.Block) error {
	if err := addonapi.ValidScene(addonapi.OnPage, b, nil); err != nil {
		return err
	}
	if f.block {
		<-ctx.Done()
		return ctx.Err()
	}
	select {
	case f.scenes <- b:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (f *fakeAPI) CloseScreen(context.Context) error { f.closed <- struct{}{}; return nil }
func (f *fakeAPI) Events() <-chan addonapi.Event     { return f.events }
func (f *fakeAPI) Done() <-chan struct{}             { return f.done }
func (f *fakeAPI) Err() error                        { return nil }
func (f *fakeAPI) Close() error                      { return nil }

type backend struct {
	updates    chan home.Snapshot
	started    chan struct{}
	stopped    chan struct{}
	operations chan home.Operation
}

func (b *backend) Run(ctx context.Context)       { close(b.started); <-ctx.Done(); close(b.stopped) }
func (b *backend) Updates() <-chan home.Snapshot { return b.updates }
func (b *backend) Execute(ctx context.Context, o home.Operation) error {
	b.operations <- o
	<-ctx.Done()
	return ctx.Err()
}

type store struct {
	mu   sync.Mutex
	data storage.Data
}

func (s *store) Save(data storage.Data) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = data
	return nil
}
func harness() (*fakeAPI, *backend) {
	return &fakeAPI{events: make(chan addonapi.Event, 10), done: make(chan struct{}), scenes: make(chan addonapi.Block, 10), closed: make(chan struct{}, 1)}, &backend{updates: make(chan home.Snapshot, 1), started: make(chan struct{}), stopped: make(chan struct{}), operations: make(chan home.Operation, 1)}
}
func sendTouch(f *fakeAPI, id string) {
	raw, _ := json.Marshal(addonapi.TouchEvent{On: "page", ID: id})
	f.events <- addonapi.Event{Event: addonapi.EventTouch, Data: raw}
}
func TestNativeNavigationAndShutdown(t *testing.T) {
	f, b := harness()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, f, b, &store{}, ui.New(960, 480, storage.Data{})) }()
	select {
	case <-f.scenes:
	case <-ctx.Done():
		t.Fatal("initial scene missing")
	}
	sendTouch(f, "add")
	f.events <- addonapi.Event{Event: addonapi.EventBack}
	f.events <- addonapi.Event{Event: addonapi.EventBack}
	select {
	case <-f.closed:
	case <-ctx.Done():
		t.Fatal("back did not close page")
	}
	f.events <- addonapi.Event{Event: addonapi.EventShutdown}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("shutdown blocked")
	}
	select {
	case <-b.stopped:
	default:
		t.Fatal("backend not joined")
	}
}
func TestShutdownDuringRenderingAndCommissioning(t *testing.T) {
	f, b := harness()
	f.block = true
	model := ui.New(960, 480, storage.Data{})
	model.State = home.Snapshot{Online: true}
	model.Page = "add"
	model.Text = "12345678901"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, f, b, &store{}, model) }()
	sendTouch(f, "commission")
	select {
	case op := <-b.operations:
		if op.Kind != "commission" {
			t.Fatal(op.Kind)
		}
	case <-ctx.Done():
		t.Fatal("no commissioning work")
	}
	f.events <- addonapi.Event{Event: addonapi.EventShutdown}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("shutdown blocked on network/render worker")
	}
}

func TestReportsAndPendingUsePatchesWithinDetail(t *testing.T) {
	f, b := harness()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	id := home.ID{Fabric: "1", Node: 1, Endpoint: 1}
	on := true
	level := 200.0
	state := home.Snapshot{Fabric: "1", Online: true, Status: "Connected", Revision: 1, Nodes: []home.Node{{ID: 1, Endpoints: []home.Endpoint{{ID: id, Available: true, OnOff: true, Dimming: true, On: &on, Level: &level, LevelRange: home.Range{Min: 1, Max: 254}}}}}}
	model := ui.New(960, 480, storage.Data{})
	model.State = state
	model.Page = "detail"
	model.Selected = id
	done := make(chan error, 1)
	go func() { done <- Run(ctx, f, b, &store{}, model) }()
	var initial addonapi.Block
	select {
	case initial = <-f.scenes:
	case <-ctx.Done():
		t.Fatal("no initial scene")
	}
	state.Revision++
	b.updates <- state
	select {
	case scene := <-f.scenes:
		if scene.ID != initial.ID {
			t.Fatal("report changed view")
		}
	case <-ctx.Done():
		t.Fatal("no report render")
	}
	if f.sets.Load() != 1 || f.patches.Load() != 1 {
		t.Fatal("report reset scene instead of patching", f.sets.Load(), f.patches.Load())
	}
	sendTouch(f, "off")
	select {
	case <-b.operations:
	case <-ctx.Done():
		t.Fatal("no pending operation")
	}
	select {
	case scene := <-f.scenes:
		if _, ok := scene.Find("level"); !ok {
			t.Fatal("pending removed controls")
		}
	case <-ctx.Done():
		t.Fatal("no pending render")
	}
	if f.sets.Load() != 1 {
		t.Fatal("pending reset native scroll")
	}
	f.events <- addonapi.Event{Event: addonapi.EventShutdown}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("shutdown timed out")
	}
}
