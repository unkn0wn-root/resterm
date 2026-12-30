package requestline

import (
	"slices"
	"strings"
)

const GRPC = "GRPC"

type Method struct {
	Name    string
	Summary string
	socket  bool
}

var methods = []Method{
	{Name: "GET", Summary: "Retrieve a resource"},
	{Name: "POST", Summary: "Create or submit data"},
	{Name: "PUT", Summary: "Replace a resource"},
	{Name: "PATCH", Summary: "Partially update a resource"},
	{Name: "DELETE", Summary: "Remove a resource"},
	{Name: "HEAD", Summary: "Headers only, no body"},
	{Name: "OPTIONS", Summary: "Query supported methods"},
	{Name: "TRACE", Summary: "Echo the received request"},
	{Name: "CONNECT", Summary: "Establish a tunnel"},
	{Name: "WS", Summary: "Open a WebSocket connection", socket: true},
	{Name: "WSS", Summary: "Open a secure WebSocket connection", socket: true},
	{Name: GRPC, Summary: "Call a gRPC method"},
}

// Methods returns every method in completion order.
func Methods() []Method {
	return slices.Clone(methods)
}

// Lookup ignores case.
func Lookup(word string) (Method, bool) {
	i := slices.IndexFunc(methods, func(m Method) bool { return strings.EqualFold(m.Name, word) })
	if i < 0 {
		return Method{}, false
	}
	return methods[i], true
}

// SendsHTTP reports whether method is an uppercase HTTP verb Resterm can send unchanged.
func SendsHTTP(method string) bool {
	m, ok := Lookup(method)
	return ok && m.Name == method && !m.socket && method != GRPC
}

func (m Method) sent() string {
	if m.socket {
		return "GET"
	}
	return m.Name
}
