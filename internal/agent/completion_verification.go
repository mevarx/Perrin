package agent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mevarx/Perrin/internal/ignore"
	"github.com/mevarx/Perrin/internal/provider"
)

type completionVerification struct {
	changed       bool
	repairOffered bool
}

func (a *AgentLoop) verifiesOnCompletion() bool {
	return a.VerifyOnCompletion && strings.TrimSpace(a.VerifyCommand) != ""
}

// verifyCompletion checks the workspace after a proposed final response. A
// failed command gets one repair cycle, with the existing turn limits intact.
func (a *AgentLoop) verifyCompletion(ctx context.Context, m *turnMetrics) (repair bool, err error) {
	if !a.verifiesOnCompletion() {
		return false, nil
	}
	if !m.completion.changed {
		if m.completion.repairOffered {
			return false, ErrTurnIncomplete
		}
		return false, nil
	}
	m.completion.changed = false
	evidence := a.runVerification(ctx, true)
	m.verification = evidence.Status
	m.finalVerification = &evidence
	if err := ctx.Err(); err != nil {
		return false, err
	}
	switch evidence.Status {
	case VerifyPassed, VerifyPassedAfterRetry:
		return false, nil
	case VerifyFailed:
		if !m.completion.repairOffered && evidence.ExitCode != nil && *evidence.ExitCode > 0 &&
			(m.budget.limit == 0 || m.budget.used < m.budget.limit) {
			m.completion.repairOffered = true
			a.Session.AddMessage(provider.Message{Role: "user", Content: "The completion check failed. Use the reported diagnostics to repair the change, then report the result. The check will run again after your repair."})
			return true, nil
		}
	}
	return false, ErrTurnIncomplete
}

func (a *AgentLoop) captureVerificationWorkspace(ctx context.Context) (*workerBaseline, error) {
	root := a.WorkspaceRoot
	if root == "" {
		var err error
		root, err = os.Getwd()
		if err != nil {
			return nil, err
		}
	}
	matcher := ignore.NewSensitiveMatcher(ignore.LoadMatcher(root), a.WorkerSettings.SensitivePatterns)
	var files map[string]*workspaceFile
	var err error
	if inside, gitErr := workspaceGit(ctx, root, nil, "rev-parse", "--is-inside-work-tree"); gitErr == nil && strings.TrimSpace(string(inside)) == "true" {
		files, err = workspaceFiles(ctx, root, root, matcher, nil)
	} else {
		listed := make(map[string]struct{})
		err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if path == root {
				return nil
			}
			if strings.EqualFold(entry.Name(), ".git") || matcher.IsIgnored(path, entry.IsDir()) || matcher.IsSensitive(path) != "" {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			listed[relative] = struct{}{}
			if len(listed) > maxWorkerPaths {
				return errors.New("workspace has too many files to capture")
			}
			return nil
		})
		if err == nil {
			files, err = captureListedWorkspaceFiles(ctx, root, root, matcher, listed)
		}
	}
	if err != nil {
		return nil, err
	}
	return &workerBaseline{files: files, source: root, matcher: matcher}, nil
}
