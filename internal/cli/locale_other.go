//go:build !windows

package cli

func detectOSLocale() string {
	return ""
}
