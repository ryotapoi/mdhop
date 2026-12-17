package conventions

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

const commentBudgetBaseEnv = "MDHOP_COMMENT_BUDGET_BASE"

func comparisonBaseline(root, ref string) (string, []string, error) {
	if ref == "" {
		ref = "@{upstream}"
	}
	revision, err := conventionGit(root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", nil, fmt.Errorf("cannot resolve verification baseline %s: set %s to the base commit: %w", ref, commentBudgetBaseEnv, err)
	}
	base := strings.TrimSpace(string(revision))
	paths, err := conventionGit(root, "ls-tree", "-r", "--name-only", "-z", base)
	if err != nil {
		return "", nil, fmt.Errorf("cannot read verification baseline %s: set %s to an available base commit: %w", base, commentBudgetBaseEnv, err)
	}
	return base, strings.Split(string(paths), "\x00"), nil
}

func conventionGit(root string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return data, nil
}
