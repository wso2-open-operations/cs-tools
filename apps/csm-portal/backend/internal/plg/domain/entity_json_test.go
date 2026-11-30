package domain

import (
	"encoding/json"
	"testing"
)

func TestRegistrationMetadataRegionRoundTrips(t *testing.T) {
	var m RegistrationMetadata
	if err := json.Unmarshal([]byte(`{"preferredLanguage":"en","region":"eu-west"}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.Region == nil || *m.Region != "eu-west" {
		t.Fatalf("region = %v", m.Region)
	}
	out, _ := json.Marshal(m)
	var back map[string]any
	_ = json.Unmarshal(out, &back)
	if back["region"] != "eu-west" {
		t.Errorf("region lost on re-encode: %s", out)
	}
	out, _ = json.Marshal(RegistrationMetadata{})
	_ = json.Unmarshal(out, &back)
	if v, ok := back["region"]; !ok || v != nil {
		t.Errorf("an unset region must be an explicit null: %s", out)
	}
}

func TestDashboardRegistrationsByRegionRoundTrips(t *testing.T) {
	var d DashboardAnalytics
	if err := json.Unmarshal([]byte(`{"registrationsByRegion":[{"label":"eu-west","count":3}]}`), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.RegistrationsByRegion) != 1 || d.RegistrationsByRegion[0].Label != "eu-west" || d.RegistrationsByRegion[0].Count != 3 {
		t.Fatalf("registrationsByRegion = %+v", d.RegistrationsByRegion)
	}
	out, _ := json.Marshal(d)
	var back map[string]json.RawMessage
	_ = json.Unmarshal(out, &back)
	if string(back["registrationsByRegion"]) != `[{"label":"eu-west","count":3}]` {
		t.Errorf("encoded = %s", back["registrationsByRegion"])
	}
}
