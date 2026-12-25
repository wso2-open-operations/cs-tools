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
		{"6", true, "services"},
		{"7", true, "two-causes"},
		{"Two-Causes", false, "two-causes"},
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
		{"8", false, "no demo"},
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

// demoScript runs alert-e2e.sh with its remembered demos kept in state. env overrides what it sets.
func demoScript(t *testing.T, state, input string, env []string, args ...string) (string, string, error) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	script, err := filepath.Abs(alertE2EScript)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Env = append(append(os.Environ(), "XDG_STATE_HOME="+state, "ALERT_E2E_DEMO_ASK=", "ALERT_E2E_DEMO="), env...)
	cmd.Stdin = strings.NewReader(input)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	return strings.TrimSpace(out.String()), errOut.String(), err
}

// lastDemo reads the demo remembered for a target, "" for none; setLastDemo stores one as a run does.
func lastDemo(t *testing.T, state, target string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(state, "alert-e2e", "last-demo-"+target))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func setLastDemo(t *testing.T, state, target, key string) {
	t.Helper()
	dir := filepath.Join(state, "alert-e2e")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "last-demo-"+target), []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestDemoChoiceScript drives alert-e2e.sh's menu: Enter takes the last demo run on that target (the first one before
// any), a number or a name picks one, a bad answer is asked again, and the dev target refuses a local-only demo.
func TestDemoChoiceScript(t *testing.T) {
	state := t.TempDir()
	ask := []string{"ALERT_E2E_DEMO_ASK=1"}
	expect := func(t *testing.T, want, input string, env []string, args ...string) string {
		t.Helper()
		got, menu, err := demoScript(t, state, input, env, append([]string{"demo-choice"}, args...)...)
		if err != nil {
			t.Fatalf("demo-choice %v with %q: %v\n%s", args, input, err, menu)
		}
		if got != want {
			t.Fatalf("demo-choice %v with %q = %q, want %q\n%s", args, input, got, want, menu)
		}
		return menu
	}

	menu := expect(t, "group", "\n", ask, "local")
	for i, d := range demoScenarios {
		if !strings.Contains(menu, strconv.Itoa(i+1)+") "+d.key) {
			t.Errorf("menu does not list %d) %s:\n%s", i+1, d.key, menu)
		}
	}
	if !strings.Contains(menu, "Enter = 1 group") {
		t.Errorf("menu does not offer the first demo by default before any run:\n%s", menu)
	}
	expect(t, "continue", "3\n", ask, "local")
	if got := lastDemo(t, state, "local"); got != "" {
		t.Errorf("choosing a demo remembered %q: only a demo that starts is the last one run", got)
	}

	setLastDemo(t, state, "local", "continue")
	if menu := expect(t, "continue", "\n", ask, "local"); !strings.Contains(menu, "Enter = 3 continue") {
		t.Errorf("menu does not offer the last demo run as the default:\n%s", menu)
	}
	expect(t, "group", "\n", ask, "dev") // the last local demo is not the dev default
	expect(t, "recover", "x\n9\n2\n", ask, "local")
	expect(t, "default-service", "", ask, "local", "default-service")
	expect(t, "services", "6\n", ask, "dev")
	expect(t, "two-causes", "7\n", ask, "dev")
	expect(t, "recover", "", ask, "local", " RECOVER ")
	if menu := expect(t, "recover", "5\n2\n", ask, "dev"); !strings.Contains(menu, "local only") {
		t.Errorf("dev menu does not refuse the local-only demo:\n%s", menu)
	}

	// Without a terminal (CI) it does not ask: ALERT_E2E_DEMO, else the last demo run.
	if menu := expect(t, "continue", "2\n", nil, "local"); strings.Contains(menu, "Pick a demo") {
		t.Errorf("asked without a terminal:\n%s", menu)
	}
	if menu := expect(t, "default-service", "2\n", []string{"ALERT_E2E_DEMO=default-service"}, "local"); strings.Contains(menu, "Pick a demo") {
		t.Errorf("asked although ALERT_E2E_DEMO names the demo:\n%s", menu)
	}

	if _, menu, err := demoScript(t, state, "", ask, "demo-choice", "dev", "fallback"); err == nil || !strings.Contains(menu, "local only") {
		t.Errorf("demo-choice dev fallback: err %v, want a refusal saying local only\n%s", err, menu)
	}
	if _, _, err := demoScript(t, state, "", ask, "demo-choice", "local", "8"); err == nil {
		t.Error("demo-choice local 8: want an error, there is no eighth demo")
	}
}

