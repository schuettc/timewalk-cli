package auth

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestLoginDevicePollsThroughPendingAndSlowDown(t *testing.T) {
	f := newFakeIssuer(t)
	f.deviceReplies = []string{"authorization_pending", "slow_down", "authorization_pending", "ok"}
	c := f.config(t)
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	var out bytes.Buffer
	tok, err := c.LoginDevice(context.Background(), &out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "WDJB-MJHT") || !strings.Contains(out.String(), f.srv.URL+"/device") {
		t.Errorf("the code and where to enter it were not printed: %q", out.String())
	}
	want := []time.Duration{5 * time.Second, 5 * time.Second, 10 * time.Second, 10 * time.Second}
	if len(waits) != len(want) {
		t.Fatalf("waits = %v, want %v", waits, want)
	}
	for i := range want {
		if waits[i] != want[i] {
			t.Fatalf("waits = %v, want %v (slow_down adds 5s)", waits, want)
		}
	}
	if jti(tok.AccessToken) != "access-device" {
		t.Errorf("token = %+v", tok)
	}
	if _, err := Load(c.TokenPath()); err != nil {
		t.Errorf("token not saved: %v", err)
	}
}

func TestLoginDeviceStops(t *testing.T) {
	for reply, want := range map[string]string{"access_denied": "denied", "expired_token": "expired"} {
		t.Run(reply, func(t *testing.T) {
			f := newFakeIssuer(t)
			f.deviceReplies = []string{"authorization_pending", reply}
			c := f.config(t)
			c.sleep = func(context.Context, time.Duration) error { return nil }
			_, err := c.LoginDevice(context.Background(), &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want it to say %q", err, want)
			}
			if _, err := Load(c.TokenPath()); err == nil {
				t.Error("a token was saved")
			}
		})
	}
}
