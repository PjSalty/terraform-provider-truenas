package wsclient

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// reconnectIfNeeded checks whether c.conn is alive and, if not,
// performs a single redial+auth sequence. Returns nil when the conn
// is healthy on return (either it was, or this call brought it back),
// and a wrapped error if the redial failed.
//
// Call runs it before every attempt. It never re-issues a call: whether one
// that was cut off may run again is for Call to decide.
//
// reconnectMu is held for the check as well. dial publishes the new conn
// before the login on it is done, so a caller that finds a conn without
// waiting for the mutex could send its request ahead of the login.
//
// reconnectIfNeeded blocks for at most c.dialTimeout. If the redial
// runs into transient failures it backs off using c.RetryPolicy and
// re-tries within the window; if it cannot reconnect before the
// deadline, it returns ErrConnectionLost with the last reason.
func (c *Client) reconnectIfNeeded(ctx context.Context) error {
	if c.isClosing() {
		return ErrShuttingDown
	}

	c.reconnectMu.Lock()
	defer c.reconnectMu.Unlock()

	c.connMu.Lock()
	healthy := c.conn != nil
	c.connMu.Unlock()
	if healthy {
		return nil
	}

	tflog.Info(ctx, "wsclient: reconnecting after transport drop", map[string]interface{}{
		"url": c.baseURL,
	})

	wsURL, err := wsURLFromBase(c.baseURL, c.apiVersion)
	if err != nil {
		return err
	}

	deadline := time.Now().Add(c.dialTimeout)
	for attempt := 0; ; attempt++ {
		// Drop any pending callers, their replies were going to a
		// dead conn and will never arrive. Idempotent retriers will
		// re-issue against the fresh conn after this returns.
		c.failPending(ErrConnectionLost)

		dialErr := c.dial(ctx, wsURL)
		if dialErr == nil {
			authErr := c.authenticate(ctx)
			if authErr == nil {
				tflog.Info(ctx, "wsclient: reconnected", nil)
				return nil
			}
			c.dropConn()
			dialErr = authErr
		}

		tflog.Warn(ctx, "wsclient: reconnect attempt failed", map[string]interface{}{
			"attempt": attempt,
			"error":   dialErr.Error(),
		})

		if errors.Is(dialErr, context.Canceled) || errors.Is(dialErr, context.DeadlineExceeded) {
			return dialErr
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%w: %w", ErrConnectionLost, dialErr)
		}

		if err := sleepCtx(ctx, backoffDelay(c.RetryPolicy, attempt)); err != nil {
			return err
		}
	}
}

// dropConn gives up the current conn, so that nothing takes a conn without a
// login for a healthy one.
func (c *Client) dropConn() {
	c.connMu.Lock()
	conn := c.conn
	c.conn = nil
	c.connMu.Unlock()
	if conn != nil {
		_ = conn.CloseNow()
	}
}
