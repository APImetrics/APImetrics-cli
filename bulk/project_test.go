package bulk

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"apicontext.com/apimetrics/cli"
	"github.com/spf13/afero"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// runFresh rebuilds the CLI first, so that no flag value carries over from an
// earlier command.
func runFresh(cmd ...string) (string, error) {
	cli.Init("test", "1.0.0")
	cli.Defaults()
	Init(cli.Root)
	return run(cmd...)
}

func selectProject(t *testing.T, id string) {
	require.NoError(t, cli.SaveState(cli.State{ProjectID: id}))
}

func recordedProject(t *testing.T) string {
	var m Meta
	require.NoError(t, loadMeta(&m))
	return m.ProjectID
}

// checkoutInProjectA leaves a checkout made in project-a with one local edit
// and one local delete, and then selects project-b.
func checkoutInProjectA(t *testing.T) {
	t.Setenv("TEST_PROJECT_ID", "")
	viper.Set("rsh-header", []string{})
	t.Cleanup(func() {
		viper.Set("rsh-header", []string{})
		gock.Off()
	})
	afs = afero.NewMemMapFs()
	cli.Init("test", "1.0.0")
	selectProject(t, "project-a")

	expectRemote([]remoteFile{
		{User: "a", ID: "a1", Version: "a11", fetch: true},
		{User: "a", ID: "a2", Version: "a21", fetch: true},
		{User: "b", ID: "b1", Version: "b11", fetch: true},
	})
	_, err := runFresh("bulk", "init", "example.com/all-items", "--url-template=/users/{user}/items/{id}")
	require.NoError(t, err)
	mustHaveCalledAllHTTPMocks(t)

	require.NoError(t, afero.WriteFile(afs, "a/items/a1.json", []byte(`{"id": "a1", "x": 1}`), 0600))
	require.NoError(t, afs.Remove("a/items/a2.json"))
	selectProject(t, "project-b")
}

func expectPush(putStatus int) {
	index := []remoteFile{
		{User: "a", ID: "a1", Version: "a11"},
		{User: "a", ID: "a2", Version: "a21"},
		{User: "b", ID: "b1", Version: "b11"},
	}
	expectRemote(index)
	gock.New("https://example.com").Put("/users/a/items/a1").Reply(putStatus)
	gock.New("https://example.com").Delete("/users/a/items/a2").Reply(http.StatusNoContent)
	if putStatus < 400 {
		expectRemoteFile(remoteFile{User: "a", ID: "a1", Version: "a12"})
	}
	expectRemote([]remoteFile{{User: "a", ID: "a1", Version: "a12"}, index[2]})
}

// forgetProject rewrites the record as an older CLI would have written it.
func forgetProject(t *testing.T) {
	var m Meta
	require.NoError(t, loadMeta(&m))
	m.ProjectID = ""
	require.NoError(t, m.Save())
	b, err := afero.ReadFile(afs, metaFile)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(b, &fields))
	require.NotContains(t, fields, "project_id")
}

func TestOtherProjectSendsNothing(t *testing.T) {
	checkoutInProjectA(t)
	require.Equal(t, "project-a", recordedProject(t))
	before, err := afero.ReadFile(afs, metaFile)
	require.NoError(t, err)

	requests := 0
	gock.Observe(func(*http.Request, gock.Mock) { requests++ })
	defer gock.Observe(nil)

	for _, command := range [][]string{
		{"bulk", "push"},
		{"bulk", "pull"},
		{"bulk", "status"},
		{"bulk", "diff"},
		{"bulk", "diff", "--remote"},
		{"bulk", "diff", "--match", "id contains a"},
	} {
		out, err := runFresh(command...)
		require.Error(t, err, command)
		require.Contains(t, out, "belongs to project project-a, but the active project is project-b", command)
		require.Contains(t, out, "--project-id project-a", command)
	}
	require.Zero(t, requests)

	after, err := afero.ReadFile(afs, metaFile)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after))
}

func TestOriginalProjectPushes(t *testing.T) {
	t.Run("flag", func(t *testing.T) {
		checkoutInProjectA(t)
		expectPush(http.StatusOK)
		out, err := runFresh("bulk", "push", "--project-id", "project-a")
		require.NoError(t, err)
		require.Contains(t, out, "Push complete")
		require.NotContains(t, out, "WARN")
		mustHaveCalledAllHTTPMocks(t)
	})

	t.Run("environment", func(t *testing.T) {
		checkoutInProjectA(t)
		t.Setenv("TEST_PROJECT_ID", "project-a")
		expectPush(http.StatusOK)
		out, err := runFresh("bulk", "push")
		require.NoError(t, err)
		require.Contains(t, out, "Push complete")
		mustHaveCalledAllHTTPMocks(t)
	})

	t.Run("matching header", func(t *testing.T) {
		checkoutInProjectA(t)
		selectProject(t, "project-a")
		expectPush(http.StatusOK)
		out, err := runFresh("bulk", "push", "-H", "Apimetrics-Project-Id: project-a")
		require.NoError(t, err)
		require.Contains(t, out, "Push complete")
		mustHaveCalledAllHTTPMocks(t)
	})
}

