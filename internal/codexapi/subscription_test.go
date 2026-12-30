package codexapi

import (
	"context"
	"testing"
	"time"
)

func TestFetchSubscriptionExpiry(t *testing.T) {
	srv := newRecorder(t, func(recorded) (int, string) {
		return 200, `{"accounts":{
			"other":{"account":{"account_id":"other"},"entitlement":{"expires_at":"2027-03-01T00:00:00Z"}},
			"acct-1":{"account":{"account_id":"acct-1"},"entitlement":{"has_active_subscription":true,
				"expires_at":"2027-01-17T02:03:33+00:00","renews_at":"2027-01-16T20:03:33+00:00"}}}}`
	})
	got, err := newQuotaClient(srv).FetchSubscriptionExpiry(context.Background(), Auth{AccessToken: "tok", AccountID: "acct-1"})
	if err != nil || !got.Equal(time.Date(2027, 1, 17, 2, 3, 33, 0, time.UTC)) {
		t.Fatalf("%v %v", got, err)
	}
	r := srv.last(t)
	if r.Method != "GET" || r.Path != "/accounts/check/v4-2023-04-27" ||
		r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("ChatGPT-Account-Id") != "acct-1" {
		t.Fatalf("request %+v", r)
	}
}

func TestDecodeSubscriptionExpiry(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		ok   bool
	}{
		"no end date":        {`{"accounts":{"a":{"entitlement":{"has_active_subscription":false,"expires_at":null}}}}`, true},
		"other account only": {`{"accounts":{"b":{"entitlement":{"expires_at":"2027-01-17T00:00:00Z"}}}}`, false},
		"mismatched entry":   {`{"accounts":{"a":{"account":{"account_id":"b"},"entitlement":{"expires_at":"2027-01-17T00:00:00Z"}}}}`, false},
		"no entitlement":     {`{"accounts":{"a":{}}}`, false},
		"unreadable date":    {`{"accounts":{"a":{"entitlement":{"expires_at":"soon"}}}}`, false},
		"not json":           {`<html>`, false},
	} {
		got, err := DecodeSubscriptionExpiry([]byte(tc.body), "a")
		if !got.IsZero() || (err == nil) != tc.ok {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
}