// TestDemoIsRememberedOnlyWhenItStarts: a demo-dev that stops at the confirmation leaves the last demo as it was; a
// confirmed one becomes the last demo on dev, and only there. A stand-in go command takes the harness's place, so
// nothing is sent.
func TestDemoIsRememberedOnlyWhenItStarts(t *testing.T) {
	state, bin := t.TempDir(), t.TempDir()
	ran := filepath.Join(bin, "ran")
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\necho \"$ALERT_E2E_DEMO\" > '"+ran+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "ALERT_E2E_DATABASE_URL=postgres://db.invalid/x",
		"ALERT_E2E_EDGE_URL=https://edge.invalid/{source}", "ALERT_E2E_EDGE_HEADER=X-Test: x", "ALERT_E2E_DEV_CONFIRM="}
	setLastDemo(t, state, "dev", "recover")

	if _, msg, err := demoScript(t, state, "", env, "demo-dev", "continue"); err == nil || !strings.Contains(msg, "ALERT_E2E_DEV_CONFIRM=yes") {
		t.Fatalf("unconfirmed demo-dev: err %v, want it to ask for the confirmation\n%s", err, msg)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("the unconfirmed demo ran")
	}
	if got := lastDemo(t, state, "dev"); got != "recover" {
		t.Errorf("last dev demo after an unconfirmed run = %q, want it unchanged (recover)", got)
	}

	if _, msg, err := demoScript(t, state, "", append(env, "ALERT_E2E_DEV_CONFIRM=yes"), "demo-dev", "continue"); err != nil {
		t.Fatalf("confirmed demo-dev: %v\n%s", err, msg)
	}
	if b, err := os.ReadFile(ran); err != nil || strings.TrimSpace(string(b)) != "continue" {
		t.Fatalf("the harness was given demo %q (err %v), want continue", b, err)
	}
	if got := lastDemo(t, state, "dev"); got != "continue" {
		t.Errorf("last dev demo after a confirmed run = %q, want continue", got)
	}
	if got := lastDemo(t, state, "local"); got != "" {
		t.Errorf("a dev run set the last local demo to %q", got)
	}
}

// scriptFunction returns one of alert-e2e.sh's own functions, as it is written there.
func scriptFunction(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(alertE2EScript)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(b), "\n"+name+"() {")
	body, _, end := strings.Cut(rest, "\n}\n")
	if !ok || !end {
		t.Fatalf("alert-e2e.sh has no function %s", name)
	}
	return name + "() {" + body + "\n}\n"
}

