package grpc

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/http/target"
	"github.com/unkn0wn-root/resterm/internal/parser/bodyref"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/str"
)

const Method = "GRPC"

type Builder struct {
	request         *restfile.GRPCRequest
	messageLines    []string
	messageFromFile string
}

func New() *Builder {
	return &Builder{}
}

var (
	errNoTarget = errors.New("the request line has no target. Add one such as localhost:50051")
	errSpace    = errors.New("the target has text after it. Remove it")
)

// ParseMethodLine preserves the gRPC target even on error.
func ParseMethodLine(line string) (addr string, ok bool, err error) {
	word, addr := str.CutField(line)
	switch {
	case !strings.EqualFold(word, Method), word != Method && addr == "":
		return "", false, nil
	case word != Method && !namesTarget(addr):
		err = fmt.Errorf("%q can be a method or a word in a note. Write %s to send a request", word, Method)
	case addr == "":
		err = errNoTarget
	case strings.ContainsFunc(target.Mask(addr), unicode.IsSpace):
		err = errSpace
	}
	return addr, err == nil, err
}

// These gRPC targets can omit // after the scheme, as in unix:/tmp/a.sock.
var schemes = []string{"dns", "ipv4", "ipv6", "passthrough", "unix", "unix-abstract", "vsock", "xds"}

func namesTarget(addr string) bool {
	scheme, _, ok := strings.Cut(addr, ":")
	return ok && slices.Contains(schemes, scheme) || target.NamesHost(addr) || target.Mask(addr) != addr
}

func (b *Builder) EnsureRequest() *restfile.GRPCRequest {
	if b.request == nil {
		b.request = &restfile.GRPCRequest{
			Metadata:      []restfile.MetadataPair{},
			UseReflection: true,
		}
	} else if b.request.Metadata == nil {
		b.request.Metadata = []restfile.MetadataPair{}
	}
	return b.request
}

func (b *Builder) SetTarget(target string) {
	req := b.EnsureRequest()
	req.Target = strings.TrimSpace(target)
}

// HandleDirective applies a gRPC directive. A directive whose required value is
// missing is still claimed, so the router reports the value as missing. gRPC has
// no reset directive, so reset is always false.
func (b *Builder) HandleDirective(name directive.Name, rest string) (handled, reset bool, err error) {
	switch name {
	case directive.GRPC:
		if rest == "" {
			b.EnsureRequest()
			return true, false, nil
		}
		pkg, service, method := parseMethod(rest)
		if service == "" || method == "" {
			return true, false, fmt.Errorf("invalid @grpc method %q, use package.Service/Method", rest)
		}
		req := b.EnsureRequest()
		req.Package, req.Service, req.Method = pkg, service, method
		req.FullMethod = fullMethod(pkg, service, method)
		return true, false, nil
	case directive.GRPCDescriptor:
		if rest == "" {
			return true, false, nil
		}
		req := b.EnsureRequest()
		if len(req.ProtoFiles) > 0 {
			return true, false, fmt.Errorf(
				"%s cannot be combined with %s on the same request",
				name.Tag(),
				directive.GRPCProto.Tag(),
			)
		}
		req.DescriptorSet = rest
		return true, false, nil
	case directive.GRPCProto:
		if rest == "" {
			return true, false, nil
		}
		req := b.EnsureRequest()
		if req.DescriptorSet != "" {
			return true, false, fmt.Errorf(
				"%s cannot be combined with %s on the same request",
				name.Tag(),
				directive.GRPCDescriptor.Tag(),
			)
		}
		req.ProtoFiles = append(req.ProtoFiles, rest)
		return true, false, nil
	case directive.GRPCImportPath:
		if rest == "" {
			return true, false, nil
		}
		req := b.EnsureRequest()
		req.ImportPaths = append(req.ImportPaths, rest)
		return true, false, nil
	case directive.GRPCReflection:
		on, err := parseSwitch(name, rest)
		if err != nil {
			return true, false, err
		}
		b.EnsureRequest().UseReflection = on
		return true, false, nil
	case directive.GRPCPlaintext:
		on, err := parseSwitch(name, rest)
		if err != nil {
			return true, false, err
		}
		b.EnsureRequest().Plaintext = restfile.OptOf(on)
		return true, false, nil
	case directive.GRPCAuthority:
		if rest == "" {
			return true, false, nil
		}
		b.EnsureRequest().Authority = rest
		return true, false, nil
	case directive.GRPCMetadata:
		if rest == "" {
			return true, false, nil
		}
		pair, err := parseMetadata(name, rest)
		if err != nil {
			return true, false, err
		}
		req := b.EnsureRequest()
		req.Metadata = append(req.Metadata, pair)
		return true, false, nil
	}
	return false, false, nil
}

