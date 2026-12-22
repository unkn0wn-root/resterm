package diag

import (
	"fmt"
	"testing"
)

type valueError struct{ v any }

func (valueError) Error() string { return "bad value" }

func TestChainOfErrorStopsCyclesWithoutDroppingSiblings(t *testing.T) {
	t.Run("pointer cycle stops at active ancestor", func(t *testing.T) {
		outer := &diagnosticError{class: ClassInternal, message: "outer"}
		inner := &diagnosticError{class: ClassInternal, message: "inner", err: outer}
		outer.err = inner

		got := chainOfError(outer)
		if len(got) != 1 || got[0].Message != "outer" ||
			len(got[0].Children) != 1 || got[0].Children[0].Message != "inner" ||
			len(got[0].Children[0].Children) != 0 {
			t.Fatalf("chainOfError(cycle) = %+v, want outer -> inner with no truncation", got)
		}
	})

	t.Run("shared diagnostic leaf appears in both branches", func(t *testing.T) {
		leaf := &diagnosticError{class: ClassFilesystem, message: "disk full"}
		joined := Join(
			ClassFilesystem,
			"save run data",
			&diagnosticError{class: ClassFilesystem, message: "save a", err: leaf},
			&diagnosticError{class: ClassFilesystem, message: "save b", err: leaf},
		)

		got := chainOfError(joined)
		if len(got) != 1 || len(got[0].Children) != 2 {
			t.Fatalf("chainOfError(joined) = %+v, want root with 2 branches", got)
		}
		for i, branch := range got[0].Children {
			if len(branch.Children) != 1 || branch.Children[0].Message != "disk full" {
				t.Fatalf("branch %d = %+v, want disk full cause", i, branch)
			}
		}
	})

	t.Run("error value that cannot be a map key", func(t *testing.T) {
		got := chainOfError(fmt.Errorf("read: %w", valueError{[]int{1}}))
		if len(got) != 1 || got[0].Message != "read" ||
			len(got[0].Children) != 1 || got[0].Children[0].Message != "bad value" {
			t.Fatalf("chainOfError() = %+v, want read -> bad value", got)
		}
	})
}
