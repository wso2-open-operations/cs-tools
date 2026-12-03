// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

// The production Redis is sharded behind one endpoint: a script or command
// whose keys hash to different cluster slots is refused (CROSSSLOT), which
// a single-node Redis (miniredis, the local stack) never shows. These tests
// compute each key's cluster slot as Redis does and fail on any multi-key
// call that spans slots.

package smegitissue

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/flows"
)

// clusterSlot is Redis Cluster's HASH_SLOT: CRC16 (XMODEM) of the key, or of
// its first non-empty {hash tag}, modulo 16384.
func clusterSlot(key string) int {
	if open := strings.IndexByte(key, '{'); open >= 0 {
		if end := strings.IndexByte(key[open+1:], '}'); end > 0 {
			key = key[open+1 : open+1+end]
		}
	}
	var crc uint16
	for i := 0; i < len(key); i++ {
		crc ^= uint16(key[i]) << 8
		for b := 0; b < 8; b++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return int(crc) % 16384
}

// slotGuard is a go-redis hook that records every multi-key call whose keys
// do not all share one cluster slot.
type slotGuard struct {
	mu         sync.Mutex
	violations []string
	multiKey   map[string]int // command name -> multi-key calls seen
}

func (g *slotGuard) DialHook(next redis.DialHook) redis.DialHook { return next }

func (g *slotGuard) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		g.check(cmd.Name(), keysOf(cmd))
		return next(ctx, cmd)
	}
}

func (g *slotGuard) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		// A MULTI/EXEC transaction is one call to the server: every key in it
		// must share a slot. A plain pipeline is separate calls.
		tx := false
		var keys []string
		for _, c := range cmds {
			switch c.Name() {
			case "multi":
				tx = true
			case "exec":
			default:
				keys = append(keys, keysOf(c)...)
				if !tx {
					g.check(c.Name(), keysOf(c))
				}
			}
		}
		if tx {
			g.check("multi", keys)
		}
		return next(ctx, cmds)
	}
}

func (g *slotGuard) check(name string, keys []string) {
	if len(keys) < 2 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.multiKey[name]++
	first := clusterSlot(keys[0])
	for _, k := range keys[1:] {
		if s := clusterSlot(k); s != first {
			g.violations = append(g.violations, fmt.Sprintf("%s: %q (slot %d) and %q (slot %d)", name, keys[0], first, k, s))
			return
		}
	}
}

// keysOf returns the keys of the multi-key commands the pager can send.
func keysOf(cmd redis.Cmder) []string {
	args := cmd.Args()
	str := func(i int) string { return fmt.Sprint(args[i]) }
	switch cmd.Name() {
	case "eval", "evalsha", "eval_ro", "evalsha_ro":
		if len(args) < 3 {
			return nil
		}
		n, err := strconv.Atoi(str(2))
		if err != nil || len(args) < 3+n {
			return nil
		}
		keys := make([]string, n)
		for i := range keys {
			keys[i] = str(3 + i)
		}
		return keys
	case "del", "unlink", "exists", "mget", "touch":
		keys := make([]string, 0, len(args)-1)
		for i := 1; i < len(args); i++ {
			keys = append(keys, str(i))
		}
		return keys
	}
	if len(args) > 1 {
		return []string{str(1)}
	}
	return nil
}

func TestClusterSlot_MatchesRedis(t *testing.T) {
	// Known slots, from Redis Cluster's own documentation and CLUSTER KEYSLOT.
	for key, want := range map[string]int{
		"123456789":       12739, // the CRC16 (XMODEM) check value 0x31C3
		"foo":             12182,
		"{foo}.following": 12182, // only the tag is hashed
		"x{foo}y{bar}":    12182, // the first tag counts
	} {
		if got := clusterSlot(key); got != want {
			t.Errorf("clusterSlot(%q) = %d, want %d", key, got, want)
		}
	}
}

// Scenario: a P0 issue seen on GitHub is scheduled, its case adopts it, every
// round is called and the calls end. Every multi-key call the pager makes on
// the way keeps its keys in one cluster slot, so a sharded Redis accepts it.
func TestCluster_EveryMultiKeyCallStaysInOneSlot(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	guard := &slotGuard{multiKey: map[string]int{}}
	rdb.AddHook(guard)
	flow, err := flows.LoadCaseGitIssues()
	if err != nil {
		t.Fatal(err)
	}
	ent := &fakeEntity{saved: savedJSON}
	clk := &clock{t: opened}
	p := New(rdb, ent, &sayingCaller{}, nil, flow, true)
	p.now = clk.now
	ctx := context.Background()

	if err := p.HandleOpened(ctx, noCaseP0()); err != nil { // schedule
		t.Fatal(err)
	}
	clk.t = opened.Add(2 * time.Minute)
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil { // adopt
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute) // claim each round, then finish

	if len(guard.violations) > 0 {
		t.Fatalf("calls a sharded Redis refuses (CROSSSLOT):\n%s", strings.Join(guard.violations, "\n"))
	}
	// Not a vacuous pass: the schedule, adoption and end scripts all ran.
	if n := guard.multiKey["evalsha"] + guard.multiKey["eval"]; n < 3 {
		t.Fatalf("multi-key scripts seen = %d (%v), want at least 3", n, guard.multiKey)
	}
	if end := lastNote(t, ent); !strings.Contains(end, "SME call alerts ended") {
		t.Fatalf("the calls did not end: %q", end)
	}
}
