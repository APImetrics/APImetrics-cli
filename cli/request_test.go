package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestFixAddress(t *testing.T) {
	assert.Equal(t, "https://example.com", fixAddress("example.com"))
	assert.Equal(t, "http://localhost:8000", fixAddress(":8000"))
	assert.Equal(t, "http://localhost:8000", fixAddress("localhost:8000"))

	configs["test"] = &APIConfig{
		Base: "https://example.com",
	}
	assert.Equal(t, "https://example.com/foo", fixAddress("test/foo"))
	delete(configs, "test")
}

func TestRequestPagination(t *testing.T) {
	defer gock.Off()

	gock.New("http://example.com").
		Get("/paginated").
		Reply(http.StatusOK).
		// Page 1 links to page 2
		SetHeader("Link", "</paginated2>; rel=\"next\"").
		SetHeader("Content-Length", "7").
		JSON([]any{1, 2, 3})
	gock.New("http://example.com").
		Get("/paginated2").
		Reply(http.StatusOK).
		// Page 2 links to page 3
		SetHeader("Link", "</paginated3>; rel=\"next\"").
		SetHeader("Content-Length", "5").
		JSON([]any{4, 5})
	gock.New("http://example.com").
		Get("/paginated3").
		Reply(http.StatusOK).
		SetHeader("Content-Length", "3").
		JSON([]any{6})

	req, _ := http.NewRequest(http.MethodGet, "http://example.com/paginated", nil)
	resp, err := GetParsedResponse(req)

	assert.NoError(t, err)
	assert.Equal(t, resp.Status, http.StatusOK)

	// Content length should be the sum of all combined.
	assert.Equal(t, resp.Headers["Content-Length"], "15")

	// Response body should be a concatenation of all pages.
	assert.Equal(t, []any{1.0, 2.0, 3.0, 4.0, 5.0, 6.0}, resp.Body)
}

type authHookFailure struct{}

func (a *authHookFailure) Parameters() []AuthParam {
	return []AuthParam{}
}

func (a *authHookFailure) OnRequest(req *http.Request, key string, params map[string]string) error {
	return errors.New("some-error")
}

func TestAuthHookFailure(t *testing.T) {
	// This test must not depend on what earlier tests left behind: `configs` is
	// nil until initConfig runs, and an empty rsh-profile makes MakeRequest
	// panic with "invalid profile" before it ever reaches the auth hook.
	if configs == nil {
		configs = apiConfigs{}
	}
	viper.Set("rsh-profile", "default")
	t.Cleanup(func() {
		viper.Set("rsh-profile", "")
		delete(configs, "auth-hook-fail")
		delete(authHandlers, "hook-fail")
	})

	configs["auth-hook-fail"] = &APIConfig{
		Base: "http://auth-hook-fail.example.com",
		Profiles: map[string]*APIProfile{
			"default": {
				Auth: &APIAuth{
					Name: "hook-fail",
				},
			},
		},
	}

	authHandlers["hook-fail"] = &authHookFailure{}

	r, _ := http.NewRequest(http.MethodGet, "http://auth-hook-fail.example.com/test", nil)
	assert.PanicsWithError(t, "some-error", func() {
		MakeRequest(r)
	})
}

func TestIgnoreAuth(t *testing.T) {
	defer gock.Off()
	gock.New("http://ignore-auth.example.com").
		Get("/test").
		Reply(200).
		JSON(map[string]any{"ok": true})

	viper.Set("rsh-profile", "default")
	configs["ignore-auth"] = &APIConfig{
		Base: "http://ignore-auth.example.com",
		Profiles: map[string]*APIProfile{
			"default": {
				Auth: &APIAuth{
					Name: "hook-fail",
				},
			},
		},
	}
	authHandlers["hook-fail"] = &authHookFailure{}

	r, _ := http.NewRequest(http.MethodGet, "http://ignore-auth.example.com/test", nil)
	// The auth hook would panic (see TestAuthHookFailure); IgnoreAuth must skip
	// it so loading the (public) API description never triggers a login.
	assert.NotPanics(t, func() {
		resp, err := MakeRequest(r, IgnoreAuth())
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)
	})
}

func TestGetStatus(t *testing.T) {
	defer gock.Off()

	reset(false)
	lastStatus = 0

	gock.New("http://example.com").
		Get("/").
		Reply(http.StatusOK)

	req, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	resp, err := MakeRequest(req)

	assert.NoError(t, err)
	assert.Equal(t, resp.StatusCode, http.StatusOK)

	assert.Equal(t, http.StatusOK, GetLastStatus())
}

func TestIgnoreStatus(t *testing.T) {
	defer gock.Off()

	reset(false)
	lastStatus = 0

	gock.New("http://example.com").
		Get("/").
		Reply(http.StatusOK)

	req, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	resp, err := MakeRequest(req, IgnoreStatus())

	assert.NoError(t, err)
	assert.Equal(t, resp.StatusCode, http.StatusOK)

	assert.Equal(t, 0, GetLastStatus())
}

func TestRequestRetryIn(t *testing.T) {
	defer gock.Off()

	reset(false)
	viper.Set("rsh-retry", 1)

	// Duration string value (with units)
	gock.New("http://example.com").
		Get("/").
		Times(1).
		Reply(http.StatusTooManyRequests).
		SetHeader("X-Retry-In", "1ms")

	gock.New("http://example.com").
		Get("/").
		Times(1).
		Reply(http.StatusOK)

	req, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	resp, err := MakeRequest(req)

	assert.NoError(t, err)
	assert.Equal(t, resp.StatusCode, http.StatusOK)
}