// TestUsageShowsEveryModelCall: the cost summary of a run lists every call the AI service logged. A retried window
// makes more calls than its demo expects, and each was billed.
func TestUsageShowsEveryModelCall(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	const usage = `msg="smart incident analyse: token usage" call=`
	for _, tc := range []struct{ name, log, want string }{
		{"a retried call", usage + "1\nlevel=WARN msg=other\n" + usage + "2\n" + usage + "3", usage + "1\n" + usage + "2\n" + usage + "3"},
		{"no call", "msg=started", "no model call was made"},
		{"an empty log", "", "no model call was made"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("bash", "-c", "set -euo pipefail\ncompose() { printf '%s\\n' \"$LOG\"; }\nCOMPOSE=(compose)\n"+
				scriptFunction(t, "ai_usage")+"ai_usage\n")
			cmd.Env = append(os.Environ(), "LOG="+tc.log)
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Errorf("usage:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
	for _, name := range []string{"smart", "demo"} {
		if body := scriptFunction(t, name); !strings.Contains(body, "\n  ai_usage\n") {
			t.Errorf("%s does not print its model calls with ai_usage", name)
		}
	}
}

// TestDemoCleanupRestartsTheAIService: whatever ends the fallback demo once its cleanup is set (an interrupt, a
// failing command), the AI service it stopped is started again, once; a demo that stopped nothing starts nothing. A
// restart that fails is tried once more as the script ends, and the script never ends as passed after it. It runs the script's own demo_cleanup, demo_exit and demo_traps with a stand-in for docker compose.
func TestDemoCleanupRestartsTheAIService(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	fn := func(name string) string { return scriptFunction(t, name) }
	prelude := "set -euo pipefail\nlog() { :; }\ncompose() { echo \"$*\"; }\nCOMPOSE=(compose)\nDEMO_FOLLOWER=\"\"\nDEMO_AI_STOPPED=\"\"\n" +
		fn("demo_cleanup") + fn("demo_exit") + fn("demo_traps") + "demo_traps\n"
	const start = "start csm-ai-integration-service"
	const refuses = "compose() { echo \"$*\"; return 1; }; "
	for _, tc := range []struct {
		name, body string
		exit       int
		want       string
	}{
		{"interrupted", "DEMO_AI_STOPPED=1; kill -INT $$; sleep 1; echo not reached", 130, start},
		{"terminated", "DEMO_AI_STOPPED=1; kill -TERM $$; sleep 1; echo not reached", 143, start},
		{"a command fails", "DEMO_AI_STOPPED=1; false; echo not reached", 1, start},
		{"ends as usual", "DEMO_AI_STOPPED=1; demo_cleanup", 0, start},
		{"the restart fails", refuses + "DEMO_AI_STOPPED=1; demo_cleanup; echo not reached", 1, start + "\n" + start},
		{"the restart fails at the exit", refuses + "DEMO_AI_STOPPED=1", 1, start},
		{"interrupted and the restart fails", refuses + "DEMO_AI_STOPPED=1; kill -INT $$; sleep 1", 130, start},
		{"nothing stopped", "kill -INT $$; sleep 1; echo not reached", 130, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("bash", "-c", prelude+tc.body)
			out, err := cmd.Output()
			if cmd.ProcessState == nil {
				t.Fatal(err)
			}
			if got := cmd.ProcessState.ExitCode(); got != tc.exit {
				t.Errorf("exit %d, want %d", got, tc.exit)
			}
			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Errorf("compose calls %q, want %q", got, tc.want)
			}
		})
	}
}

// TestScrubURLs: an error the demo prints never carries a URL's host or credentials.
func TestScrubURLs(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`Post "https://user:secret@ai.example.test/v1/analyse?key=secret": connection refused`, `Post "<url>": connection refused`},
		{"dial http://ai.example.test:9095 failed", "dial <url> failed"},
		{"http://a.example.test then 'https://b.example.test/x'", "<url> then '<url>'"},
		{"status 503: not_configured", "status 503: not_configured"},
		{"", ""},
	} {
		got := scrubURLs(tc.in)
		if got != tc.want {
			t.Errorf("scrubURLs(%q) = %q, want %q", tc.in, got, tc.want)
		}
		for _, leak := range []string{"example.test", "secret"} {
			if strings.Contains(got, leak) {
				t.Errorf("scrubURLs(%q) still carries %q: %q", tc.in, leak, got)
			}
		}
	}
}

// TestFailedAttempt: an attempt has failed once the window holds its error; a claim clears the one before.
func TestFailedAttempt(t *testing.T) {
	down := "ai service: connection refused"
	for _, tc := range []struct {
		name      string
		o         demoOutcome
		failedFor int
		want      bool
	}{
		{"not claimed yet", demoOutcome{}, 0, false},
		{"first attempt running", demoOutcome{attempts: 1}, 0, false},
		{"first attempt failed", demoOutcome{attempts: 1, lastError: down}, 0, true},
		{"first failure already said", demoOutcome{attempts: 1, lastError: down}, 1, false},
		{"second attempt running", demoOutcome{attempts: 2}, 1, false},
		{"second attempt failed with the same error", demoOutcome{attempts: 2, lastError: down}, 1, true},
		{"closed", demoOutcome{outcome: "FAILED", attempts: 3, lastError: down}, 2, false},
	} {
		if got := failedAttempt(tc.o, tc.failedFor); got != tc.want {
			t.Errorf("%s: failedAttempt = %v, want %v", tc.name, got, tc.want)
		}
	}
}