func TestContradictingProjectHeader(t *testing.T) {
	checkoutInProjectA(t)
	selectProject(t, "project-a")

	out, err := runFresh("bulk", "push", "-H", "apimetrics-project-id: project-b")
	require.Error(t, err)
	require.Contains(t, out, "this run sends the project IDs project-a and project-b")
}

func TestInitWithContradictingProjectHeader(t *testing.T) {
	checkoutInProjectA(t)
	selectProject(t, "project-a")
	before, err := afero.ReadFile(afs, metaFile)
	require.NoError(t, err)

	out, err := runFresh("bulk", "init", "example.com/all-items", "-H", "Apimetrics-Project-Id: project-b")
	require.Error(t, err)
	require.Contains(t, out, "this run sends the project IDs project-a and project-b")

	after, err := afero.ReadFile(afs, metaFile)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after))
}

func TestCheckoutWithoutProject(t *testing.T) {
	t.Run("file deleted on both sides does not stop the record", func(t *testing.T) {
		checkoutInProjectA(t)
		forgetProject(t)
		expectRemote([]remoteFile{
			{User: "a", ID: "a1", Version: "a11"},
			{User: "b", ID: "b1", Version: "b11"},
		})
		_, err := runFresh("bulk", "pull")
		require.NoError(t, err)
		require.Equal(t, "project-b", recordedProject(t))
		mustHaveCalledAllHTTPMocks(t)
	})

	t.Run("push warns once and records", func(t *testing.T) {
		checkoutInProjectA(t)
		forgetProject(t)
		expectPush(http.StatusOK)
		out, err := runFresh("bulk", "push")
		require.NoError(t, err)
		require.Contains(t, out, "Push complete")
		require.Equal(t, 1, strings.Count(out, "does not record its project"))
		require.Equal(t, "project-b", recordedProject(t))
		mustHaveCalledAllHTTPMocks(t)
	})

	t.Run("refused upload is reported and records nothing", func(t *testing.T) {
		checkoutInProjectA(t)
		forgetProject(t)
		expectPush(http.StatusForbidden)
		out, err := runFresh("bulk", "push")
		require.NoError(t, err)
		require.Contains(t, out, "Error uploading a/items/a1.json")
		require.Empty(t, recordedProject(t))
		mustHaveCalledAllHTTPMocks(t)
	})

	t.Run("pull with nothing to update records", func(t *testing.T) {
		checkoutInProjectA(t)
		forgetProject(t)
		expectRemote([]remoteFile{
			{User: "a", ID: "a1", Version: "a11"},
			{User: "a", ID: "a2", Version: "a21"},
			{User: "b", ID: "b1", Version: "b11"},
		})
		out, err := runFresh("bulk", "pull")
		require.NoError(t, err)
		require.Contains(t, out, "Already up to date")
		require.Equal(t, "project-b", recordedProject(t))
	})

	t.Run("failed pull records nothing", func(t *testing.T) {
		checkoutInProjectA(t)
		forgetProject(t)
		expectRemote([]remoteFile{
			{User: "a", ID: "a1", Version: "a12"},
			{User: "a", ID: "a2", Version: "a21"},
			{User: "b", ID: "b1", Version: "b11"},
		})
		gock.New("https://example.com").Get("/users/a/items/a1").Reply(http.StatusForbidden)
		_, err := runFresh("bulk", "pull")
		require.NoError(t, err)
		require.Empty(t, recordedProject(t))
		mustHaveCalledAllHTTPMocks(t)
	})

	t.Run("status records nothing", func(t *testing.T) {
		checkoutInProjectA(t)
		forgetProject(t)
		expectRemote([]remoteFile{{User: "a", ID: "a1", Version: "a11"}, {User: "b", ID: "b1", Version: "b11"}})
		_, err := runFresh("bulk", "status")
		require.NoError(t, err)
		require.Empty(t, recordedProject(t))
	})

	t.Run("init with no project records none", func(t *testing.T) {
		checkoutInProjectA(t)
		selectProject(t, "")
		cli.Init("test", "1.0.0")
		cli.Defaults()
		expectRemote([]remoteFile{})
		m := Meta{ProjectID: "project-a"}
		// An empty list is enough: only the saved record matters here.
		require.NoError(t, m.Init("example.com/all-items", ""))
		require.Empty(t, recordedProject(t))
	})
}
