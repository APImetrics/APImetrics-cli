package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNoBrowserRequested(t *testing.T) {
	// The flag alone enables it.
	assert.True(t, noBrowserRequested(true, "apimetrics"))
	assert.False(t, noBrowserRequested(false, "apimetrics"))

	// So does any non-empty value of the app's _NO_BROWSER variable.
	t.Setenv("APIMETRICS_NO_BROWSER", "1")
	assert.True(t, noBrowserRequested(false, "apimetrics"))
	assert.True(t, noBrowserRequested(true, "apimetrics"))

	// An empty value leaves it to the flag.
	t.Setenv("APIMETRICS_NO_BROWSER", "")
	assert.False(t, noBrowserRequested(false, "apimetrics"))
	assert.True(t, noBrowserRequested(true, "apimetrics"))
}

func TestNoBrowserRequestedPerBuildName(t *testing.T) {
	// The environment variable follows the build name: hyphens become
	// underscores, e.g. APIMETRICS_QC_NO_BROWSER for apimetrics-qc.
	assert.Equal(t, "APIMETRICS_QC_NO_BROWSER", envVarName("apimetrics-qc", "_NO_BROWSER"))

	t.Setenv("APIMETRICS_QC_NO_BROWSER", "1")
	assert.True(t, noBrowserRequested(false, "apimetrics-qc"))

	// The variable is per build, so it doesn't affect other app names.
	assert.False(t, noBrowserRequested(false, "apimetrics"))
}