func parseSwitch(name directive.Name, rest string) (bool, error) {
	on, ok := directive.ParseSwitch(rest)
	if !ok {
		return false, fmt.Errorf("invalid %s %q: expected true or false", name.Tag(), rest)
	}
	return on, nil
}

func parseMetadata(name directive.Name, rest string) (restfile.MetadataPair, error) {
	before, after, ok := strings.Cut(rest, ":")
	key := strings.TrimSpace(before)
	if !ok || key == "" {
		return restfile.MetadataPair{}, fmt.Errorf("invalid %s, use key: value", name.Tag())
	}
	return restfile.MetadataPair{Key: key, Value: strings.TrimSpace(after)}, nil
}

func fullMethod(pkg, service, method string) string {
	if pkg != "" {
		service = pkg + "." + service
	}
	return "/" + service + "/" + method
}

func (b *Builder) HandleBodyLine(line string, forceInline bool) bool {
	if b.request == nil {
		return false
	}

	if strings.TrimSpace(line) == "" {
		return false
	}

	if file, ok := bodyref.Parse(line, forceInline); ok {
		b.messageFromFile = file
		b.messageLines = nil
		return true
	}

	b.messageLines = append(b.messageLines, line)
	return true
}

func (b *Builder) Finalize(
	existingMime string,
) (*restfile.GRPCRequest, restfile.BodySource, string, bool) {
	if b.request == nil {
		return nil, restfile.BodySource{}, existingMime, false
	}

	grpcCopy := *b.request
	if len(grpcCopy.Metadata) > 0 {
		meta := make([]restfile.MetadataPair, len(grpcCopy.Metadata))
		copy(meta, grpcCopy.Metadata)
		grpcCopy.Metadata = meta
	}
	if b.messageFromFile != "" {
		grpcCopy.MessageFile = b.messageFromFile
		grpcCopy.Message = ""
	} else if len(b.messageLines) > 0 {
		grpcCopy.Message = strings.Join(b.messageLines, "\n")
	}

	body := restfile.BodySource{}
	if grpcCopy.MessageFile != "" {
		body.FilePath = grpcCopy.MessageFile
	} else if strings.TrimSpace(grpcCopy.Message) != "" {
		body.Text = grpcCopy.Message
	}
	return &grpcCopy, body, existingMime, true
}

func parseMethod(spec string) (pkg string, service string, method string) {
	working := strings.TrimSpace(spec)
	if working == "" {
		return "", "", ""
	}
	working = strings.TrimPrefix(working, "/")

	parts := strings.Split(working, "/")
	if len(parts) < 2 {
		return "", "", ""
	}

	serviceFQN := strings.TrimSpace(parts[0])
	method = strings.TrimSpace(parts[1])
	if serviceFQN == "" || method == "" {
		return "", "", ""
	}

	lastDot := strings.LastIndex(serviceFQN, ".")
	if lastDot >= 0 {
		pkg = serviceFQN[:lastDot]
		service = serviceFQN[lastDot+1:]
	} else {
		service = serviceFQN
	}
	return pkg, service, method
}
