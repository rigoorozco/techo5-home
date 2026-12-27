// Package addon connects native API events to the UI model on one controller.
package addon

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
	"techo5.dev/home/internal/home"
	"techo5.dev/home/internal/storage"
	"techo5.dev/home/internal/ui"
)

type API interface {
	SetScene(context.Context, string, addonapi.Block) error
	PatchScene(context.Context, string, string, addonapi.Block) error
	CloseScreen(context.Context) error
	Events() <-chan addonapi.Event
	Done() <-chan struct{}
	Err() error
	Close() error
}
type MetadataStore interface{ Save(storage.Data) error }
type result struct {
	token uint64
	err   error
	save  bool
}

func Run(parent context.Context, api API, backend home.Backend, store MetadataStore, model *ui.Model) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	scenes := make(chan addonapi.Block, 1)
	closePage := make(chan struct{}, 1)
	jobs := make(chan home.Operation, 1)
	saves := make(chan storage.Data, 1)
	results := make(chan result, 4)
	renderErrors := make(chan error, 1)
	exited := make(chan struct{})
	workerExited := make(chan struct{})
	backendExited := make(chan struct{})
	go func() { defer close(backendExited); backend.Run(ctx) }()
	go func() {
		defer close(exited)
		previousID := ""
		for {
			var operation func(context.Context) error
			select {
			case <-ctx.Done():
				return
			case scene := <-scenes:
				operation = func(c context.Context) error {
					var err error
					if scene.ID != "" && scene.ID == previousID {
						err = api.PatchScene(c, addonapi.OnPage, scene.ID, scene)
					} else {
						err = api.SetScene(c, addonapi.OnPage, scene)
					}
					if err == nil {
						previousID = scene.ID
					}
					return err
				}
			case <-closePage:
				operation = api.CloseScreen
			}
			request, stop := context.WithTimeout(ctx, time.Second)
			err := operation(request)
			stop()
			if err != nil {
				select {
				case renderErrors <- err:
				case <-ctx.Done():
				}
				return
			}
		}
	}()
	go func() {
		defer close(workerExited)
		for {
			var r result
			select {
			case <-ctx.Done():
				return
			case op := <-jobs:
				r.token = op.Token
				timeout := 10 * time.Second
				if op.Kind == "commission" {
					timeout = 115 * time.Second
				}
				if op.Kind == "remove" {
					timeout = 40 * time.Second
				}
				request, stop := context.WithTimeout(ctx, timeout)
				r.err = backend.Execute(request, op)
				stop()
				op.Code = ""
			case data := <-saves:
				r.save = true
				r.err = store.Save(data)
			}
			select {
			case results <- r:
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() { cancel(); api.Close(); <-exited; <-workerExited; <-backendExited }()
	publish := func() {
		scene := model.Scene()
		select {
		case <-scenes:
		default:
		}
		scenes <- scene
	}
	effect := func(e ui.Effect) {
		if e.Close {
			select {
			case closePage <- struct{}{}:
			default:
			}
		}
		if e.Operation != nil {
			select {
			case jobs <- *e.Operation:
			default:
				model.Complete(errors.New("Operation queue busy; request was not sent"))
			}
		}
		if e.Save {
			data := storage.Data{}
			for k, v := range model.Metadata {
				data[k] = v
			}
			select {
			case <-saves:
			default:
			}
			saves <- data
		}
	}
	lastOnline := false
	publish()
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-api.Done():
			return api.Err()
		case err := <-renderErrors:
			if ctx.Err() != nil {
				return nil
			}
			return err
		case r := <-results:
			if r.save {
				if r.err != nil {
					model.Notice = "Could not save local metadata; changes are not durable"
				}
			} else if model.Pending != nil && model.Pending.Operation.Token == r.token {
				model.Complete(r.err)
			}
			publish()
		case state := <-backend.Updates():
			if state.Online != lastOnline {
				if state.Online {
					log.Printf("Matter connected: %d nodes", len(state.Nodes))
				} else {
					log.Print("Matter disconnected; cached state is stale")
				}
				lastOnline = state.Online
			}
			model.Update(state)
			publish()
		case now := <-tick.C:
			if model.Tick(now) {
				publish()
			}
		case event, ok := <-api.Events():
			if !ok {
				return api.Err()
			}
			switch event.Event {
			case addonapi.EventShutdown:
				return nil
			case addonapi.EventBack:
				effect(model.Back())
				publish()
			case addonapi.EventTouch:
				var touch addonapi.TouchEvent
				if event.Decode(&touch) == nil && touch.On == addonapi.OnPage {
					effect(model.Touch(touch.ID, time.Now()))
					publish()
				}
			case addonapi.EventChange:
				var change addonapi.ChangeEvent
				if event.Decode(&change) == nil && change.On == addonapi.OnPage {
					if v, ok := change.Number(); ok {
						effect(model.Change(change.ID, v, time.Now()))
						publish()
					}
				}
			}
		}
	}
}
