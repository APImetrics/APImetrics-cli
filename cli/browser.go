package cli

import "os"

// noBrowser records that this run must never open a browser, from
// --no-browser or the app's _NO_BROWSER environment variable.
var noBrowser bool

// NoBrowser reports whether this run was told never to open a browser for
// login. The browser login flow checks it before opening anything.
func NoBrowser() bool { return noBrowser }

// noBrowserRequested combines the --no-browser flag with the
// <APP>_NO_BROWSER environment variable, the same way --service-account
// combines its flag and its <APP>_SERVICE_ACCOUNT variable.
func noBrowserRequested(flagValue bool, appName string) bool {
	return flagValue || os.Getenv(envVarName(appName, "_NO_BROWSER")) != ""
}

// initNoBrowser resolves the setting once from Run, after the eager global
// flags have been parsed.
func initNoBrowser(appName string) {
	flagValue, _ := GlobalFlags.GetBool("no-browser")
	noBrowser = noBrowserRequested(flagValue, appName)
}
