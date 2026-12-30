package ingest

import (
	"testing"
	"time"
)

func TestSignAndVerify(t *testing.T) {
	body := []byte(`{"event_id":"e1"}`)
	sig := Sign("secret", body)
	if err := Verify("secret", sig, body); err != nil {
		t.Fatalf("expected valid signature: %v", err)
	}
	if err := Verify("wrong", sig, body); err == nil {
		t.Fatal("expected invalid signature")
	}
}

func TestVerifyRequestRejectsStaleAndMissingTimestamp(t *testing.T) {
	body := []byte(`{"event_id":"e1"}`)
	now := time.Unix(1_700_000_000, 0).UTC()
	fresh := "1700000000"
	sig := SignRequest("secret", fresh, body)
	keys := []Key{{ID: "v1", Secret: "secret"}}

	if err := VerifyRequestKeys(keys, "v1", fresh, sig, body, now); err != nil {
		t.Fatalf("fresh request: %v", err)
	}
	if err := VerifyRequestKeys(keys, "v1", "", sig, body, now); err == nil {
		t.Fatal("missing timestamp must fail")
	}
	stale := "1699990000"
	staleSig := SignRequest("secret", stale, body)
	if err := VerifyRequestKeys(keys, "v1", stale, staleSig, body, now); err == nil {
		t.Fatal("stale timestamp must fail")
	}
	if err := VerifyRequestKeys(keys, "v1", fresh, Sign("secret", body), body, now); err == nil {
		t.Fatal("body-only signature must fail once timestamp is required")
	}
}

func TestVerifyKeysOverlapAndRetire(t *testing.T) {
	body := []byte(`{"event_id":"captured"}`)
	oldSig := Sign("old-secret", body)
	newSig := Sign("new-secret", body)
	keys := []Key{
		{ID: "v2", Secret: "new-secret"},
		{ID: "v1", Secret: "old-secret"},
	}

	if err := VerifyKeys(keys, "", oldSig, body); err != nil {
		t.Fatalf("captured body must verify during overlap: %v", err)
	}
	if err := VerifyKeys(keys, "v1", oldSig, body); err != nil {
		t.Fatalf("v1 during overlap: %v", err)
	}
	if err := VerifyKeys(keys, "v2", newSig, body); err != nil {
		t.Fatalf("v2: %v", err)
	}
	if err := VerifyKeys(keys, "v1", newSig, body); err == nil {
		t.Fatal("v1 id with v2 signature must fail")
	}

	retired := []Key{{ID: "v2", Secret: "new-secret"}}
	if err := VerifyKeys(retired, "", oldSig, body); err == nil {
		t.Fatal("captured old body must fail after window")
	}
	if err := VerifyKeys(retired, "v1", oldSig, body); err == nil {
		t.Fatal("retired key id must fail after window")
	}
	if err := VerifyKeys(retired, "v2", newSig, body); err != nil {
		t.Fatalf("current key after retire: %v", err)
	}
}
