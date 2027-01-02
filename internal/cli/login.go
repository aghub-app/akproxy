package cli

import (
	"context"
	"fmt"
	"time"

	"akproxy/internal/control"
	"akproxy/internal/desktop"
	"akproxy/internal/termsafe"
	"github.com/spf13/cobra"
)

func (c *commandLine) login(reauth bool) *cobra.Command {
	var input secretInput
	var request control.Login
	var callback string
	var timeout time.Duration
	use := "login <service>"
	if reauth {
		use = "reauth <id>"
	}
	cmd := command(use, "Authorize a subscription", cobra.ExactArgs(1), func(a []string) error {
		if timeout <= 0 {
			return usageError()
		}
		if reauth {
			request.ReauthID = a[0]
		} else {
			request.Service = a[0]
			key, err := input.read(c)
			if err != nil {
				return err
			}
			request.APIKey = key
		}
		ctx, cancel := context.WithTimeout(c.ctx, timeout)
		defer cancel()
		var result desktop.LoginStart
		if err := c.client.Call(ctx, "login/start", request, &result); err != nil {
			return err
		}
		if result.Account != nil {
			return c.print(result.Account)
		}
		if result.Session == "" {
			return failure(desktop.ErrCodeLoginFailed)
		}
		return c.waitLogin(ctx, result.Session, callback)
	})
	f := cmd.Flags()
	if !reauth {
		f.StringVar(&request.Site, "site", "", "Login site (kimi or kimi-ai)")
		input.flags(cmd, "api-key")
	}
	f.StringVar(&callback, "callback-url", "", "Complete OAuth with the redirected URL")
	f.DurationVar(&timeout, "timeout", 15*time.Minute, "Authorization timeout")
	return cmd
}

func (c *commandLine) waitLogin(ctx context.Context, session, callback string) error {
	req := control.Login{Session: session}
	finished := false
	defer func() {
		if finished {
			return
		}
		cancelCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = c.client.Call(cancelCtx, "login/cancel", req, nil)
	}()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	shown := false
	for {
		var status desktop.RemoteLoginStatus
		if err := c.client.Call(ctx, "login/status", req, &status); err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return failure(desktop.ErrCodeLoginExpired)
			}
			return err
		}
		switch status.Phase {
		case "pending", "submitting":
		case "device":
			if !shown {
				fmt.Fprintln(c.diagnostics, termsafe.Line(status.URL), termsafe.Line(status.Code))
				shown = true
			}
		case "callback":
			fmt.Fprintln(c.diagnostics, termsafe.Line(status.URL))
			if callback == "" {
				fmt.Fprintln(c.diagnostics, tr(c.english(), "粘贴浏览器跳转后的完整网址", "Paste the complete redirect URL"))
				var err error
				callback, err = c.readLine(ctx)
				if ctx.Err() == context.DeadlineExceeded {
					return failure(desktop.ErrCodeLoginExpired)
				}
				if err != nil {
					return failure(desktop.ErrCodeInvalidCallback)
				}
			}
			submit := control.Login{Session: session, Callback: callback}
			if err := c.client.Call(ctx, "login/complete", submit, nil); err != nil {
				if ctx.Err() == context.DeadlineExceeded {
					return failure(desktop.ErrCodeLoginExpired)
				}
				return err
			}
		case "complete":
			finished = true
			return c.print(status)
		case "expired":
			return failure(desktop.ErrCodeLoginExpired)
		case "cancelled":
			return failure(desktop.ErrCodeLoginCancelled)
		case "mismatch":
			return failure(desktop.ErrCodeAccountMismatch)
		default:
			return failure(desktop.ErrCodeLoginFailed)
		}
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return failure(desktop.ErrCodeLoginExpired)
			}
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
