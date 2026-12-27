package matter

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
)

type healthSignal struct {
	session *session
	node    uint64
}
type healthTask struct {
	node     uint64
	path     string
	paths    []string
	observed uint64
}
type healthResult struct {
	task   healthTask
	values map[string]json.RawMessage
	ok     bool
}

// Probe only controllable light/plug nodes. ICD (sleepy) devices and sensor-only
// nodes remain subscription-driven; ICMP silence is not used to declare a Thread device offline.
func checkTask(nodes map[uint64]rawNode, id uint64) (healthTask, bool) {
	n, ok := nodes[id]
	if !ok {
		return healthTask{}, false
	}
	var rootServers []uint32
	_ = json.Unmarshal(n.attr(0, 29, 1), &rootServers)
	if contains(rootServers, 70) || n.IsBridge && len(n.attr(0, 40, 0)) == 0 {
		return healthTask{}, false
	}
	for _, e := range n.endpoints("") {
		if !e.OnOff {
			continue
		}
		onOff := fmt.Sprintf("%d/6/0", e.ID.Endpoint)
		path := onOff
		paths := []string{onOff}
		if len(n.attr(0, 40, 0)) > 0 {
			path = "0/40/0"
			paths = []string{path, onOff}
		}
		return healthTask{node: id, path: path, paths: paths, observed: n.observed}, true
	}
	return healthTask{}, false
}
func nextCheck(nodes map[uint64]rawNode, last uint64) (uint64, bool) {
	var ids []uint64
	for id := range nodes {
		if _, ok := checkTask(nodes, id); ok {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if len(ids) == 0 {
		return 0, false
	}
	for _, id := range ids {
		if id > last {
			return id, true
		}
	}
	return ids[0], true
}
func (c *Client) checkWorker(ctx context.Context, s *session, tasks <-chan healthTask, results chan<- healthResult) {
	for {
		select {
		case <-ctx.Done():
			return
		case task := <-tasks:
			request, stop := context.WithTimeout(ctx, c.healthTimeout)
			raw, err := s.request(request, "read_attribute", map[string]any{"node_id": task.node, "attribute_path": task.paths})
			stop()
			result := healthResult{task: task}
			if err == nil && json.Unmarshal(raw, &result.values) == nil {
				value := result.values[task.path]
				if task.path == "0/40/0" {
					result.ok = bounded(value, 0, 65535) != nil
				} else {
					result.ok = boolean(value) != nil
				}
			}
			select {
			case results <- result:
			case <-ctx.Done():
				return
			}
		}
	}
}
func updateHealth(nodes map[uint64]rawNode, result healthResult) bool {
	n, ok := nodes[result.task.node]
	if !ok || n.observed != result.task.observed {
		return false
	}
	n.unresponsive = !result.ok
	n.probeHealthy = result.ok
	if result.ok {
		for path, value := range result.values {
			n.Attributes[path] = value
		}
		n.observed++
	}
	nodes[n.ID] = n
	return true
}
