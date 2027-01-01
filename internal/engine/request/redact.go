package request

import (
	"cmp"
	"slices"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/engine"
	httptarget "github.com/unkn0wn-root/resterm/internal/http/target"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// MaskResult masks a step that ended before it sent a request, as ExecuteWith
// does for the others. secrets holds the values that the step worked out.
func (e *Engine) MaskResult(
	d RunDoc,
	req *restfile.Request,
	src vars.Environment,
	res engine.RequestResult,
	secrets *vars.Secrets,
) engine.RequestResult {
	res.RuntimeSecrets = e.secretValues(d.Doc, req, ResolveEnvironment(src, d.Doc, req), secrets.Values()...)
	res.OwnSecrets = OwnSecrets(cmp.Or(res.Executed, req), res.Response)
	return redactResult(res)
}

// Results are redacted at the engine boundary because errors and test output
// can be rendered directly by the UI, workflows, and history. The complete
// secret set is returned for callers that render additional text. Wrapped
// errors retain their original cause for errors.Is and errors.As.
func redactResult(res engine.RequestResult) engine.RequestResult {
	sec := redact.New(slices.Concat(res.RuntimeSecrets, res.OwnSecrets)...)
	// URL usernames can contain tokens missing from the secret set.
	mask := func(s string) string { return sec.Text(httptarget.RedactLogins(s)) }
	res.Err = diag.Redact(res.Err, mask)
	res.ScriptErr = diag.Redact(res.ScriptErr, mask)
	res.Tests = slices.Clone(res.Tests)
	for i := range res.Tests {
		res.Tests[i].Name = mask(res.Tests[i].Name)
		res.Tests[i].Message = mask(res.Tests[i].Message)
	}
	if res.Stream != nil {
		st := *res.Stream
		st.Err = diag.Redact(st.Err, mask)
		res.Stream = &st
	}
	res.Warnings = slices.Clone(res.Warnings)
	for i := range res.Warnings {
		res.Warnings[i] = mask(res.Warnings[i])
	}
	res.SkipReason = mask(res.SkipReason)
	return res
}
