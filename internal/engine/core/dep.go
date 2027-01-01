package core

import (
	"context"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/engine/request"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type Dep interface {
	PinHelpers(
		doc request.RunDoc,
		req *restfile.Request,
		env vars.Environment,
		sc request.RunScope,
	) request.RunScope
	EvalOverlay(
		ctx context.Context,
		doc request.RunDoc,
		req *restfile.Request,
		env vars.Environment,
		sc request.RunScope,
		line int,
		locals rts.Locals,
	) (vars.NameMap[vars.Value], vars.NameMap[error])
	NeedsRequest(
		ctx context.Context,
		doc request.RunDoc,
		req *restfile.Request,
		env vars.Environment,
		sc request.RunScope,
	) []string
	EvalRunVars(
		ctx context.Context,
		doc request.RunDoc,
		req *restfile.Request,
		env vars.Environment,
		sc request.RunScope,
		decls []restfile.RunVar,
	) (vars.NameMap[string], error)
	ExecuteWith(
		doc *restfile.Document,
		req *restfile.Request,
		env vars.Environment,
		opt request.ExecOptions,
	) (engine.RequestResult, error)
	MaskResult(
		doc request.RunDoc,
		req *restfile.Request,
		env vars.Environment,
		res engine.RequestResult,
		secrets *vars.Secrets,
	) engine.RequestResult
	EvalCondition(
		ctx context.Context,
		doc request.RunDoc,
		req *restfile.Request,
		env vars.Environment,
		base string,
		spec *restfile.ConditionSpec,
		sc request.RunScope,
		locals rts.Locals,
	) (bool, string, error)
	EvalForEachItems(
		ctx context.Context,
		doc request.RunDoc,
		req *restfile.Request,
		env vars.Environment,
		base string,
		spec request.ForEachSpec,
		sc request.RunScope,
		locals rts.Locals,
	) ([]rts.Value, error)
	EvalValue(ctx context.Context, in request.EvalInput) (rts.Value, error)
	ClearLast()
	RunDoc(doc *restfile.Document) request.RunDoc
	ValueString(ctx context.Context, pos rts.Pos, v rts.Value) (string, error)
}
