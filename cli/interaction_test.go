package cli

import (
	"net/http"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestNoInteractiveRequested(t *testing.T) {
	t.Setenv("APIMETRICS_NO_INTERACTIVE", "")
	assert.True(t, noInteractiveRequested(true, "apimetrics"))
	assert.False(t, noInteractiveRequested(false, "apimetrics"))

	t.Setenv("APIMETRICS_NO_INTERACTIVE", "1")
	assert.True(t, noInteractiveRequested(false, "apimetrics"))

	// The variable is per build, so it doesn't affect other app names.
	assert.False(t, noInteractiveRequested(false, "apimetrics-qc"))
	t.Setenv("APIMETRICS_QC_NO_INTERACTIVE", "1")
	assert.True(t, noInteractiveRequested(false, "apimetrics-qc"))
}

// initInteractionTest sets up a CLI with no active project and one generated
// command, stdin either a terminal or not, and an asker that fails the test if
// it is asked anything it has no response for.
func initInteractionTest(t *testing.T, terminal bool, responses ...string) *mockAsker {
	t.Helper()
	t.Setenv(envVarName(gateApp, "_NO_INTERACTIVE"), "")
	initGateTestWithoutProjectOrTerminal(t)
	Root.AddCommand(&cobra.Command{
		Use: "gate-test-call",
		Run: func(cmd *cobra.Command, args []string) {
			cmd.Println("command ran")
		},
	})

	asker := &mockAsker{t: t, responses: responses}
	savedTerminal, savedAsker, savedAPI := stdinIsTerminal, projectAsker, LoadedAPI
	stdinIsTerminal = func() bool { return terminal }
	projectAsker = asker
	LoadedAPI = API{Operations: []Operation{
		{Name: "list-account-projects", URITemplate: "http://api.example.com/account/projects"},
	}}
	t.Cleanup(func() {
		stdinIsTerminal, projectAsker, LoadedAPI = savedTerminal, savedAsker, savedAPI
		noInteractive = false
		gock.Off()
	})
	return asker
}

// mockProjects answers one project listing with a single personal project.
func mockProjects() {
	gock.New("http://api.example.com").Get("/account/projects").Reply(http.StatusOK).JSON(map[string]any{
		"projects": []any{
			map[string]any{"project": map[string]any{"id": "project-42", "name": "Shop"}},
		},
		"organizations": map[string]any{},
	})
}

func TestProjectNeededWithoutPrompt(t *testing.T) {
	projectEnv := envVarName(gateApp, "_PROJECT_ID")

	for _, mode := range []struct {
		name     string
		terminal bool
		flag     bool
		env      string
	}{
		{name: "flag", terminal: true, flag: true},
		{name: "env", terminal: true, env: "1"},
		{name: "no-terminal", terminal: false},
	} {
		for _, tt := range []struct {
			name     string
			args     []string
			contains string
		}{
			{name: "gated-command", args: []string{"gate-test-call"}, contains: "no active project set"},
			{name: "project-select", args: []string{"project", "select"}, contains: "pass the project id as the argument"},
		} {
			t.Run(mode.name+"/"+tt.name, func(t *testing.T) {
				asker := initInteractionTest(t, mode.terminal)
				t.Setenv(envVarName(gateApp, "_NO_INTERACTIVE"), mode.env)
				args := tt.args
				if mode.flag {
					args = append(args, "--no-interactive")
				}

				// Any error from Run makes main exit with status 1.
				out, err := runGate(args...)
				require.Error(t, err)
				assert.Zero(t, asker.pos, "nothing may be asked")

				// The error is the only output: no usage text, no second line.
				assert.True(t, strings.HasPrefix(out, "interaction_required: "), out)
				assert.Equal(t, 1, strings.Count(out, "\n"), out)
				assert.True(t, strings.HasSuffix(out, "\n"), out)
				assert.Contains(t, out, tt.contains)
				assert.Contains(t, out, "--project-id")
				assert.Contains(t, out, projectEnv)
			})
		}
	}
}

func TestProjectPromptsInTerminalWithoutFlag(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{
			name: "gated-command",
			args: []string{"gate-test-call"},
			want: "No active project set. Please select a project to continue.\n" +
				"Active project set to Personal Projects / Shop\n\ncommand ran\n",
		},
		{
			name: "project-select",
			args: []string{"project", "select"},
			want: "Active project set to Personal Projects / Shop\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			asker := initInteractionTest(t, true, "Shop")
			mockProjects()

			out, err := runGate(tt.args...)
			require.NoError(t, err)
			assert.Equal(t, 1, asker.pos, "the project prompt must be shown")
			assert.Equal(t, tt.want, out)
			assert.Equal(t, "project-42", loadState().ProjectID)
		})
	}
}

func TestUnprefixedNoInteractiveVariableIsIgnored(t *testing.T) {
	// Set before the CLI is initialized, which is when flag defaults are read.
	t.Setenv("NO_INTERACTIVE", "1")
	asker := initInteractionTest(t, true, "Shop")
	mockProjects()

	out, err := runGate("gate-test-call")
	require.NoError(t, err)
	assert.False(t, NoInteractive())
	assert.Equal(t, 1, asker.pos, "the project prompt must be shown")
	assert.Contains(t, out, "command ran")
}

func TestProjectSelectWithIDNeedsNoPrompt(t *testing.T) {
	initInteractionTest(t, true)
	mockProjects()

	out, err := runGate("project", "select", "project-42", "--no-interactive")
	require.NoError(t, err)
	assert.Equal(t, "Active project set to Personal Projects / Shop\n", out)
}

func TestOtherErrorsKeepTheirOutput(t *testing.T) {
	initInteractionTest(t, true)

	out, err := runGate("project", "show", "extra", "--no-interactive")
	require.Error(t, err)
	assert.NotContains(t, out, "interaction_required")
	assert.Contains(t, out, "ERROR: Error:")
	assert.Contains(t, out, "Usage:")
}

func TestProjectGateExemptionsMatchExactCommands(t *testing.T) {
	ran := func(cmd *cobra.Command, args []string) { cmd.Println("command ran") }

	for _, tt := range []struct {
		name   string
		path   []string
		alias  string
		exempt bool
	}{
		{name: "list-account-projects", path: []string{"list-account-projects"}, exempt: true},
		{name: "onboard", path: []string{"onboard"}, exempt: true},
		{name: "skills-install", path: []string{"skills", "install"}, exempt: true},
		{name: "top-level-install", path: []string{"install"}},
		{name: "other-skills-command", path: []string{"skills", "other"}},
		{name: "nested-skills-install", path: []string{"group", "skills", "install"}},
		{name: "nested-onboard", path: []string{"group", "onboard"}},
		{name: "nested-list-account-projects", path: []string{"group", "list-account-projects"}},
		{name: "similar-name", path: []string{"list-account-projects-extra"}},
		{name: "alias", path: []string{"another-command"}, alias: "onboard"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			initInteractionTest(t, false)

			parent := Root
			for i, name := range tt.path {
				cmd := &cobra.Command{Use: name}
				if i == len(tt.path)-1 {
					cmd.Run = ran
					if tt.alias != "" {
						cmd.Aliases = []string{tt.alias}
					}
				}
				parent.AddCommand(cmd)
				parent = cmd
			}

			args := tt.path
			if tt.alias != "" {
				args = []string{tt.alias}
			}
			out, err := runGate(args...)
			if tt.exempt {
				require.NoError(t, err)
				assert.Contains(t, out, "command ran")
				return
			}
			assert.ErrorContains(t, err, "interaction_required: no active project set")
			assert.NotContains(t, out, "command ran")
		})
	}
}
