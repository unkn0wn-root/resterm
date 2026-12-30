package parser

import (
	"errors"

	"github.com/unkn0wn-root/resterm/internal/directive"
	k8sbuilder "github.com/unkn0wn-root/resterm/internal/parser/builder/k8s"
	sshbuilder "github.com/unkn0wn-root/resterm/internal/parser/builder/ssh"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func (b *documentBuilder) handleSSHDirective(d parsedDirective) directiveOutcome {
	if d.Name != directive.SSH {
		return directiveIgnored
	}

	res, err := sshbuilder.ParseDirective(d.Args)
	b.report(d, err)
	if fatalErr(err) {
		b.addInvalidSSHProfile(d.lines.Start, res.Profile, withoutWarnings(err))
		if res.Profile.Scope == directive.ScopeRequest {
			b.needRequest(d.lines.Start)
		}
		return directiveRejected
	}

	switch res.Scope {
	case directive.ScopeRequest:
		b.needRequest(d.lines.Start)
		if b.request.k8s != nil {
			return b.reject(d, "@ssh cannot be combined with @k8s on the same request")
		}
		if b.request.ssh != nil {
			return b.reject(d, "@ssh already defined for this request")
		}
		if res.PersistIgnored {
			b.warn(d, "@ssh request scope ignores persist")
		}
		b.request.ssh = res.Spec
	case directive.ScopeGlobal, directive.ScopeFile:
		// Share a broken profile as invalid, so requests in other files fail with its error.
		res.Profile.Scope = res.Scope
		var spaced *directive.SpacedOptionsError
		var op *directive.OpOptionError
		if errors.As(err, &spaced) || errors.As(err, &op) {
			b.addInvalidSSHProfile(d.lines.Start, res.Profile, withoutWarnings(err))
			return directiveRejected
		}
		res.Profile.Line = d.lines.Start
		b.file.ssh = append(b.file.ssh, res.Profile)
	}
	return directiveApplied
}

func (b *documentBuilder) handleK8sDirective(d parsedDirective) directiveOutcome {
	if d.Name != directive.K8s {
		return directiveIgnored
	}

	res, err := k8sbuilder.ParseDirective(d.Args)
	b.report(d, err)
	if fatalErr(err) {
		b.addInvalidK8sProfile(d.lines.Start, res.Profile, withoutWarnings(err))
		if res.Profile.Scope == directive.ScopeRequest {
			b.needRequest(d.lines.Start)
		}
		return directiveRejected
	}

	switch res.Scope {
	case directive.ScopeRequest:
		b.needRequest(d.lines.Start)
		if b.request.ssh != nil {
			return b.reject(d, "@k8s cannot be combined with @ssh on the same request")
		}
		if b.request.k8s != nil {
			return b.reject(d, "@k8s already defined for this request")
		}
		if res.PersistIgnored {
			b.warn(d, "@k8s request scope ignores persist")
		}
		b.request.k8s = res.Spec
	case directive.ScopeGlobal, directive.ScopeFile:
		res.Profile.Scope = res.Scope
		var spaced *directive.SpacedOptionsError
		var op *directive.OpOptionError
		if errors.As(err, &spaced) || errors.As(err, &op) {
			b.addInvalidK8sProfile(d.lines.Start, res.Profile, withoutWarnings(err))
			return directiveRejected
		}
		res.Profile.Line = d.lines.Start
		b.file.k8s = append(b.file.k8s, res.Profile)
	}
	return directiveApplied
}

func (b *documentBuilder) addInvalidK8sProfile(
	line int,
	prof restfile.K8sProfile,
	err error,
) {
	if prof.Scope != directive.ScopeGlobal && prof.Scope != directive.ScopeFile {
		return
	}
	prof.Line = line
	prof.Err = err
	b.file.k8s = append(b.file.k8s, prof)
}

func (b *documentBuilder) addInvalidSSHProfile(
	line int,
	prof restfile.SSHProfile,
	err error,
) {
	if prof.Scope != directive.ScopeGlobal && prof.Scope != directive.ScopeFile {
		return
	}
	prof.Line = line
	prof.Err = err
	b.file.ssh = append(b.file.ssh, prof)
}
