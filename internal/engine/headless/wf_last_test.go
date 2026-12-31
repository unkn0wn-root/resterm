package headless

import (
	"slices"
	"testing"
)

func TestLastIsTheMostRecentRequest(t *testing.T) {
	const reqs = `

### Ok
# @name Ok
GET HOST/ok

### Dead
# @name Dead
GET http://127.0.0.1:1/dead

### Undefined
# @name Undefined
GET HOST/{{nosuch}}

### Stream
# @name Stream
# @sse
GET HOST/deny

### Assert
# @name Assert
# @assert false
GET HOST/ok

### Skip
# @name Skip
# @when false
GET HOST/skip

### Del
# @name Del
DELETE HOST/del
`
	for name, tt := range map[string]struct {
		step, cond string
		want       []string
	}{
		"refused connection":  {"Dead", "last.statusCode == 200", []string{"GET /ok"}},
		"undefined variable":  {"Undefined", "last.statusCode == 200", []string{"GET /ok"}},
		"refused stream":      {"Stream", "last.statusCode == 200", []string{"GET /ok", "GET /deny"}},
		"refused stream, 403": {"Stream", "last.statusCode == 403", []string{"GET /ok", "GET /deny", "DELETE /del"}},
		"success":             {"Ok", "last.statusCode == 200", []string{"GET /ok", "GET /ok", "DELETE /del"}},
		"failed assertion":    {"Assert", "last.statusCode == 200", []string{"GET /ok", "GET /ok", "DELETE /del"}},
		"skipped":             {"Skip", "last.statusCode == 200", []string{"GET /ok", "DELETE /del"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, _ := runWorkflow(t, "### flow\n# @workflow w on-failure=continue\n# @step using=Ok\n# @step using="+
				tt.step+"\n# @if "+tt.cond+" run=Del"+reqs)
			if !slices.Equal(got, tt.want) {
				t.Errorf("sent %q, want %q", got, tt.want)
			}
		})
	}
}
