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

package server

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// alertE2EScript is scripts/csm-compose/alert-e2e.sh, from this package's directory.
var alertE2EScript = filepath.Join("..", "..", "..", "scripts", "csm-compose", "alert-e2e.sh")

func TestPickDemo(t *testing.T) {
	for _, tc := range []struct {
		choice string
		dev    bool
		want   string
	}{
		{"", false, "group"},
		{"1", false, "group"},
		{"2", false, "recover"},
		{"3", true, "continue"},
		{"4", false, "default-service"},
		{"5", false, "fallback"},
		{" Recover ", false, "recover"},
		{"DEFAULT-SERVICE", true, "default-service"},
		{"group", true, "group"},
	} {
		got, err := pickDemo(tc.choice, tc.dev)
		if err != nil {
			t.Errorf("pickDemo(%q, dev %v): %v", tc.choice, tc.dev, err)
			continue
		}
		if got.key != tc.want {
			t.Errorf("pickDemo(%q, dev %v) = %s, want %s", tc.choice, tc.dev, got.key, tc.want)
		}
	}
	for _, tc := range []struct {
		choice string
		dev    bool
		want   string
	}{
		{"0", false, "no demo"},
		{"6", false, "no demo"},
		{"storm", false, "no demo"},
		{"5", true, "local only"},
		{"fallback", true, "local only"},
	} {
		if _, err := pickDemo(tc.choice, tc.dev); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("pickDemo(%q, dev %v) error = %v, want one saying %q", tc.choice, tc.dev, err, tc.want)
		}
	}
}

// TestDemoMenuMatchesTheHarness keeps alert-e2e.sh's numbered list (DEMOS) in step with demoScenarios: the same demos,
// in the same order, with the same model calls and the same targets, so the number typed is the demo that runs.
func TestDemoMenuMatchesTheHarness(t *testing.T) {
	f, err := os.Open(alertE2EScript)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var entries []string
	in := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "DEMOS=(":
			in = true
		case in && line == ")":
			in = false
		case in && strings.HasPrefix(line, `"`):
			entries = append(entries, strings.Trim(line, `"`))
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(demoScenarios) {
		t.Fatalf("alert-e2e.sh lists %d demos, the harness has %d", len(entries), len(demoScenarios))
	}
	for i, e := range entries {
		f := strings.Split(e, "|")
		if len(f) != 5 {
			t.Fatalf("DEMOS entry %d %q: want key|title|model calls|where|what it raises", i+1, e)
		}
		d := demoScenarios[i]
		where := "both"
		if d.localOnly {
			where = "local"
		}
		if f[0] != d.key || f[1] != d.title || f[2] != strconv.Itoa(d.calls) || f[3] != where {
			t.Errorf("DEMOS entry %d = %q|%q|%s|%s, harness has %q|%q|%d|%s", i+1, f[0], f[1], f[2], f[3], d.key, d.title, d.calls, where)
		}
		if f[4] == "" {
			t.Errorf("DEMOS entry %d (%s) does not say what it raises", i+1, f[0])
		}
	}
}

// TestDemoChoiceScript drives alert-e2e.sh's menu: Enter takes the last demo run on that target (the first one before
// any), a number or a name picks one, a bad answer is asked again, and the dev target refuses a local-only demo.
func TestDemoChoiceScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	script, err := filepath.Abs(alertE2EScript)
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	choose := func(t *testing.T, input string, args ...string) (string, string, error) {
		t.Helper()
		cmd := exec.Command("bash", append([]string{script, "demo-choice"}, args...)...)
		cmd.Env = append(os.Environ(), "XDG_STATE_HOME="+state, "ALERT_E2E_DEMO_ASK=1", "ALERT_E2E_DEMO=")
		cmd.Stdin = strings.NewReader(input)
		var out, errOut strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err := cmd.Run()
		return strings.TrimSpace(out.String()), errOut.String(), err
	}
	expect := func(t *testing.T, want, input string, args ...string) string {
		t.Helper()
		got, menu, err := choose(t, input, args...)
		if err != nil {
			t.Fatalf("demo-choice %v with %q: %v\n%s", args, input, err, menu)
		}
		if got != want {
			t.Fatalf("demo-choice %v with %q = %q, want %q\n%s", args, input, got, want, menu)
		}
		return menu
	}

	menu := expect(t, "group", "\n", "local")
	for i, d := range demoScenarios {
		if !strings.Contains(menu, strconv.Itoa(i+1)+") "+d.key) {
			t.Errorf("menu does not list %d) %s:\n%s", i+1, d.key, menu)
		}
	}
	if !strings.Contains(menu, "Enter = 1 group") {
		t.Errorf("menu does not offer the first demo by default before any run:\n%s", menu)
	}
	expect(t, "continue", "3\n", "local")
	if menu := expect(t, "continue", "\n", "local"); !strings.Contains(menu, "Enter = 3 continue") {
		t.Errorf("menu does not offer the last demo run as the default:\n%s", menu)
	}
	expect(t, "recover", "x\n9\n2\n", "local")
	expect(t, "default-service", "", "local", "default-service")
	expect(t, "group", "\n", "dev") // the local choice is not the dev default
	if menu := expect(t, "recover", "5\n2\n", "dev"); !strings.Contains(menu, "local only") {
		t.Errorf("dev menu does not refuse the local-only demo:\n%s", menu)
	}
	if _, menu, err := choose(t, "", "dev", "fallback"); err == nil || !strings.Contains(menu, "local only") {
		t.Errorf("demo-choice dev fallback: err %v, want a refusal saying local only\n%s", err, menu)
	}
	if _, _, err := choose(t, "", "local", "7"); err == nil {
		t.Error("demo-choice local 7: want an error, there is no seventh demo")
	}
}
