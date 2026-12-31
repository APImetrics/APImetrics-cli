package oauth

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"apicontext.com/apimetrics/cli"
	"apicontext.com/apimetrics/openapi"
	"apicontext.com/apimetrics/skills"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const interactionApp = "apimetrics-interaction-test"

const interactionSpec = `{
  "openapi": "3.0.0",
  "info": {"title": "Test API", "version": "1.0.0"},
  "paths": {
    "/account/projects": {"get": {
      "operationId": "list_account_projects",
      "responses": {"200": {"description": "ok"}}
    }},
    "/calls": {"get": {
      "operationId": "list_calls",
      "responses": {"200": {"description": "ok"}}
    }}
  }
}`

// interactionRun is a whole CLI pointed at a stand-in API server, with stdin
// reported as a terminal and the browser stubbed out.
type interactionRun struct {
	opened   int
	requests []string
}

func newInteractionRun(t *testing.T, tokenExpiry time.Time) *interactionRun {
	t.Helper()
	run := &interactionRun{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/openapi.json":
			w.Write([]byte(interactionSpec))
		case "/account/projects", "/calls":
			run.requests = append(run.requests, r.URL.Path)
			assert.Equal(t, "Bearer cached-access", r.Header.Get("Authorization"))
			assert.Empty(t, r.Header.Get("Apimetrics-Project-Id"))
			w.Write([]byte(`{"projects": [{"project": {"id": "project-42", "name": "Shop"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	prefix := "APIMETRICS_INTERACTION_TEST"
	t.Setenv(prefix+"_CONFIG_DIR", t.TempDir())
	t.Setenv(prefix+"_CACHE_DIR", t.TempDir())
	t.Setenv(prefix+"_PROJECT_ID", "")
	t.Setenv(prefix+"_NO_INTERACTIVE", "")

	origArgs, origStdout, origStderr := os.Args, cli.Stdout, cli.Stderr
	origTerminal, origOpen := stdinIsTerminal, openBrowser
	stdinIsTerminal = func() bool { return true }
	openBrowser = func(string) error {
		run.opened++
		return nil
	}
	t.Cleanup(func() {
		// Leave no trace of this run's settings for the other tests.
		viper.Reset()
		cli.SetBuildConfig("", "", "", "", "")
		cli.Init(interactionApp, "1.0.0")
		os.Args = []string{interactionApp, "project", "show"}
		cli.Stdout, cli.Stderr = io.Discard, io.Discard
		cli.Run()

		os.Args, cli.Stdout, cli.Stderr = origArgs, origStdout, origStderr
		stdinIsTerminal, openBrowser = origTerminal, origOpen
	})

	viper.Reset()
	viper.Set("nocolor", true)
	cli.SetBuildConfig(server.URL, server.URL+"/authorize", server.URL+"/oauth/token", "test", "client-1")
	cli.Init(interactionApp, "1.0.0")
	cli.Defaults()
	skills.Init(cli.Root)
	cli.AddLoader(openapi.New())
	cli.AddAuth("oauth-authorization-code", &AuthorizationCodeHandler{})

	cli.Cache.Set("apimetrics:default.token", "cached-access")
	cli.Cache.Set("apimetrics:default.type", "Bearer")
	cli.Cache.Set("apimetrics:default.expires", tokenExpiry)

	return run
}

func (r *interactionRun) exec(args ...string) (stdout, stderr string, err error) {
	out, errOut := &strings.Builder{}, &strings.Builder{}
	cli.Stdout, cli.Stderr = out, errOut
	cli.Root.SetOut(out)
	cli.Root.SetErr(errOut)
	os.Args = append([]string{interactionApp}, args...)
	err = cli.Run()
	return out.String(), errOut.String(), err
}

func TestLapsedLoginWithNoInteractive(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		env  string
	}{
		{name: "flag", args: []string{"--no-interactive"}},
		{name: "env", env: "1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := newInteractionRun(t, time.Now().Add(-time.Hour))
			t.Setenv("APIMETRICS_INTERACTION_TEST_NO_INTERACTIVE", tt.env)

			// A regression would wait on the login's redirect server, so fail
			// in seconds instead of hitting the test timeout.
			var stderr string
			var err error
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, stderr, err = run.exec(append([]string{"list-account-projects"}, tt.args...)...)
			}()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the command waited for a login")
			}

			assert.ErrorIs(t, err, ErrLoginRequired)
			assert.Contains(t, stderr, ErrLoginRequired.Error())
			assert.NotContains(t, stderr, "interaction_required")
			assert.Zero(t, run.opened)
			assert.Empty(t, run.requests)
		})
	}
}

func TestListAccountProjectsWithoutActiveProject(t *testing.T) {
	run := newInteractionRun(t, time.Now().Add(time.Hour))

	stdout, _, err := run.exec("list-account-projects", "-o", "json")
	require.NoError(t, err)
	assert.Contains(t, stdout, "project-42")
	assert.Equal(t, []string{"/account/projects"}, run.requests)
	assert.Zero(t, cli.GetExitCode())
}

func TestOtherGeneratedCommandStillNeedsProject(t *testing.T) {
	run := newInteractionRun(t, time.Now().Add(time.Hour))

	_, stderr, err := run.exec("list-calls", "--no-interactive")
	require.Error(t, err)
	assert.True(t, strings.HasPrefix(stderr, "interaction_required: "), stderr)
	assert.Equal(t, 1, strings.Count(stderr, "\n"), stderr)
	assert.Empty(t, run.requests)
}

func TestSkillsCommandsWithoutActiveProject(t *testing.T) {
	run := newInteractionRun(t, time.Now().Add(time.Hour))
	dir := t.TempDir()
	_, _, err := run.exec("skills", "install", "--dir", dir)
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(dir, "setup-api-monitor.md"))

	run = newInteractionRun(t, time.Now().Add(time.Hour))
	stdout, _, err := run.exec("onboard")
	require.NoError(t, err)
	assert.Contains(t, stdout, "apimetrics-project-bootstrap")
}

func TestBrowserLoginPromptsInTerminalWithoutFlag(t *testing.T) {
	require.False(t, cli.NoInteractive())
	server, posted := tokenServer(t, "login-access")

	stdinRead, stdinWrite, err := os.Pipe()
	require.NoError(t, err)
	stderrFile, err := os.CreateTemp(t.TempDir(), "stderr")
	require.NoError(t, err)

	origStdin, origStderr := os.Stdin, os.Stderr
	origTerminal, origOpen := stdinIsTerminal, openBrowser
	os.Stdin, os.Stderr = stdinRead, stderrFile
	stdinIsTerminal = func() bool { return true }
	opened := ""
	openBrowser = func(url string) error {
		opened = url
		// The browser is open, so now type the code at the second prompt.
		_, err := stdinWrite.WriteString("typed-code\n")
		return err
	}
	t.Cleanup(func() {
		os.Stdin, os.Stderr = origStdin, origStderr
		stdinIsTerminal, openBrowser = origTerminal, origOpen
		stdinRead.Close()
		stdinWrite.Close()
		stderrFile.Close()
	})

	// Accept the default answer to "Open your browser now?".
	_, err = stdinWrite.WriteString("\n")
	require.NoError(t, err)

	// Any free port will do for the redirect server.
	listener, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	redirect := "http://" + listener.Addr().String()
	require.NoError(t, listener.Close())

	source := &AuthorizationCodeTokenSource{
		ClientID:     "client-1",
		AuthorizeURL: "https://example.com/oauth/authorize",
		TokenURL:     server.URL,
		RedirectURL:  redirect,
	}
	token, err := source.Token()
	require.NoError(t, err)
	assert.Equal(t, "login-access", token.AccessToken)
	assert.Equal(t, "typed-code", posted.Get("code"))
	assert.Contains(t, opened, "https://example.com/oauth/authorize?")

	shown, err := os.ReadFile(stderrFile.Name())
	require.NoError(t, err)
	assert.Contains(t, string(shown), "Open your browser now? [Y/n]: ")
	assert.Contains(t, string(shown), "Alternatively, enter the code manually: ")
}
