package backend

import (
	"context"
	"log"
	"os"
	"strings"
	"time"
)

// A read-only operator prerequisite. The UI runs concurrently and the caller
// starts Node even on timeout, so missing Thread routing cannot block Wi-Fi nodes.
func waitThreadRouting(ctx context.Context) {
	log.Print("Preparing Thread routing; Matter service is starting")
	ready := routingReady(ctx, 90*time.Second, time.Second, func() bool {
		value, err := os.ReadFile("/proc/sys/net/ipv6/conf/wlan0/accept_ra_rt_info_max_plen")
		return err == nil && strings.TrimSpace(string(value)) == "64"
	})
	if ctx.Err() != nil {
		return
	}
	if ready {
		log.Print("Thread route acceptance ready; accessory reachability remains separate")
	} else {
		log.Print("Thread routing prerequisite unavailable; starting Matter with Thread reachability unverified")
	}
}

func routingReady(ctx context.Context, limit, interval time.Duration, read func() bool) bool {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return false
		}
		if read() {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-tick.C:
		}
	}
}
