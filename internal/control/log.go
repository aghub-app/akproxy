package control

import (
	"net/http"
	"strconv"

	"akproxy/internal/desktop"
)

func readLog(rt *desktop.Runtime, r *http.Request) (any, error) {
	path := desktop.LogPath(rt.Paths())
	if r.URL.Query().Has("path") {
		return path, nil
	}
	n, err := strconv.Atoi(r.URL.Query().Get("lines"))
	if err != nil || n < 1 || n > desktop.MaxLogTailLines {
		return nil, badRequest()
	}
	return desktop.ReadLogTail(path, n)
}
