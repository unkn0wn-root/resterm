package ui

import (
	"testing"

	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestRequestTarget(t *testing.T) {
	tests := []struct {
		name string
		req  *restfile.Request
		want string
	}{
		{"url", &restfile.Request{Method: "GET", URL: " https://example.com/a?b=c "}, "https://example.com/a?b=c"},
		{"no url", &restfile.Request{Method: "DELETE"}, ""},
		{"grpc full method", grpcLabelRequest(restfile.GRPCRequest{
			FullMethod: "/helloworld.Greeter/SayHello",
			Service:    "Other",
		}), "/helloworld.Greeter/SayHello"},
		{"grpc service and method", grpcLabelRequest(restfile.GRPCRequest{
			Service: "helloworld.Greeter",
			Method:  "SayHello",
		}), "helloworld.Greeter.SayHello"},
		{"grpc without names", grpcLabelRequest(restfile.GRPCRequest{}), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := requestTarget(tt.req); got != tt.want {
				t.Fatalf("requestTarget = %q, want %q", got, tt.want)
			}
		})
	}
}

func grpcLabelRequest(g restfile.GRPCRequest) *restfile.Request {
	return &restfile.Request{Method: "GRPC", GRPC: &g}
}

func TestNavigatorRowsExpandConstants(t *testing.T) {
	doc := &restfile.Document{
		Constants: []restfile.Constant{{Name: "svc.http", Value: "http://localhost:8080"}},
		Requests: []*restfile.Request{{
			Method: "get",
			URL:    "{{svc.http}}/users",
			Metadata: restfile.RequestMetadata{
				Name:        "{{svc.http}} Users",
				Description: " Users of {{svc.http}} ",
			},
		}},
	}
	var m Model
	n := m.buildRequestNodes(doc, "a.http")[0]
	if n.Title != "http://localhost:8080 Users" || n.Target != "http://localhost:8080/users" ||
		n.Desc != "Users of http://localhost:8080" || n.Method != "GET" {
		t.Fatalf("row = %+v, want the constant expanded", n)
	}
}

func TestNavigatorRowsDoNotShowSecrets(t *testing.T) {
	doc := &restfile.Document{
		Requests: []*restfile.Request{{
			Method:    "get",
			URL:       "https://api/{{token}}/users",
			Variables: []restfile.Variable{{Name: "token", Value: "supersecret", Secret: true}},
		}},
	}
	var m Model
	if got, want := m.buildRequestNodes(doc, "a.http")[0].Title, "https://api/{{token}}/users"; got != want {
		t.Fatalf("title = %q, want %q", got, want)
	}
}
