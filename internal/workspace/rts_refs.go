package workspace

import (
	"github.com/unkn0wn-root/resterm/internal/rts"
)

func jsonFileExprs(src string) []string {
	return staticJSONFilePaths(rts.FileRefsInExpr(src, rts.Pos{}))
}

func jsonFileModuleRefs(path string, src string) []string {
	return staticJSONFilePaths(rts.FileRefsInModule(rts.NewFile(path, []byte(src))))
}

func staticJSONFilePaths(refs []rts.FileRef) []string {
	if len(refs) == 0 {
		return nil
	}
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		if r.Static {
			out = append(out, r.Path)
		}
	}
	return out
}
