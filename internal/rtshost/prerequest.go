package rtshost

import (
	"context"
	"fmt"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type PreRequest struct {
	Doc     *restfile.Document
	Scripts []restfile.ScriptBlock
	BaseDir string
	Runtime Runtime
}

// RunPreRequest executes the RTS pre-request blocks of in.Scripts in document order.
func RunPreRequest(ctx context.Context, eng *Engine, in PreRequest) error {
	nth := 0
	for _, block := range in.Scripts {
		if !block.Is(restfile.ScriptKindPreRequest, restfile.ScriptLangRTS) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		nth++
		src, err := loadSource(in.Doc, block, in.BaseDir)
		if err != nil {
			return fmt.Errorf("rts pre-request script %d: %w", nth, err)
		}
		if strings.TrimSpace(src.Text) == "" {
			continue
		}
		if _, err := eng.ExecModule(ctx, in.Runtime, src.Text, src.Pos); err != nil {
			return src.annotate(err)
		}
	}
	return nil
}
