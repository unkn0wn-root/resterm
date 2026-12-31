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

### CaptureErr
# @name CaptureErr
# @setting capture.strict true
# @capture global x {{response.json.no.such}}
GET HOST/ok

### CaptureRTS
# @name CaptureRTS
# @capture global x nosuch()
GET HOST/ok

### BadRunVar
# @name BadRunVar
# @run var x = {{$randomInt(x)}}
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
		middle, cond string
		want         []string
	}{
		"refused connection":   {"# @step using=Dead", "last.statusCode == 200", []string{"GET /ok"}},
		"undefined variable":   {"# @step using=Undefined", "last.statusCode == 200", []string{"GET /ok"}},
		"refused stream":       {"# @step using=Stream", "last.statusCode == 200", []string{"GET /ok", "GET /deny"}},
		"refused stream, 403":  {"# @step using=Stream", "last.statusCode == 403", []string{"GET /ok", "GET /deny", "DELETE /del"}},
		"success":              {"# @step using=Ok", "last.statusCode == 200", []string{"GET /ok", "GET /ok", "DELETE /del"}},
		"failed assertion":     {"# @step using=Assert", "last.statusCode == 200", []string{"GET /ok", "GET /ok", "DELETE /del"}},
		"strict capture error": {"# @step using=CaptureErr", "last.statusCode == 200", []string{"GET /ok", "GET /ok", "DELETE /del"}},
		"rts capture error":    {"# @step using=CaptureRTS", "last.statusCode == 200", []string{"GET /ok", "GET /ok", "DELETE /del"}},
		"skipped request":      {"# @step using=Skip", "last.statusCode == 200", []string{"GET /ok", "DELETE /del"}},
		"skipped step":         {"# @when false\n# @step using=Ok", "last.statusCode == 200", []string{"GET /ok", "DELETE /del"}},
		"empty for-each":       {"# @for-each [] as i\n# @step using=Ok", "last.statusCode == 200", []string{"GET /ok", "DELETE /del"}},
		"broken step when":     {"# @when nosuch()\n# @step using=Ok", "last.statusCode == 200", []string{"GET /ok"}},
		"broken for-each expr": {"# @for-each nosuch as i\n# @step using=Ok", "last.statusCode == 200", []string{"GET /ok"}},
		"broken run var":       {"# @step using=BadRunVar", "last.statusCode == 200", []string{"GET /ok"}},
		"broken step var":      {"# @step using=Ok vars.request.v={{nosuch}}", "last.statusCode == 200", []string{"GET /ok"}},
		"failed if branch":     {"# @if true fail=stop", "last.statusCode == 200", []string{"GET /ok"}},
		"skipped if no match":  {"# @if false run=Ok", "last.statusCode == 200", []string{"GET /ok", "DELETE /del"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, _ := runWorkflow(t, "### flow\n# @workflow w on-failure=continue\n# @step using=Ok\n"+
				tt.middle+"\n# @if "+tt.cond+" run=Del"+reqs)
			if !slices.Equal(got, tt.want) {
				t.Errorf("sent %q, want %q", got, tt.want)
			}
		})
	}
}
