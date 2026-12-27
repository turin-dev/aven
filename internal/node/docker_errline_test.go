package node

import (
	"context"
	"strings"
	"testing"
)

// railpack prints "✖ Railpack could not determine how to build the app." and then a long list of
// languages; the error used to keep only the last five lines, which never named the problem.
func TestRunKeepsTheErrorLine(t *testing.T) {
	script := `echo "⚠ Script start.sh not found"; echo "  ✖ Railpack could not determine how to build the app."; for i in 1 2 3 4 5 6 7 8; do echo "  - Lang$i"; done; exit 1`
	_, err := run(context.Background(), nil, func(string) {}, "sh", "-c", script)
	if err == nil || !strings.Contains(err.Error(), "could not determine how to build the app") {
		t.Fatalf("error: %v", err)
	}
}
