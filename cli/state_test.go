package cli

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// stateTestDir points the CLI at temporary config and cache folders and returns
// the path of the state file inside them.
func stateTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TEST_CONFIG_DIR", dir)
	t.Setenv("TEST_CACHE_DIR", t.TempDir())
	t.Setenv("TEST_PROJECT_ID", "")

	override, stderr, stdout := projectIDOverride, Stderr, Stdout
	projectIDOverride = ""
	t.Cleanup(func() { projectIDOverride, Stderr, Stdout = override, stderr, stdout })

	return filepath.Join(dir, "state.json")
}

// initCapturingStderr runs Init, which is where the state is first read, and
// returns everything written to standard error from then on.
func initCapturingStderr() *strings.Builder {
	stderr := &strings.Builder{}
	Stderr = stderr
	reset(false)
	return stderr
}

func loadStateConcurrently() {
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			loadState()
		}()
	}
	wg.Wait()
}

func TestLoadStateNoWarning(t *testing.T) {
	for name, content := range map[string]string{
		"missing":      "",
		"valid":        `{"project_id": "abc"}`,
		"empty object": `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			filename := stateTestDir(t)
			if content != "" {
				require.NoError(t, os.WriteFile(filename, []byte(content), 0600))
			}

			stderr := initCapturingStderr()
			loadStateConcurrently()

			assert.Empty(t, stderr.String())
		})
	}
}

func TestLoadStateWarnsOncePerRun(t *testing.T) {
	write := func(content string) func(*testing.T, string) {
		return func(t *testing.T, filename string) {
			require.NoError(t, os.WriteFile(filename, []byte(content), 0600))
		}
	}

	for name, test := range map[string]struct {
		setup     func(*testing.T, string)
		want      string
		projectID string
	}{
		"zero bytes": {setup: write(""), want: "is damaged"},
		"truncated":  {setup: write(`{"project_id": "secret-value`), want: "is damaged"},
		"not JSON":   {setup: write("secret-value"), want: "is damaged"},
		// The fields that do parse are still used.
		"wrong type": {setup: write(`{"project_id": "abc", "org_name": 98765}`), want: "is damaged", projectID: "abc"},
		"directory": {
			setup: func(t *testing.T, filename string) { require.NoError(t, os.Mkdir(filename, 0700)) },
			want:  "Could not read",
		},
		"unreadable": {
			setup: func(t *testing.T, filename string) {
				write(`{"project_id": "secret-value"}`)(t, filename)
				require.NoError(t, os.Chmod(filename, 0))
				if _, err := os.ReadFile(filename); err == nil {
					t.Skip("file permissions do not stop this user from reading")
				}
			},
			want: "Could not read",
		},
	} {
		t.Run(name, func(t *testing.T) {
			filename := stateTestDir(t)
			test.setup(t, filename)

			stderr := initCapturingStderr()
			loadStateConcurrently()

			out := stderr.String()
			assert.Equal(t, 1, strings.Count(out, "WARN:"), out)
			assert.Contains(t, out, test.want)
			assert.Contains(t, out, filename)
			assert.Contains(t, out, "project select")
			assert.NotContains(t, out, "secret-value")
			assert.NotContains(t, out, "98765")
			assert.Equal(t, test.projectID, loadState().ProjectID)

			// A new run warns again.
			stderr = initCapturingStderr()
			assert.Equal(t, 1, strings.Count(stderr.String(), "WARN:"), stderr.String())
		})
	}
}

func TestProjectSelectRewritesDamagedState(t *testing.T) {
	defer gock.Off()
	gock.New("https://example.com").Get("/projects").Reply(200).JSON(map[string]any{
		"projects": []any{map[string]any{"project": map[string]any{"id": "abc", "name": "Example"}}},
	})

	filename := stateTestDir(t)
	require.NoError(t, os.WriteFile(filename, []byte("{"), 0600))

	// One writer for both streams, so that their order can be checked.
	output := initCapturingStderr()
	loaded := LoadedAPI
	t.Cleanup(func() { LoadedAPI = loaded })
	LoadedAPI = API{Operations: []Operation{{Name: "list-account-projects", URITemplate: "https://example.com/projects"}}}
	Stdout = output
	Root.SetOut(output)

	os.Args = []string{"test", "project", "select", "abc"}
	require.NoError(t, Run())

	out := output.String()
	assert.Equal(t, 1, strings.Count(out, "WARN:"), out)
	assert.Less(t, strings.Index(out, "WARN:"), strings.Index(out, "Active project set to"), out)
	assert.Equal(t, "abc", loadState().ProjectID)

	assert.Empty(t, initCapturingStderr().String())
}

func TestDamagedStateWarningStaysOffStdout(t *testing.T) {
	filename := stateTestDir(t)
	require.NoError(t, os.WriteFile(filename, []byte("{"), 0600))

	stderr := initCapturingStderr()
	stdout := &strings.Builder{}
	Stdout = stdout
	Root.SetOut(stdout)

	os.Args = []string{"test", "project", "show"}
	require.NoError(t, Run())

	assert.NotContains(t, stdout.String(), "WARN:")
	assert.True(t, strings.HasPrefix(stdout.String(), "No active project set."), stdout.String())
	assert.Equal(t, 1, strings.Count(stderr.String(), "WARN:"), stderr.String())
}
