package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"
)

// deviceAuthorization is the device authorization endpoint's answer (RFC 8628 3.2).
type deviceAuthorization struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int64  `json:"expires_in"`
	Interval                int64  `json:"interval"`
}

// LoginDevice signs in with the device code flow (RFC 8628): it prints a
// code and where to enter it, then polls the token endpoint until the user
// approves, denies, or the code expires.
func (c Config) LoginDevice(ctx context.Context, out io.Writer) (*Token, error) {
	e, err := c.Discover(ctx)
	if err != nil {
		return nil, err
	}
	if e.Device == "" {
		return nil, fmt.Errorf("%s does not offer device sign-in (no device_authorization_endpoint)", c.Issuer)
	}
	var da deviceAuthorization
	if err := c.postForm(ctx, e.Device, url.Values{"client_id": {c.ClientID}, "scope": {Scope}}, &da); err != nil {
		return nil, fmt.Errorf("start device sign-in: %w", err)
	}
	if da.DeviceCode == "" || da.UserCode == "" || da.VerificationURI == "" {
		return nil, errors.New("start device sign-in: the answer had no code")
	}

	fmt.Fprintf(out, "On any device, open\n  %s\nand enter the code\n  %s\n", da.VerificationURI, da.UserCode)
	if da.VerificationURIComplete != "" {
		fmt.Fprintf(out, "(or open %s)\n", da.VerificationURIComplete)
	}
	fmt.Fprintln(out, "Waiting for you to approve...")

	interval := time.Duration(da.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	if da.ExpiresIn > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(da.ExpiresIn)*time.Second)
		defer cancel()
	}
	sleep := c.sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	for {
		if err := sleep(ctx, interval); err != nil {
			return nil, errors.New("the device code expired before it was approved: run `timewalk login --device` again")
		}
		tr, err := c.requestToken(ctx, e, url.Values{
			"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
			"device_code": {da.DeviceCode},
		})
		var oe *oauthError
		switch {
		case err == nil:
			return c.saveNew(ctx, e, tr)
		case errors.As(err, &oe) && oe.Code == "authorization_pending":
		case errors.As(err, &oe) && oe.Code == "slow_down":
			interval += 5 * time.Second
		case errors.As(err, &oe) && oe.Code == "access_denied":
			return nil, errors.New("sign-in was denied")
		case errors.As(err, &oe) && oe.Code == "expired_token":
			return nil, errors.New("the device code expired before it was approved: run `timewalk login --device` again")
		default:
			return nil, fmt.Errorf("device sign-in: %w", err)
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
