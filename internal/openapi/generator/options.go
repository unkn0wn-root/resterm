package generator

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/unkn0wn-root/resterm/internal/restfile"
)

const DefaultBaseURLVariable = "baseUrl"

type Mode string

const (
	ModeRequests Mode = "requests"
	ModeMocks    Mode = "mocks"
	ModeBoth     Mode = "both"
)

func (m Mode) WritesRequests() bool {
	return m == "" || m == ModeRequests || m == ModeBoth
}

func ParseMode(raw string) (Mode, error) {
	switch Mode(strings.ToLower(strings.TrimSpace(raw))) {
	case "", ModeRequests:
		return ModeRequests, nil
	case ModeMocks:
		return ModeMocks, nil
	case ModeBoth:
		return ModeBoth, nil
	default:
		return "", fmt.Errorf(
			"unsupported OpenAPI generation mode %q (want requests, mocks, or both)",
			raw,
		)
	}
}

type ParamScope string

const (
	ParamScopeAll      ParamScope = "all"
	ParamScopeRequired ParamScope = "required"
)

type Options struct {
	BaseURLVariable      string
	PreferredServerIndex int
	Mode                 Mode
	ParamScope           ParamScope
}

type Result struct {
	Document *restfile.Document
	Warnings []string
}

func ValidateBaseURLVariable(name string) error {
	for i, r := range name {
		valid := unicode.IsLetter(r) || r == '_'
		if i > 0 {
			valid = valid || unicode.IsDigit(r) || r == '.' || r == '-'
		}
		if !valid {
			return fmt.Errorf("invalid base URL variable name %q", name)
		}
	}
	return nil
}
