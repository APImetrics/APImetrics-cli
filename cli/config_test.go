package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const gateApp = "apimetrics-gate-test"

func initGateTestWithoutProjectOrTerminal(t *testing.T) {
	t.Setenv(envVarName(gateApp, "_CONFIG_DIR"), t.TempDir())
	t.Setenv(envVarName(gateApp, "_CACHE_DIR"), t.TempDir())
	t.Setenv(envVarName(gateApp, "_PROJECT_ID"), "")

	viper.Reset()
	viper.Set("nocolor", true)
	viper.Set("rsh-retry", 0)
	Init(gateApp, "1.0.0")
	Defaults()

	devNull, err := os.Open(os.DevNull)
	require.NoError(t, err)

	stdin, stdout, stderr := os.Stdin, Stdout, Stderr
	t.Cleanup(func() {
		os.Stdin, Stdout, Stderr = stdin, stdout, stderr
		devNull.Close()
	})
	os.Stdin = devNull
}

func runGate(args ...string) (string, error) {
	capture := &strings.Builder{}
	Stdout = capture
	Stderr = capture
	Root.SetOut(capture)
	Root.SetErr(capture)
	os.Args = append([]string{gateApp}, args...)
	err := Run()

	return capture.String(), err
}

func TestProjectGateExemptions(t *testing.T) {
	for _, tt := range []struct {
		name     string
		args     []string
		contains string
	}{
		{name: "completion-bash", args: []string{"completion", "bash"}, contains: "__start_"},
		{name: "completion-zsh", args: []string{"completion", "zsh"}, contains: "compdef"},
		{name: "completion-fish", args: []string{"completion", "fish"}, contains: "complete -c"},
		{name: "completion-powershell", args: []string{"completion", "powershell"}, contains: "Register-ArgumentCompleter"},
		{name: "help", args: []string{"help"}, contains: "Available Commands:"},
		{name: "help-subcommand", args: []string{"help", "project"}, contains: "Manage the active project"},
		{name: "project-show", args: []string{"project", "show"}, contains: "No active project set. Run `"},
		{name: "complete-helper", args: []string{"__complete", ""}, contains: "project"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			initGateTestWithoutProjectOrTerminal(t)

			out, err := runGate(tt.args...)
			require.NoError(t, err)
			assert.NotContains(t, out, "no active project set")
			assert.Contains(t, out, tt.contains)
		})
	}
}

func TestProjectGateStillAppliesToCommands(t *testing.T) {
	initGateTestWithoutProjectOrTerminal(t)
	Root.AddCommand(&cobra.Command{
		Use: "gate-test-call",
		Run: func(cmd *cobra.Command, args []string) {
			cmd.Println("command ran")
		},
	})

	out, err := runGate("gate-test-call")
	require.Error(t, err)
	assert.Contains(t, err.Error(),
		"no active project set: pass --project-id, set "+envVarName(gateApp, "_PROJECT_ID"))
	assert.NotContains(t, out, "command ran")
}
