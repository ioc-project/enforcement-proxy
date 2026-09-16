package mediation

import (
	"reflect"
	"testing"

	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestEnforcementExtra(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   Metadata
		want map[string]string
	}{
		{
			name: "no transport and no adapter keys yields nil rather than an empty map",
			in:   Metadata{MASID: "mas"},
			want: nil,
		},
		{
			name: "transport alone",
			in:   Metadata{Transport: cf.TransportHTTP},
			want: map[string]string{cf.KeyTransport: cf.TransportHTTP},
		},
		{
			name: "adapter keys merge with the transport the core owns",
			in: Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{
				cf.KeySLIMSource:      "acme/prod/triage",
				cf.KeySLIMDestination: "acme/prod/remediation",
			}},
			want: map[string]string{
				cf.KeyTransport:       cf.TransportSLIM,
				cf.KeySLIMSource:      "acme/prod/triage",
				cf.KeySLIMDestination: "acme/prod/remediation",
			},
		},
		{
			name: "an adapter cannot override the transport discriminator",
			in:   Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{cf.KeyTransport: cf.TransportHTTP}},
			want: map[string]string{cf.KeyTransport: cf.TransportSLIM},
		},
		{
			name: "blank values are omitted rather than sent empty",
			in: Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{
				cf.KeySLIMChannel: "",
				cf.KeySLIMSource:  "acme/prod/triage",
			}},
			want: map[string]string{cf.KeyTransport: cf.TransportSLIM, cf.KeySLIMSource: "acme/prod/triage"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.enforcementExtra(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

// Whatever the core builds must survive the CF client's registry check, or the
// two halves of ADR 0031 have drifted apart.
func TestEnforcementExtraOnlyEmitsRegisteredKeys(t *testing.T) {
	extra := Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{
		cf.KeySLIMSource:      "acme/prod/triage",
		cf.KeySLIMDestination: "acme/prod/remediation",
		cf.KeySLIMSessionID:   "session-7",
		cf.KeySLIMChannel:     "acme/prod/incident-42",
		cf.KeyL9EpisodeURN:    "urn:l9:episode:abc",
		cf.KeyItemKind:        cf.ItemKindToolCall,
	}}.enforcementExtra()
	for key := range extra {
		if !cf.IsRegisteredKey(key) {
			t.Fatalf("core emitted unregistered key %q", key)
		}
	}
}
