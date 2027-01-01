package cli

import (
	"fmt"
	"os"

	"github.com/mattn/go-isatty"
	"github.com/spf13/viper"
)

// noInteractive records that this run must never prompt, from
// --no-interactive or the app's _NO_INTERACTIVE environment variable.
var noInteractive bool

// NoInteractive reports whether this run was told never to prompt. The browser
// login flow treats it the same as having no terminal.
func NoInteractive() bool { return noInteractive }

// noInteractiveRequested combines the --no-interactive flag with the
// <APP>_NO_INTERACTIVE environment variable, the same way --no-browser combines
// its flag and its <APP>_NO_BROWSER variable.
func noInteractiveRequested(flagValue bool, appName string) bool {
	return flagValue || os.Getenv(envVarName(appName, "_NO_INTERACTIVE")) != ""
}

// initNoInteractive resolves the setting once from Run, after the eager global
// flags have been parsed.
func initNoInteractive(appName string) {
	flagValue, _ := GlobalFlags.GetBool("no-interactive")
	noInteractive = noInteractiveRequested(GlobalFlags.Changed("no-interactive") && flagValue, appName)
}

// stdinIsTerminal reports whether stdin is a live terminal. Tests replace it to
// exercise both modes deterministically.
var stdinIsTerminal = func() bool {
	return isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd())
}

// canPrompt reports whether there is someone to answer a prompt in this run.
func canPrompt() bool { return !noInteractive && stdinIsTerminal() }

// interactionRequiredError is returned by a command that would have to prompt
// in a run that can't. Run prints it as a single line on stderr, so scripts and
// agents can match on its prefix.
type interactionRequiredError struct {
	reason string
}

func (e *interactionRequiredError) Error() string {
	return "interaction_required: " + e.reason
}

// interactionRequired builds an interactionRequiredError. It also stops cobra
// printing its own error line and the usage text, so that the error is the only
// thing Run reports.
func interactionRequired(format string, values ...any) error {
	Root.SilenceErrors = true
	Root.SilenceUsage = true
	return &interactionRequiredError{reason: fmt.Sprintf(format, values...)}
}

// projectIDEnvVar is the variable this build reads the project override from,
// e.g. APIMETRICS_PROJECT_ID.
func projectIDEnvVar() string {
	return envVarName(viper.GetString("app-name"), "_PROJECT_ID")
}
