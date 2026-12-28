package parser

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/restfile"
)

// Typos used to vanish without a word. Warning and not error, so the rest of
// the directive still applies.
func TestUnknownOptionsWarnWithoutDiscardingTheDirective(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "ssh",
			src:  "### r\n# @ssh host=jump userr=bob\nGET http://x\n",
			want: `unknown @ssh option "userr"`,
		},
		{
			name: "k8s",
			src:  "### r\n# @k8s target=pod/api port=8080 namespac=dev\nGET http://x\n",
			want: `unknown @k8s option "namespac"`,
		},
		{
			name: "sse",
			src:  "### r\n# @sse max-event=5\nGET http://x\n",
			want: `unknown @sse option "max-event"`,
		},
		{
			name: "websocket",
			src:  "### r\n# @websocket compresion=true\nWS wss://x\n",
			want: `unknown @websocket option "compresion"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("t.http", []byte(tt.src))
			if len(doc.Errors) != 0 {
				t.Fatalf("expected no errors, got %v", doc.Errors)
			}
			if !hasParseMessage(doc.Warnings, tt.want) {
				t.Fatalf("expected warning %q, got %v", tt.want, doc.Warnings)
			}
			if len(doc.Requests) != 1 {
				t.Fatalf("request was discarded, got %d requests", len(doc.Requests))
			}
		})
	}
}

func TestOptionAliasesConflictWithoutBeingUnknown(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "ssh known hosts",
			src:  "### r\n# @ssh host=h known-hosts=a known_hosts=b\nGET http://x\n",
			want: `@ssh options "known-hosts", "known_hosts" are the same option`,
		},
		{
			name: "ssh strict",
			src:  "### r\n# @ssh host=h strict_hostkey=yes strict-hostkey=no\nGET http://x\n",
			want: `@ssh options "strict-hostkey", "strict_hostkey" are the same option`,
		},
		{
			name: "ssh strict with an empty spelling",
			src:  "### r\n# @ssh host=h strict_hostkey= strict-hostkey=false\nGET http://x\n",
			want: `@ssh options "strict-hostkey", "strict_hostkey" are the same option`,
		},
		{
			name: "k8s local port",
			src:  "### r\n# @k8s target=pod/api port=1 local_port=2 local-port=3\nGET http://x\n",
			want: `@k8s options "local-port", "local_port" are the same option`,
		},
		{
			name: "sse idle",
			src:  "### r\n# @sse idle=1s idle-timeout=2s\nGET http://x\n",
			want: `@sse options "idle", "idle-timeout" are the same option`,
		},
		{
			name: "every spelling of the group is named",
			src:  "### r\n# @k8s target=pod/api port=1 local_port=2 local-port=3 localport=4\nGET http://x\n",
			want: `@k8s options "local-port", "local_port", "localport" are the same option`,
		},
		{
			name: "workflow step run and using",
			src:  "# @workflow f\n# @step one using=A run=B\n",
			want: `@step options "run", "using" are the same option`,
		},
		{
			name: "workflow branch run and using",
			src:  "# @workflow f\n# @if last.status == 200 run=A using=B\n# @endif\n",
			want: `@if options "run", "using" are the same option`,
		},
		{
			name: "workflow on-failure",
			src:  "# @workflow f on-failure=stop onfailure=continue\n# @step one using=A\n",
			want: `@workflow options "on-failure", "onfailure" are the same option`,
		},
		{
			name: "k8s target kind",
			src:  "### r\n# @k8s service=api svc=api-canary port=8080\nGET http://x\n",
			want: `@k8s options "service", "svc" are the same option`,
		},
		{
			name: "script lang and language",
			src:  "### r\nGET http://x\n# @script test lang=js language=rts\n> tests.assert(true)\n",
			want: `@script options "lang", "language" are the same option`,
		},
		{
			name: "rts lang and language",
			src:  "### r\n# @rts pre-request lang=rts language=rts\nGET http://x\n",
			want: `@rts options "lang", "language" are the same option`,
		},
		{
			name: "compare baseline",
			src:  "### r\n# @compare dev stage base=dev baseline=stage\nGET http://x\n",
			want: `@compare options "base", "baseline" are the same option`,
		},
		{
			name: "one spelling is not a conflict",
			src:  "### r\n# @k8s target=pod/api port=1 kube-context=c\nGET http://x\n",
		},
		{
			name: "a spelling without a value is not a conflict",
			src:  "### r\n# @ssh host=h known-hosts=a known_hosts=\nGET http://x\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("t.http", []byte(tt.src))
			if hasParseMessage(doc.Warnings, "unknown") {
				t.Fatalf("alias reported as unknown: %v", doc.Warnings)
			}
			if tt.want == "" {
				if len(doc.Errors) != 0 {
					t.Fatalf("expected no errors, got %v", doc.Errors)
				}
				return
			}
			if !hasParseMessage(doc.Errors, tt.want) {
				t.Fatalf("errors = %v, want %q", doc.Errors, tt.want)
			}
		})
	}
}

func TestBareValueOptionNeedsAValue(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		want  string
		check func(*restfile.Document) error
	}{
		{
			name: "poll every",
			src:  "### r\n# @poll every until=true\nGET http://x\n",
			want: `@poll option "every" needs a value. Write it as every=value`,
		},
		{
			name: "retry-backoff jitter",
			src:  "### r\n# @retry count=1\n# @retry-backoff exponential(1s, 2s) jitter\nGET http://x\n",
			want: `@retry-backoff option "jitter" needs a value. Write it as jitter=value`,
		},
		{
			name: "ssh port",
			src:  "### r\n# @ssh host=h port\nGET http://x\n",
			want: `@ssh option "port" needs a value. Write it as port=value`,
		},
		{
			name: "k8s global namespace",
			src:  "# @k8s global dev namespace pod=x port=80\n\n### r\nGET http://x\n",
			want: `@k8s option "namespace" needs a value. Write it as namespace=value`,
		},
		{
			name: "every bare key is named",
			src:  "### r\n# @ssh host=h user port\nGET http://x\n",
			want: `@ssh options "port", "user" need values. Write them as key=value`,
		},
		{
			name: "bare key in capitals",
			src:  "### r\n# @ssh host=h PORT\nGET http://x\n",
			want: `@ssh option "port" needs a value. Write it as port=value`,
		},
		{
			name: "ssh bare alias beside a value",
			src:  "### r\n# @ssh host=h password=x pass\nGET http://x\n",
			want: `@ssh option "pass" needs a value. Write it as pass=value`,
		},
		{
			name: "k8s bare alias beside a value",
			src:  "### r\n# @k8s target=pod/api port=80 namespace=dev ns\nGET http://x\n",
			want: `@k8s option "ns" needs a value. Write it as ns=value`,
		},
		{
			name: "sse bare alias beside a value",
			src:  "### r\n# @sse idle=1s idle-timeout\nGET http://x\n",
			want: `@sse option "idle-timeout" needs a value. Write it as idle-timeout=value`,
		},
		{
			name: "ssh use",
			src:  "### r\n# @ssh host=h use\nGET http://x\n",
			want: `@ssh option "use" needs a value. Write it as use=value`,
		},
		{
			name: "k8s use",
			src:  "### r\n# @k8s target=pod/api port=80 use\nGET http://x\n",
			want: `@k8s option "use" needs a value. Write it as use=value`,
		},
		{
			name: "retry count",
			src:  "### r\n# @retry count\nGET http://x\n",
			want: `@retry option "count" needs a value. Write it as count=value`,
		},
		{
			name: "profile delay",
			src:  "### r\n# @profile count=5 delay\nGET http://x\n",
			want: `@profile option "delay" needs a value. Write it as delay=value`,
		},
		{
			name: "mock method",
			src:  "# @mock method path=/x\nHTTP/1.1 200 OK\n",
			want: `@mock option "method" needs a value. Write it as method=value`,
		},
		{
			name: "mock path",
			src:  "# @mock method=GET path\nHTTP/1.1 200 OK\n",
			want: `@mock option "path" needs a value. Write it as path=value`,
		},
		{
			name: "mock name",
			src:  "# @mock method=GET path=/x name\nHTTP/1.1 200 OK\n",
			want: `@mock option "name" needs a value. Write it as name=value`,
		},
		{
			name: "mock sequence",
			src:  "# @mock method=GET path=/x sequence\nHTTP/1.1 200 OK\n",
			want: `@mock option "sequence" needs a value. Write it as sequence=value`,
		},
		{
			name: "match json",
			src:  "# @mock method=GET path=/x\n# @match json\nHTTP/1.1 200 OK\n",
			want: `@match option "json" needs a value. Write it as json=value`,
		},
		{
			name: "expect calls",
			src:  "# @mock method=GET path=/x\n# @expect calls\nHTTP/1.1 200 OK\n",
			want: `@expect option "calls" needs a value. Write it as calls=value`,
		},
		{
			name: "workflow on-failure",
			src:  "# @workflow w on-failure\n# @step A using=A\n",
			want: `@workflow option "on-failure" needs a value. Write it as on-failure=value`,
		},
		{
			name: "workflow onfailure",
			src:  "# @workflow w onfailure\n# @step A using=A\n",
			want: `@workflow option "onfailure" needs a value. Write it as onfailure=value`,
		},
		{
			name: "workflow on-failure beside a bare alias",
			src:  "# @workflow w on-failure=continue onfailure\n# @step A using=A\n",
			want: `@workflow option "onfailure" needs a value. Write it as onfailure=value`,
			check: func(doc *restfile.Document) error {
				if got := doc.Workflows[0].DefaultOnFailure; got != restfile.WorkflowOnFailureContinue {
					return fmt.Errorf("on-failure = %q, want continue", got)
				}
				return nil
			},
		},
		{
			name: "step using",
			src:  "# @workflow w\n# @step A using\n",
			want: `@step option "using" needs a value. Write it as using=value`,
		},
		{
			name: "step run",
			src:  "# @workflow w\n# @step A run\n",
			want: `@step option "run" needs a value. Write it as run=value`,
		},
		{
			name: "step name without using",
			src:  "# @workflow w\n# @step A name\n",
			want: "@step missing using request",
		},
		{
			name: "step on-failure",
			src:  "# @workflow w\n# @step A using=A on-failure\n",
			want: `@step option "on-failure" needs a value. Write it as on-failure=value`,
			check: func(doc *restfile.Document) error {
				if opts := doc.Workflows[0].Steps[0].Options; len(opts) != 0 {
					return fmt.Errorf("step options = %v, want none", opts)
				}
				return nil
			},
		},
		{
			name: "step expect.status",
			src:  "# @workflow w\n# @step A using=A expect.status\n",
			want: `@step option "expect.status" needs a value. Write it as expect.status=value`,
		},
		{
			name: "branch fail",
			src:  "# @workflow w\n# @step A using=A\n# @if last.status == 200 run=A fail\n",
			want: `@if option "fail" needs a value. Write it as fail=value`,
		},
		{
			name: "branch bare alias beside a value",
			src:  "# @workflow w\n# @step A using=A\n# @if last.status == 200 run=A using\n",
			want: `@if option "using" needs a value. Write it as using=value`,
		},
		{
			name: "ssh switch",
			src:  "### r\n# @ssh host=h agent\nGET http://x\n",
		},
		{
			name: "k8s switch",
			src:  "### r\n# @k8s target=pod/api port=80 persist\nGET http://x\n",
		},
		{
			name: "websocket switch",
			src:  "### r\n# @websocket compression\nWS wss://x\n",
		},
		{
			name: "mock switches",
			src:  "# @mock method=GET path=/x default interpolate\nHTTP/1.1 200 OK\n",
		},
		{
			name: "empty mock default",
			src:  "# @mock method=GET path=/x default=\nHTTP/1.1 200 OK\n",
			check: func(doc *restfile.Document) error {
				if !doc.Mocks[0].Default {
					return errors.New("mock is not the default, want default= to turn it on")
				}
				return nil
			},
		},
		{
			name: "empty mock interpolate",
			src:  "# @mock method=GET path=/x interpolate=\nHTTP/1.1 200 OK\n",
			check: func(doc *restfile.Document) error {
				if doc.Mocks[0].DisableInterpolation {
					return errors.New("interpolation is off, want interpolate= to keep it on")
				}
				return nil
			},
		},
		{
			name: "setting flag",
			src:  "### r\n# @setting timeout\nGET http://x\n",
		},
		{
			name: "free-form step option",
			src:  "# @workflow w\n# @step A using=A custom\n",
		},
		{
			name: "free-form workflow option",
			src:  "# @workflow w custom\n# @step A using=A\n",
		},
		{
			name: "empty value",
			src:  "### r\n# @retry count=1\n# @retry-backoff exponential(1s, 2s) jitter=\nGET http://x\n",
		},
		{
			name: "empty retry count",
			src:  "### r\n# @retry count=\nGET http://x\n",
			want: "@retry count is required",
		},
		{
			name: "empty mock method",
			src:  "# @mock method= path=/x\nHTTP/1.1 200 OK\n",
			want: "@mock method is required",
		},
		{
			name: "empty mock sequence",
			src:  "# @mock method=GET path=/x sequence=\nHTTP/1.1 200 OK\n",
			want: "@mock sequence name cannot be empty",
		},
		{
			name: "empty expect calls",
			src:  "# @mock method=GET path=/x\n# @expect calls=\nHTTP/1.1 200 OK\n",
			want: "@expect calls is required",
		},
		{
			name: "empty step expect.status",
			src:  "# @workflow w\n# @step A using=A expect.status=\n",
			want: "expect.status requires a value",
		},
		{
			name: "empty workflow on-failure",
			src:  "# @workflow w on-failure=\n# @step A using=A\n",
			want: "@workflow on-failure must be stop or continue",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("t.http", []byte(tt.src))
			if hasParseMessage(doc.Warnings, "unknown") {
				t.Fatalf("bare key reported as unknown: %v", doc.Warnings)
			}
			var msgs []string
			for _, e := range doc.Errors {
				msgs = append(msgs, e.Message)
			}
			if got := strings.Join(msgs, "\n"); got != tt.want {
				t.Fatalf("errors = %q, want %q", got, tt.want)
			}
			if tt.check == nil {
				return
			}
			if err := tt.check(doc); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestBareValueKeyRejectsSharedProfiles(t *testing.T) {
	src := "# @ssh global prod host=h user\n# @k8s global dev namespace pod=x port=80\n"
	doc := Parse("/ws/defs.http", []byte(src))
	if len(doc.Errors) != 2 {
		t.Fatalf("errors = %v, want one per line", doc.Errors)
	}
	want := `@ssh option "user" needs a value. Write it as user=value`
	if len(doc.SSH) != 1 || doc.SSH[0].Err == nil || doc.SSH[0].Err.Error() != want {
		t.Fatalf("ssh = %+v, want the profile kept as invalid", doc.SSH)
	}
	want = `@k8s option "namespace" needs a value. Write it as namespace=value`
	if len(doc.K8s) != 1 || doc.K8s[0].Err == nil || doc.K8s[0].Err.Error() != want {
		t.Fatalf("k8s = %+v, want the profile kept as invalid", doc.K8s)
	}
}

func TestTunnelErrorsKeepOptionFindings(t *testing.T) {
	const (
		sshReq    = "@ssh requires host or use="
		sshGlobal = "@ssh global scope requires host"
		sshFile   = "@ssh file scope requires host"
		sshLoose  = "@ssh contains text that is not an option. Use quotes around a value that has spaces"
		k8sReq    = "@k8s requires target and port or use="
		k8sGlobal = "@k8s global scope requires target and port"
		k8sFile   = "@k8s file scope requires target and port"
	)
	missing := func(dir, key string) string {
		return fmt.Sprintf("%s option %q needs a value. Write it as %s=value", dir, key, key)
	}
	tests := []struct {
		name    string
		line    string
		errs    []string
		warns   []string
		profile string
	}{
		{
			name: "ssh bare option",
			line: "@ssh prof port",
			errs: []string{sshReq, missing("@ssh", "port")},
		},
		{
			name: "ssh bare host",
			line: "@ssh prof host",
			errs: []string{missing("@ssh", "host")},
		},
		{
			name: "ssh bare use",
			line: "@ssh prof use",
			errs: []string{missing("@ssh", "use")},
		},
		{
			name: "ssh bare host after a value",
			line: "@ssh host=h host",
			errs: []string{`@ssh option "host" is repeated`, missing("@ssh", "host")},
		},
		{
			name:  "ssh unknown option",
			line:  "@ssh prof userr=x",
			errs:  []string{sshReq},
			warns: []string{`unknown @ssh option "userr"`},
		},
		{
			name:  "ssh invalid options",
			line:  "@ssh host=h agent=maybe persist=maybe userr=x",
			errs:  []string{"invalid @ssh agent. Use true or false", "invalid @ssh persist. Use true or false"},
			warns: []string{`unknown @ssh option "userr"`},
		},
		{
			name: "ssh valid",
			line: "@ssh prof host=h",
		},
		{
			name:    "ssh global bare option",
			line:    "@ssh global prof port",
			errs:    []string{sshGlobal, missing("@ssh", "port")},
			profile: "prof",
		},
		{
			name:    "ssh global bare host",
			line:    "@ssh global prof host",
			errs:    []string{missing("@ssh", "host")},
			profile: "prof",
		},
		{
			name:    "ssh global bare use",
			line:    "@ssh global prof use",
			errs:    []string{sshGlobal, missing("@ssh", "use")},
			profile: "prof",
		},
		{
			name:    "ssh global bare host after a value",
			line:    "@ssh global prof host=h host",
			errs:    []string{`@ssh option "host" is repeated`, missing("@ssh", "host")},
			profile: "prof",
		},
		{
			name:    "ssh global unknown option",
			line:    "@ssh global prof userr=x",
			errs:    []string{sshGlobal},
			warns:   []string{`unknown @ssh option "userr"`},
			profile: "prof",
		},
		{
			name:    "ssh global alias conflict",
			line:    "@ssh global prof password=a pass=b",
			errs:    []string{sshGlobal, `@ssh options "pass", "password" are the same option`},
			profile: "prof",
		},
		{
			name:    "ssh global invalid option",
			line:    "@ssh global prof host=h persist=maybe timeout",
			errs:    []string{"invalid @ssh persist. Use true or false", missing("@ssh", "timeout")},
			profile: "prof",
		},
		{
			name:    "ssh global unknown option with a host",
			line:    "@ssh global prof host=h userr=x",
			warns:   []string{`unknown @ssh option "userr"`},
			profile: "prof",
		},
		{
			name: "ssh loose word",
			line: "@ssh host=h password=correct horse agent=maybe",
			errs: []string{sshLoose},
		},
		{
			name: "ssh repeated loose word",
			line: "@ssh host=h password=very very very horse",
			errs: []string{sshLoose},
		},
		{
			name: "ssh switches and a quoted password",
			line: `@ssh host=h password="correct horse" agent strict_hostkey`,
		},
		{
			name:    "ssh global loose word",
			line:    "@ssh global prof host=h password=correct horse",
			errs:    []string{sshLoose},
			profile: "prof",
		},
		{
			name:    "ssh global valid",
			line:    "@ssh global prof host=h",
			profile: "prof",
		},
		{
			name:    "ssh file bare option",
			line:    "@ssh file prof port",
			errs:    []string{sshFile, missing("@ssh", "port")},
			profile: "prof",
		},
		{
			name: "k8s bare option",
			line: "@k8s pod=api namespace",
			errs: []string{k8sReq, missing("@k8s", "namespace")},
		},
		{
			name: "k8s bare port",
			line: "@k8s pod=api port",
			errs: []string{missing("@k8s", "port")},
		},
		{
			name: "k8s bare port without a target",
			line: "@k8s prof port",
			errs: []string{k8sReq, missing("@k8s", "port")},
		},
		{
			name: "k8s bare target",
			line: "@k8s prof target port=80",
			errs: []string{missing("@k8s", "target")},
		},
		{
			name: "k8s bare pod",
			line: "@k8s prof pod port=80",
			errs: []string{missing("@k8s", "pod")},
		},
		{
			name: "k8s bare service",
			line: "@k8s prof svc port=80",
			errs: []string{missing("@k8s", "svc")},
		},
		{
			name: "k8s bare use",
			line: "@k8s prof use",
			errs: []string{missing("@k8s", "use")},
		},
		{
			name:  "k8s unknown option",
			line:  "@k8s pod=api userr=x",
			errs:  []string{k8sReq},
			warns: []string{`unknown @k8s option "userr"`},
		},
		{
			name: "k8s alias conflict",
			line: "@k8s pod=api namespace=a ns=b",
			errs: []string{k8sReq, `@k8s options "namespace", "ns" are the same option`},
		},
		{
			name: "k8s invalid options",
			line: "@k8s pod=api port=99999 local_port=0 retries=-1 userr=x",
			errs: []string{
				`invalid @k8s port: "99999"`,
				`invalid @k8s local_port: "0"`,
				`invalid @k8s retries: "-1"`,
			},
			warns: []string{`unknown @k8s option "userr"`},
		},
		{
			name: "k8s invalid option and alias conflict",
			line: "@k8s pod=api port=80 persist=maybe namespace=a ns=b",
			errs: []string{`invalid @k8s persist: "maybe"`, `@k8s options "namespace", "ns" are the same option`},
		},
		{
			name: "k8s several targets",
			line: "@k8s pod=a svc=b sts=c port=80",
			errs: []string{"multiple @k8s targets specified"},
		},
		{
			name: "k8s invalid target before a kind",
			line: "@k8s target=bad/x svc=b port=80",
			errs: []string{`invalid @k8s target: invalid target kind "bad"`},
		},
		{
			name: "k8s valid",
			line: "@k8s pod=api port=80",
		},
		{
			name:    "k8s global bare option",
			line:    "@k8s global prof pod=api namespace",
			errs:    []string{k8sGlobal, missing("@k8s", "namespace")},
			profile: "prof",
		},
		{
			name:    "k8s global bare port",
			line:    "@k8s global prof pod=api port",
			errs:    []string{missing("@k8s", "port")},
			profile: "prof",
		},
		{
			name:    "k8s global bare port after a value",
			line:    "@k8s global prof pod=api port=80 port",
			errs:    []string{`@k8s option "port" is repeated`, missing("@k8s", "port")},
			profile: "prof",
		},
		{
			name:    "k8s global bare target without a port",
			line:    "@k8s global prof pod=api target",
			errs:    []string{k8sGlobal, missing("@k8s", "target")},
			profile: "prof",
		},
		{
			name:    "k8s global bare use",
			line:    "@k8s global prof use",
			errs:    []string{k8sGlobal, missing("@k8s", "use")},
			profile: "prof",
		},
		{
			name:    "k8s global spaced port",
			line:    "@k8s global prof pod=api port = 80",
			errs:    []string{`@k8s option "port" has spaces around =. Write it as key=value`, k8sGlobal},
			profile: "prof",
		},
		{
			name:    "k8s global quoted port",
			line:    `@k8s global prof pod=api "port=80"`,
			errs:    []string{k8sGlobal},
			warns:   []string{`@k8s option "port" is quoted. Write it as port="value"`},
			profile: "prof",
		},
		{
			name: "k8s global spaced and operator options",
			line: "@k8s global prof pod=api port=80 persist = false retries<=3",
			errs: []string{
				`@k8s option "persist" has spaces around =. Write it as key=value`,
				`@k8s option "retries" takes = instead of <=. Write it as retries=value`,
			},
			profile: "prof",
		},
		{
			name:    "k8s global loose word",
			line:    "@k8s global prof pod=api port=80 api-2",
			warns:   []string{`unknown @k8s option "api-2"`},
			profile: "prof",
		},
		{
			name:    "k8s global unknown option",
			line:    "@k8s global prof pod=api userr=x",
			errs:    []string{k8sGlobal},
			warns:   []string{`unknown @k8s option "userr"`},
			profile: "prof",
		},
		{
			name:    "k8s global alias conflict",
			line:    "@k8s global prof pod=api namespace=a ns=b",
			errs:    []string{k8sGlobal, `@k8s options "namespace", "ns" are the same option`},
			profile: "prof",
		},
		{
			name:    "k8s global repeated option",
			line:    "@k8s global prof pod=api port=80 port=81",
			errs:    []string{`@k8s option "port" is repeated`},
			profile: "prof",
		},
		{
			name:    "k8s global alias conflict with a target and port",
			line:    "@k8s global prof pod=api port=80 namespace=a ns=b",
			errs:    []string{`@k8s options "namespace", "ns" are the same option`},
			profile: "prof",
		},
		{
			name:    "k8s global invalid options",
			line:    "@k8s global prof pod=api port=99999 local_port=0",
			errs:    []string{`invalid @k8s port: "99999"`, `invalid @k8s local_port: "0"`},
			profile: "prof",
		},
		{
			name:    "k8s global valid",
			line:    "@k8s global prof pod=api port=80",
			profile: "prof",
		},
		{
			name:    "k8s file bare option",
			line:    "@k8s file prof pod=api namespace",
			errs:    []string{k8sFile, missing("@k8s", "namespace")},
			profile: "prof",
		},
	}

	messages := func(list []restfile.ParseDiagnostic) []string {
		var out []string
		for _, d := range list {
			out = append(out, d.Message)
		}
		return out
	}
	texts := func(err error) []string {
		var out []string
		for _, err := range leaves(err) {
			out = append(out, err.Error())
		}
		return out
	}
	shared := func(name string, line int, errs []string) string {
		return fmt.Sprintf("%s line %d errors=%q", name, line, errs)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("/ws/t.http", []byte("### r\n# "+tt.line+"\nGET http://x\n"))
			if got := messages(doc.Errors); !slices.Equal(got, tt.errs) {
				t.Fatalf("errors = %q, want %q", got, tt.errs)
			}
			if got := messages(doc.Warnings); !slices.Equal(got, tt.warns) {
				t.Fatalf("warnings = %q, want %q", got, tt.warns)
			}
			var got, want []string
			for _, p := range doc.SSH {
				got = append(got, shared(p.Name, p.Line, texts(p.Err)))
			}
			for _, p := range doc.K8s {
				got = append(got, shared(p.Name, p.Line, texts(p.Err)))
			}
			if tt.profile != "" {
				want = []string{shared(tt.profile, 2, tt.errs)}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("shared profiles = %q, want %q", got, want)
			}
		})
	}
}

func TestStreamValueOptionsNeedAValue(t *testing.T) {
	tests := []struct {
		tag  string
		src  string
		keys []string
	}{
		{
			tag: "@sse",
			src: "### r\n# @sse %s\nGET http://x\n",
			keys: []string{
				"duration", "timeout", "idle", "idle-timeout", "max-events", "max-bytes", "limit-bytes",
				"max-line-bytes", "max-event-bytes",
			},
		},
		{
			tag:  "@websocket",
			src:  "### r\n# @websocket %s\nWS wss://x\n",
			keys: []string{"timeout", "idle", "idle-timeout", "max-message-bytes", "subprotocol", "subprotocols"},
		},
	}

	for _, tt := range tests {
		for _, key := range tt.keys {
			t.Run(tt.tag+" "+key, func(t *testing.T) {
				doc := Parse("t.http", []byte(fmt.Sprintf(tt.src, key)))
				want := fmt.Sprintf("%s option %q needs a value. Write it as %s=value", tt.tag, key, key)
				if len(doc.Errors) != 1 || doc.Errors[0].Message != want {
					t.Fatalf("errors = %v, want %q", doc.Errors, want)
				}
			})
		}
	}
}

// yes/no/on/off work everywhere else, so they have to work here too.
func TestWebSocketCompressionAcceptsEveryBooleanSpelling(t *testing.T) {
	on := []string{"true", "yes", "on", "1", "t"}
	off := []string{"false", "no", "off", "0", "f"}

	check := func(t *testing.T, value string, want bool) {
		t.Helper()
		src := "### r\n# @websocket compression=" + value + "\nWS wss://x\n"
		doc := Parse("t.http", []byte(src))
		if len(doc.Errors) != 0 {
			t.Fatalf("compression=%s: %v", value, doc.Errors)
		}
		req := firstRequest(t, doc)
		if req.WebSocket == nil {
			t.Fatalf("compression=%s: no websocket request", value)
		}
		got, ok := req.WebSocket.Options.Compression.Get()
		if !ok {
			t.Fatalf("compression=%s: option not recorded", value)
		}
		if got != want {
			t.Fatalf("compression=%s = %t, want %t", value, got, want)
		}
	}

	for _, value := range on {
		check(t, value, true)
	}
	for _, value := range off {
		check(t, value, false)
	}

	doc := Parse("t.http", []byte("### r\n# @websocket compression=maybe\nWS wss://x\n"))
	if !hasParseMessage(doc.Errors, "expected true or false") {
		t.Fatalf("expected an error for a non-boolean, got %v", doc.Errors)
	}
}

func firstRequest(t *testing.T, doc *restfile.Document) *restfile.Request {
	t.Helper()
	if len(doc.Requests) == 0 {
		t.Fatal("no requests parsed")
	}
	return doc.Requests[0]
}

// @setting and @settings have to agree on a key written without a value. Only
// the parser can tell a flag apart from a value that was written empty.
func TestBareSettingKeyIsAFlag(t *testing.T) {
	tests := []struct {
		name string
		src  string
		key  string
		want string
	}{
		{
			name: "setting flag",
			src:  "### r\nGET http://x\n# @setting insecure\n",
			key:  "insecure",
			want: "true",
		},
		{
			name: "settings flag",
			src:  "### r\nGET http://x\n# @settings insecure\n",
			key:  "insecure",
			want: "true",
		},
		{
			name: "setting value still wins",
			src:  "### r\nGET http://x\n# @setting insecure false\n",
			key:  "insecure",
			want: "false",
		},
		{
			name: "flag on an unknown key",
			src:  "### r\nGET http://x\n# @setting feature.flag\n",
			key:  "feature.flag",
			want: "true",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("t.http", []byte(tt.src))
			if len(doc.Errors) != 0 {
				t.Fatalf("expected no errors, got %v", doc.Errors)
			}
			req := firstRequest(t, doc)
			if got := req.Settings[tt.key]; got != tt.want {
				t.Fatalf("settings[%q] = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

// Writing @setting with an equals sign is the @settings spelling, and it used
// to store a key with the equals sign in it that nothing would ever look up.
func TestSettingAcceptsTheEqualsSpelling(t *testing.T) {
	tests := []struct {
		name string
		src  string
		key  string
		want string
	}{
		{
			name: "boolean",
			src:  "### r\nGET http://x\n# @setting insecure=false\n",
			key:  "insecure",
			want: "false",
		},
		{
			name: "duration",
			src:  "### r\nGET http://x\n# @setting timeout=5s\n",
			key:  "timeout",
			want: "5s",
		},
		{
			name: "written empty stays empty",
			src:  "### r\nGET http://x\n# @setting insecure=\n",
			key:  "insecure",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("t.http", []byte(tt.src))
			if len(doc.Errors) != 0 {
				t.Fatalf("expected no errors, got %v", doc.Errors)
			}
			req := firstRequest(t, doc)
			if got, ok := req.Settings[tt.key]; !ok || got != tt.want {
				t.Fatalf("settings[%q] = %q (present %t), want %q", tt.key, got, ok, tt.want)
			}
		})
	}

	t.Run("file level", func(t *testing.T) {
		doc := Parse("t.http", []byte("# @setting insecure=false\n\n### r\nGET http://x\n"))
		if len(doc.Errors) != 0 {
			t.Fatalf("expected no errors, got %v", doc.Errors)
		}
		if got, ok := doc.Settings["insecure"]; !ok || got != "false" {
			t.Fatalf("file settings[insecure] = %q (present %t), want %q", got, ok, "false")
		}
	})

	t.Run("spaces around equals", func(t *testing.T) {
		for _, src := range []string{
			"# @setting timeout = 5s\n\n### r\nGET http://x\n",
			"### r\n# @setting timeout =5s\nGET http://x\n",
			"# @setting timeout <= 5s\n\n### r\nGET http://x\n",
			"### r\n# @setting timeout <=5s\nGET http://x\n",
		} {
			doc := Parse("t.http", []byte(src))
			want := `@setting option "timeout" has spaces around =. Write it as key=value`
			if len(doc.Errors) != 1 || doc.Errors[0].Message != want {
				t.Fatalf("errors = %v, want %q", doc.Errors, want)
			}
			if got := firstRequest(t, doc).Settings; len(doc.Settings) != 0 || len(got) != 0 {
				t.Fatalf("file settings = %v, request settings = %v, want none", doc.Settings, got)
			}
		}
	})
}

// @settings accepts arbitrary keys, so quoted options need an explicit warning.
func TestQuotedSettingWarns(t *testing.T) {
	doc := Parse("/ws/api.http", []byte("# @settings \"timeout=1s\" retries=2\nGET https://example.com\n"))
	want := `@settings option "timeout" is quoted. Write it as timeout="value"`
	if len(doc.Errors) != 0 || len(doc.Warnings) != 1 || doc.Warnings[0].Message != want {
		t.Fatalf("errors = %v, warnings = %v, want one warning %q", doc.Errors, doc.Warnings, want)
	}
	if want := map[string]string{"retries": "2"}; !maps.Equal(doc.Settings, want) {
		t.Fatalf("settings = %v, want %v", doc.Settings, want)
	}
}

// A value written as empty is not a flag. These are the spellings that still
// reach the appliers with nothing in them, which is what they report as missing.
func TestWrittenEmptySettingValueStaysEmpty(t *testing.T) {
	tests := []struct {
		name string
		src  string
		key  string
	}{
		{
			name: "settings trailing equals",
			src:  "### r\nGET http://x\n# @settings insecure=\n",
			key:  "insecure",
		},
		{
			name: "bare timeout directive",
			src:  "### r\nGET http://x\n# @timeout\n",
			key:  "timeout",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("t.http", []byte(tt.src))
			req := firstRequest(t, doc)
			if got, ok := req.Settings[tt.key]; !ok || got != "" {
				t.Fatalf("settings[%q] = %q (present %t), want an empty value", tt.key, got, ok)
			}
		})
	}
}

func TestOptionWrittenWithLessOrEqualIsAnError(t *testing.T) {
	src := "# @settings timeout<=1s timeout=2s\n" +
		"# @ssh global jump host=h port<=22\n" +
		"# @k8s global k pod=p port=80 persist<=false\n" +
		"# @settings retries <= 3\n\n" +
		"### r\n# @sse timeout<=1s\nGET https://example.com\n"
	doc := Parse("/ws/api.http", []byte(src))
	lines := strings.Split(src, "\n")
	want := []struct {
		line int
		key  string
		msg  string
	}{
		{1, "timeout", `@settings option "timeout" takes = instead of <=. Write it as timeout=value`},
		{2, "port", `@ssh option "port" takes = instead of <=. Write it as port=value`},
		{3, "persist", `@k8s option "persist" takes = instead of <=. Write it as persist=value`},
		{4, "retries", `@settings option "retries" has spaces around =. Write it as key=value`},
		{7, "timeout", `@sse option "timeout" takes = instead of <=. Write it as timeout=value`},
	}
	if len(doc.Errors) != len(want) || len(doc.Warnings) != 0 {
		t.Fatalf("errors = %v, warnings = %v, want %d errors", doc.Errors, doc.Warnings, len(want))
	}
	for i, w := range want {
		got := doc.Errors[i]
		col := strings.Index(lines[w.line-1], w.key) + 1
		if got.Message != w.msg || got.Span.Start.Line != w.line || got.Span.Start.Col != col {
			t.Fatalf("error %d = %q at %d:%d, want %q at %d:%d",
				i, got.Message, got.Span.Start.Line, got.Span.Start.Col, w.msg, w.line, col)
		}
	}
	if want := map[string]string{"timeout": "2s"}; !maps.Equal(doc.Settings, want) {
		t.Fatalf("settings = %v, want %v", doc.Settings, want)
	}
	if len(doc.SSH) != 1 || doc.SSH[0].Err == nil || doc.SSH[0].Err.Error() != want[1].msg {
		t.Fatalf("ssh = %+v, want the profile kept as invalid", doc.SSH)
	}
	if len(doc.K8s) != 1 || doc.K8s[0].Err == nil || doc.K8s[0].Err.Error() != want[2].msg {
		t.Fatalf("k8s = %+v, want the profile kept as invalid", doc.K8s)
	}
}
