package main

import "akproxy/internal/desktop"

var errNotReady = desktop.NewAppError(desktop.ErrCodeAppNotReady, "应用还没有准备好", "", nil)
