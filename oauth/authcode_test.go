package oauth

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"golang.org/x/oauth2"
)

func TestEncodeUrlWindowsSuccess(t *testing.T) {
	u := "https://mydomain.auth.us-east-1.amazoncognito.com/oauth2/authorize?response_type=code&client_id=1example23456789&redirect_uri=https://www.example.com&state=abcdefg&scope=openid+profile"

	r := encodeUrlWindows(u)
	//t.Log(r)

	assert.NotEqual(t, u, r)
	assert.Contains(t, r, "^&")
	assert.False(t, strings.HasPrefix(r, "^&"))
	assert.False(t, strings.HasSuffix(r, "^&"))
}

// serveAuthCallback runs the local redirect handler against the given callback
// query string and returns the rendered HTML.
func serveAuthCallback(t *testing.T, query string) string {
	t.Helper()

	// The handler blocks until the code channel is drained, so buffer it.
	h := authHandler{c: make(chan string, 1)}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?"+query, nil))

	res := w.Result()
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	assert.NoError(t, err)

	return string(body)
}

func TestAuthHandlerEscapesErrorParams(t *testing.T) {
	body := serveAuthCallback(t,
		"error=%3Cscript%3Ealert(1)%3C%2Fscript%3E&error_description=%3Cimg+src%3Dx+onerror%3Dalert(2)%3E")

	// The attacker-controlled markup must be escaped, not reflected verbatim.
	assert.NotContains(t, body, "<script>alert(1)</script>")
	assert.NotContains(t, body, "<img src=x onerror=alert(2)>")
	assert.Contains(t, body, "&lt;script&gt;alert(1)&lt;/script&gt;")
	assert.Contains(t, body, "&lt;img src=x onerror=alert(2)&gt;")

	// Placeholders are still substituted.
	assert.NotContains(t, body, "$ERROR")
	assert.NotContains(t, body, "$DETAILS")
}

func TestAuthHandlerEscapesQuotesAndAmpersands(t *testing.T) {
	body := serveAuthCallback(t, "error=%22onload%3D%27x%27&error_description=a%26b")

	assert.Contains(t, body, "&#34;onload=&#39;x&#39;")
	assert.Contains(t, body, "a&amp;b")
}

func TestAuthHandlerPassesCodeThrough(t *testing.T) {
	h := authHandler{c: make(chan string, 1)}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?code=abc123", nil))

	assert.Equal(t, "abc123", <-h.c)

	res := w.Result()
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	assert.NoError(t, err)
	assert.Equal(t, htmlSuccess, string(body))
}

func TestTokenFailsFastWhenNonInteractive(t *testing.T) {
	// A non-interactive run must fail with ErrLoginRequired before any side
	// effect: no browser, no redirect server, no blocking wait.
	origTerminal, origOpen := stdinIsTerminal, openBrowser
	stdinIsTerminal = func() bool { return false }
	opened := 0
	openBrowser = func(url string) error {
		opened++
		return nil
	}
	t.Cleanup(func() {
		stdinIsTerminal, openBrowser = origTerminal, origOpen
	})

	source := &AuthorizationCodeTokenSource{
		ClientID:     "test-client",
		AuthorizeURL: "https://example.com/oauth/authorize",
		TokenURL:     "https://example.com/oauth/token",
	}

	// Run in a goroutine with a deadline so a regression to the blocking
	// select fails in seconds instead of hitting the test timeout.
	type result struct {
		token *oauth2.Token
		err   error
	}
	done := make(chan result, 1)
	go func() {
		token, err := source.Token()
		done <- result{token, err}
	}()

	select {
	case res := <-done:
		assert.ErrorIs(t, res.err, ErrLoginRequired)
	case <-time.After(5 * time.Second):
		t.Fatal("Token blocked: the non-interactive fail-fast check is broken")
	}

	// The check precedes the redirect server and the browser open, so a
	// fast return also proves neither was started.
	assert.Equal(t, 0, opened)
}
