//go:build server

package main

import "testing"

func TestServerConcurrentPrefs(t *testing.T) {
	initConcurrentPrefs(t)
	checkConcurrentPrefs(t, NewApp().SaveUpdatePrefs)
}
