package ingest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	HeaderKeyID      = "X-Key-Id"
	HeaderTimestamp  = "X-Timestamp"
	MaxTimestampSkew = 5 * time.Minute
)

type Key struct {
	ID     string
	Secret string
}

func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func SignRequest(secret, timestamp string, body []byte) string {
	return Sign(secret, signedPayload(timestamp, body))
}

func Verify(secret, signature string, body []byte) error {
	expected := Sign(secret, body)
	if !hmac.Equal([]byte(expected), []byte(signature)) {
		return fmt.Errorf("invalid hmac signature")
	}
	return nil
}

func VerifyKeys(keys []Key, keyID, signature string, body []byte) error {
	if len(keys) == 0 {
		return fmt.Errorf("invalid hmac signature")
	}
	if keyID != "" {
		for _, k := range keys {
			if k.ID == keyID {
				return Verify(k.Secret, signature, body)
			}
		}
		return fmt.Errorf("invalid hmac signature")
	}
	for _, k := range keys {
		if err := Verify(k.Secret, signature, body); err == nil {
			return nil
		}
	}
	return fmt.Errorf("invalid hmac signature")
}

func VerifyRequestKeys(keys []Key, keyID, timestamp, signature string, body []byte, now time.Time) error {
	if err := CheckTimestamp(timestamp, now); err != nil {
		return err
	}
	return VerifyKeys(keys, keyID, signature, signedPayload(timestamp, body))
}

func CheckTimestamp(timestamp string, now time.Time) error {
	timestamp = strings.TrimSpace(timestamp)
	if timestamp == "" {
		return fmt.Errorf("missing timestamp")
	}
	unix, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid timestamp")
	}
	ts := time.Unix(unix, 0).UTC()
	delta := now.UTC().Sub(ts)
	if delta < 0 {
		delta = -delta
	}
	if delta > MaxTimestampSkew {
		return fmt.Errorf("stale timestamp")
	}
	return nil
}

func ApplySignature(h http.Header, secret, keyID string, body []byte, now time.Time) {
	ts := strconv.FormatInt(now.UTC().Unix(), 10)
	h.Set(HeaderTimestamp, ts)
	h.Set("X-Signature", SignRequest(secret, ts, body))
	if strings.TrimSpace(keyID) != "" {
		h.Set(HeaderKeyID, keyID)
	}
}

func signedPayload(timestamp string, body []byte) []byte {
	out := make([]byte, 0, len(timestamp)+1+len(body))
	out = append(out, timestamp...)
	out = append(out, '.')
	out = append(out, body...)
	return out
}
