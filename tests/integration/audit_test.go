package integration

import (
	"fmt"
	"io"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestDesktopCoreAudit(t *testing.T) {
	if testing.Short() {
		t.Skip("loopback audit")
	}
	token := newToken(t)
	h := newHarness(t, map[string]string{"audit": token})
	payload := strings.Repeat("x", 1024)
	port := local(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, payload) })
	directClient := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
	defer directClient.CloseIdleConnections()
	direct := fmt.Sprintf("http://127.0.0.1:%d", port)
	events, done, stop := h.start(t, "audit", token, port)
	tunneled := event(t, events, "connected").PublicURL

	sample := func(client *http.Client, address string) time.Duration {
		t.Helper()
		now := time.Now()
		res, err := client.Get(address)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err != nil || res.StatusCode != 200 || string(body) != payload {
			t.Fatalf("audit response: status=%d bytes=%d error=%v", res.StatusCode, len(body), err)
		}
		return time.Since(now)
	}

	const samples = 400
	directTimes := make([]time.Duration, samples)
	tunnelTimes := make([]time.Duration, samples)
	deltas := make([]time.Duration, samples)
	for range 20 {
		sample(directClient, direct)
		sample(h.client, tunneled)
	}
	for i := range samples {
		if i%2 == 0 {
			directTimes[i], tunnelTimes[i] = sample(directClient, direct), sample(h.client, tunneled)
		} else {
			tunnelTimes[i], directTimes[i] = sample(h.client, tunneled), sample(directClient, direct)
		}
		deltas[i] = tunnelTimes[i] - directTimes[i]
	}
	p95 := func(times []time.Duration) time.Duration {
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		return times[samples*95/100-1].Round(time.Microsecond)
	}
	t.Logf("%d warm request pairs, 1 KiB: direct p95=%s tunnel p95=%s paired delta p95=%s",
		samples, p95(directTimes), p95(tunnelTimes), p95(deltas))
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	waitOffline := func() {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
			res, err := h.client.Get(tunneled)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
			if res.StatusCode == http.StatusNotFound {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("stopped tunnel remained online")
	}
	waitOffline()
	directClient.CloseIdleConnections()
	h.client.CloseIdleConnections()
	time.Sleep(100 * time.Millisecond)
	runtime.GC()
	var baseline runtime.MemStats
	runtime.ReadMemStats(&baseline)
	before := runtime.NumGoroutine()

	const cycles = 50
	for range cycles {
		events, done, stop := h.start(t, "audit", token, port)
		sample(h.client, event(t, events, "connected").PublicURL)
		stop()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		waitOffline()
	}

	h.client.CloseIdleConnections()
	// A recently canceled stream may remain alive through its close timeout.
	for deadline := time.Now().Add(6 * time.Second); runtime.NumGoroutine() > before+4 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	count := runtime.NumGoroutine()
	t.Logf("%d connect/request/stop cycles: goroutines %d -> %d; live Go heap %d -> %d KiB after GC",
		cycles, before, count, baseline.HeapAlloc/1024, after.HeapAlloc/1024)
	if count > before+4 || after.HeapAlloc > baseline.HeapAlloc+4<<20 {
		t.Fatal("workers or heap did not settle after tunnels closed")
	}
}
