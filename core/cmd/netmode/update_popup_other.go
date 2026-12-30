//go:build !windows

package main

// promptForUpdate is a no-op outside Windows; the console notice printed by
// notifyUpdate is the fallback.
func promptForUpdate(latest, current, releaseURL string) bool {
	return false
}

// showErrorPopup is a no-op outside Windows; the error is also written to the
// startup log and stderr.
func showErrorPopup(title, body string) {}