func TestRequestRetryAfter(t *testing.T) {
	defer gock.Off()

	reset(false)
	viper.Set("rsh-retry", 2)

	// Seconds value
	gock.New("http://example.com").
		Put("/").
		Times(1).
		Reply(http.StatusTooManyRequests).
		SetHeader("Retry-After", "0")

	// HTTP date value
	gock.New("http://example.com").
		Put("/").
		Times(1).
		Reply(http.StatusTooManyRequests).
		SetHeader("Retry-After", time.Now().UTC().Format(http.TimeFormat))

	gock.New("http://example.com").
		Put("/").
		Times(1).
		Reply(http.StatusOK)

	req, _ := http.NewRequest(http.MethodPut, "http://example.com/", bytes.NewReader([]byte("hello")))
	resp, err := MakeRequest(req)

	assert.NoError(t, err)
	assert.Equal(t, resp.StatusCode, http.StatusOK)
}

func TestRequestRetryTimeout(t *testing.T) {
	defer gock.Off()

	reset(false)
	viper.Set("rsh-retry", 1)
	viper.Set("rsh-timeout", 10*time.Millisecond)

	// The delay must be far longer than the timeout. The context is only
	// marked expired when its own timer callback runs, so with the two timers
	// close together (it used to be 1ms against 2ms) a busy machine can fire
	// gock's first and get a 200 back. gock stops waiting as soon as the
	// context is done, so the long delay doesn't slow the test down. Both
	// attempts time out, so the mock has to reply twice.
	gock.New("http://example.com").
		Get("/").
		Times(2).
		Reply(http.StatusOK).
		Delay(10 * time.Second)

	req, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	start := time.Now()
	_, err := MakeRequest(req)

	assert.Error(t, err)
	assert.ErrorContains(t, err, "timed out")

	// The retry gets a full timeout of its own rather than inheriting the
	// first attempt's expired one, so it reaches the server too.
	assert.True(t, gock.IsDone(), "the retry should have reached the server")
	assert.GreaterOrEqual(t, time.Since(start), 20*time.Millisecond)
}

func TestRequestTimeoutWithoutRetries(t *testing.T) {
	defer gock.Off()

	reset(false)
	viper.Set("rsh-retry", 0)
	viper.Set("rsh-timeout", 10*time.Millisecond)

	gock.New("http://example.com").
		Get("/").
		Reply(http.StatusOK).
		Delay(10 * time.Second)

	req, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	_, err := MakeRequest(req)

	assert.ErrorContains(t, err, "timed out")
}

func TestRequestTimeoutAllowsReadingBody(t *testing.T) {
	reset(false)
	viper.Set("rsh-retry", 1)
	viper.Set("rsh-timeout", 30*time.Second)

	// Larger than the transport buffers, so most of it is read from the
	// connection after MakeRequest has returned.
	body := strings.Repeat("x", 4<<20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(body))
	}))
	defer server.Close()

	req, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	resp, err := MakeRequest(req, WithClient(server.Client()))
	require.NoError(t, err)
	defer resp.Body.Close()

	read, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Len(t, read, len(body))
}

func TestParseResponseBlockedWarning(t *testing.T) {
	reset(false)

	const page = "<html><body>403 Forbidden</body></html>"
	const json = `{"message": "Forbidden"}`

	tests := []struct {
		name        string
		status      int
		contentType string
		body        string
		warns       bool
	}{
		{"403 HTML", http.StatusForbidden, "text/html", page, true},
		{"403 HTML with charset in mixed case", http.StatusForbidden, "Text/HTML; charset=UTF-8", page, true},
		{"403 JSON", http.StatusForbidden, "application/json", json, false},
		{"403 without content type", http.StatusForbidden, "", page, false},
		{"403 with empty body", http.StatusForbidden, "", "", false},
		{"403 HTML with empty body", http.StatusForbidden, "text/html", "", false},
		{"200 HTML", http.StatusOK, "text/html", page, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			capture := &strings.Builder{}
			stderr := Stderr
			Stderr = capture
			defer func() { Stderr = stderr }()

			req, _ := http.NewRequest(http.MethodPost, "http://example.com/", nil)
			header := http.Header{}
			if test.contentType != "" {
				header.Set("Content-Type", test.contentType)
			}

			parsed, err := ParseResponse(&http.Response{
				StatusCode: test.status,
				Header:     header,
				Body:       io.NopCloser(strings.NewReader(test.body)),
				Request:    req,
			})

			require.NoError(t, err)
			assert.Equal(t, test.status, parsed.Status)
			switch {
			case test.body == "":
				assert.Nil(t, parsed.Body)
			case test.contentType == "application/json":
				assert.Equal(t, map[string]any{"message": "Forbidden"}, parsed.Body)
			default:
				assert.EqualValues(t, test.body, fmt.Sprintf("%s", parsed.Body))
			}

			if test.warns {
				assert.Equal(t, 1, strings.Count(capture.String(), "blocked by the firewall"))
				assert.Contains(t, capture.String(), "Wait about 30 seconds and run it again.")
			} else {
				assert.Empty(t, capture.String())
			}
		})
	}
}
