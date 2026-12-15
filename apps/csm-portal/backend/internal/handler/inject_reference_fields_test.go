package handler

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestInjectReferenceFields_DropsEveryCallerSpellingOfTheReferenceKeys pins that a
// caller cannot carry a second reference past the URL-derived one by spelling the
// key differently: entity-service decodes keys without regard to case and lets the
// last matching key win, and Go marshals a map's keys in sorted byte order, so a
// surviving "referenceid" would sort after "referenceId" and override it upstream.
func TestInjectReferenceFields_DropsEveryCallerSpellingOfTheReferenceKeys(t *testing.T) {
	body := []byte(`{
		"content": "hello",
		"referenceid": "other-incident",
		"REFERENCETYPE": "case",
		"ReferenceId": "yet-another",
		"referenceId": "spoofed",
		"referenceType": "spoofed-type"
	}`)

	out, err := injectReferenceFields(body, "url-incident", "incident")
	if err != nil {
		t.Fatalf("injectReferenceFields: %v", err)
	}

	var m map[string]json.RawMessage
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}

	idKeys, typeKeys := 0, 0
	for k := range m {
		switch {
		case strings.EqualFold(k, "referenceId"):
			idKeys++
		case strings.EqualFold(k, "referenceType"):
			typeKeys++
		}
	}
	if idKeys != 1 || typeKeys != 1 {
		t.Fatalf("expected exactly one referenceId and one referenceType key, got %d and %d in %s", idKeys, typeKeys, out)
	}
	if got := string(m["referenceId"]); got != `"url-incident"` {
		t.Errorf("referenceId = %s, want %q", got, "url-incident")
	}
	if got := string(m["referenceType"]); got != `"incident"` {
		t.Errorf("referenceType = %s, want %q", got, "incident")
	}
	if got := string(m["content"]); got != `"hello"` {
		t.Errorf("content = %s, want it untouched", got)
	}
	if len(m) != 3 {
		t.Errorf("expected 3 keys (content, referenceId, referenceType), got %d: %s", len(m), out)
	}
}

func TestInjectReferenceFields_LeavesAPlainBodyOtherwiseUnchanged(t *testing.T) {
	out, err := injectReferenceFields([]byte(`{"content":"hello","isWorkNote":true}`), "abc", "incident")
	if err != nil {
		t.Fatalf("injectReferenceFields: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	want := map[string]string{
		"content":       `"hello"`,
		"isWorkNote":    `true`,
		"referenceId":   `"abc"`,
		"referenceType": `"incident"`,
	}
	if len(m) != len(want) {
		t.Fatalf("expected %d keys, got %d: %s", len(want), len(m), out)
	}
	for k, v := range want {
		if got := string(m[k]); got != v {
			t.Errorf("%s = %s, want %s", k, got, v)
		}
	}
}

func TestInjectReferenceFields_EmptyObjectAndNull(t *testing.T) {
	for _, body := range []string{`{}`, `null`} {
		out, err := injectReferenceFields([]byte(body), "abc", "incident")
		if err != nil {
			t.Fatalf("injectReferenceFields(%s): %v", body, err)
		}
		if string(out) != `{"referenceId":"abc","referenceType":"incident"}` {
			t.Errorf("injectReferenceFields(%s) = %s", body, out)
		}
	}
}
