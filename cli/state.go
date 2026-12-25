package cli

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/spf13/viper"
)

// State holds user-mutable CLI state persisted between runs.
type State struct {
	ProjectID   string `json:"project_id,omitempty"`
	ProjectName string `json:"project_name,omitempty"`
	OrgName     string `json:"org_name,omitempty"`
}

// stateWarned records that this run has already warned about the state file.
// Init clears it.
var stateWarned atomic.Bool

// loadState returns the saved state. A missing file is normal and silent. A
// file that can't be read or parsed is warned about once per run.
func loadState() State {
	filename := filepath.Join(viper.GetString("config-directory"), "state.json")
	b, err := os.ReadFile(filename)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && stateWarned.CompareAndSwap(false, true) {
			// The reason without the operation and path, which the message has.
			reason := err
			var pathErr *fs.PathError
			if errors.As(err, &pathErr) {
				reason = pathErr.Err
			}
			LogWarning("Could not read the state file %s: %v. Fix access to it, then select the project again with `%s project select`.",
				filename, reason, viper.GetString("app-name"))
		}
		return State{}
	}
	var s State
	// Whatever did parse is still used. The parse error is left out of the
	// warning because it can quote the file's content.
	if err := json.Unmarshal(b, &s); err != nil && stateWarned.CompareAndSwap(false, true) {
		LogWarning("The state file %s is damaged. Select the project again with `%s project select`.",
			filename, viper.GetString("app-name"))
	}
	return s
}

// SaveState writes the user state to disk.
func SaveState(s State) error {
	filename := filepath.Join(viper.GetString("config-directory"), "state.json")
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filename, b, 0600)
}

// projectIDOverride is the project selected for this run with the
// `--project-id` flag or the `<APP_NAME>_PROJECT_ID` environment variable. It
// takes precedence over the saved state and is not persisted.
var projectIDOverride string

// initProjectID resolves the project override. Called from Run once the global
// flags are parsed, before applyCredentialOverrides sets the project header.
func initProjectID(appName string) {
	projectIDOverride, _ = GlobalFlags.GetString("project-id")
	if projectIDOverride == "" {
		projectIDOverride = os.Getenv(envVarName(appName, "_PROJECT_ID"))
	}
}

// activeProjectID returns the project to send with requests: the override for
// this run if there is one, otherwise the project saved by `project select`.
func activeProjectID() string {
	if projectIDOverride != "" {
		return projectIDOverride
	}
	return loadState().ProjectID
}
