package handler

import "testing"

// A project with no type serialises subscriptionType as null (or omits it);
// neither may ever read as restricted.
func TestIncidentTargetsRestrictedProject_NullOrAbsentTypeIsNotRestricted(t *testing.T) {
	restricted := map[string]struct{}{"managed_cloud_subscription": {}}
	cases := map[string]struct {
		body string
		want bool
	}{
		"restricted type": {`{"project":{"id":"p","subscriptionType":"managed_cloud_subscription"}}`, true},
		"other type":      {`{"project":{"id":"p","subscriptionType":"cloud_support"}}`, false},
		"null type":       {`{"project":{"id":"p","subscriptionType":null}}`, false},
		"absent type":     {`{"project":{"id":"p"}}`, false},
		"null project":    {`{"project":null}`, false},
		"no project":      {`{}`, false},
	}
	for name, tc := range cases {
		if got := incidentTargetsRestrictedProject([]byte(tc.body), restricted); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}
