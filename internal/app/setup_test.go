package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"vps-monitor/internal/auth"
)

func TestEnrollment(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		keys        []auth.Key
		actions     string
		fail        bool
	}{
		{"new", "actual", nil, "list invite pending approve", false},
		{"multiple", "actual", []auth.Key{{ID: "other", State: "pending"}, {ID: "actual", State: "pending"}}, "list approve", false},
		{"existing", "", []auth.Key{{ID: "other", State: "approved"}}, "list", false},
		{"cancel", "", nil, "list invite pending", true},
		{"mismatch", "act", nil, "list invite pending", true},
		{"revoked", "other", []auth.Key{{ID: "other", State: "revoked"}}, "list invite pending", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var actions []string
			var out bytes.Buffer
			call := func(ctx context.Context, c auth.Command) (auth.Result, error) {
				actions = append(actions, c.Action)
				switch c.Action {
				case "list":
					return auth.Result{Keys: tc.keys}, nil
				case "invite":
					return auth.Result{Invitation: "fixture"}, nil
				case "pending":
					return auth.Result{Keys: []auth.Key{{ID: "actual", State: "pending"}}}, nil
				case "approve":
					if c.ID != "actual" {
						t.Fatal("wrong key")
					}
				default:
					t.Fatal("unexpected action")
				}
				return auth.Result{}, nil
			}
			err := enroll(t.Context(), "https://monitor.example.org", strings.NewReader(tc.input+"\n"), &out, call)
			if (err != nil) != tc.fail || strings.Join(actions, " ") != tc.actions || strings.Contains(out.String(), "/invitation/?") {
				t.Fatalf("%v %v", actions, err)
			}
		})
	}
}
